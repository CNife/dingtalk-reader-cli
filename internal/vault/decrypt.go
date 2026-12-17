package vault

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/snapshot"
	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

const (
	walHeaderSize   = 32
	walFrameHdrSize = 24
)

type buildResult struct {
	path        string
	walFrames   int
	size        int64
	duration    time.Duration
	fingerprint string
	syncedAt    int64
}

func ecbDecrypt(b cipher.Block, data []byte) {
	for i := 0; i+aes.BlockSize <= len(data); i += aes.BlockSize {
		b.Decrypt(data[i:i+aes.BlockSize], data[i:i+aes.BlockSize])
	}
}

func createPrivate(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func decryptPages(src, dst string, block cipher.Block) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := createPrivate(dst)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(out, 1<<20)
	r := bufio.NewReaderSize(in, 1<<20)
	buf := make([]byte, 16*4096)
	carry := 0
	for {
		n, err := r.Read(buf[carry:])
		total := carry + n
		full := total - total%aes.BlockSize
		ecbDecrypt(block, buf[:full])
		if full > 0 {
			if _, werr := w.Write(buf[:full]); werr != nil {
				out.Close()
				return werr
			}
		}
		carry = total - full
		copy(buf, buf[full:total])
		if err == io.EOF {
			break
		}
		if err != nil {
			out.Close()
			return err
		}
	}
	if carry != 0 {
		out.Close()
		return errors.New("解密后的数据库长度无效")
	}
	if err := w.Flush(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func walChecksum(data []byte, order binary.ByteOrder, s0, s1 uint32) (uint32, uint32) {
	for i := 0; i+8 <= len(data); i += 8 {
		s0 += order.Uint32(data[i:]) + s1
		s1 += order.Uint32(data[i+4:]) + s0
	}
	return s0, s1
}

func validPageSize(ps int) bool {
	switch ps {
	case 512, 1024, 2048, 4096, 8192, 16384, 32768, 65536:
		return true
	}
	return false
}

func sqlitePageSize(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	hdr := make([]byte, 18)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return 0, err
	}
	if string(hdr[:16]) != "SQLite format 3\x00" {
		return 0, errors.New("解密后的数据库头部无效")
	}
	ps := int(binary.BigEndian.Uint16(hdr[16:18]))
	if ps == 1 {
		ps = 65536
	}
	if !validPageSize(ps) {
		return 0, errors.New("无法识别的数据库页大小")
	}
	return ps, nil
}

func checkPageAligned(path string, pageSize int) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() < int64(pageSize) || st.Size()%int64(pageSize) != 0 {
		return errors.New("解密后的数据库长度不是完整页")
	}
	return nil
}

func checkPageCount(path string, pageSize int) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	hdr := make([]byte, 32)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return errors.New("解密后的数据库头部无效")
	}
	pages := int64(binary.BigEndian.Uint32(hdr[28:32]))
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if pages == 0 || st.Size() != pages*int64(pageSize) {
		return errors.New("解密后的数据库页数与文件长度不一致")
	}
	return nil
}

func decryptWAL(src, dst string, block cipher.Block, expectedPageSize int) (int, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	r := bufio.NewReaderSize(in, 1<<20)
	hdr := make([]byte, walHeaderSize)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return 0, err
	}
	var order binary.ByteOrder
	switch binary.BigEndian.Uint32(hdr) {
	case 0x377F0682:
		order = binary.LittleEndian
	case 0x377F0683:
		order = binary.BigEndian
	default:
		return 0, errors.New("无法识别的 WAL 格式")
	}
	ps := int(binary.BigEndian.Uint32(hdr[8:12]))
	if ps == 1 {
		ps = 65536
	}
	if !validPageSize(ps) || ps != expectedPageSize {
		return 0, errors.New("无法识别的 WAL 页大小")
	}
	s0, s1 := walChecksum(hdr[:24], order, 0, 0)
	if s0 != binary.BigEndian.Uint32(hdr[24:28]) || s1 != binary.BigEndian.Uint32(hdr[28:32]) {
		return 0, errors.New("WAL 头校验失败")
	}

	out, err := createPrivate(dst)
	if err != nil {
		return 0, err
	}
	w := bufio.NewWriterSize(out, 1<<20)
	w.Write(hdr)
	fh := make([]byte, walFrameHdrSize)
	wfh := make([]byte, walFrameHdrSize)
	page := make([]byte, ps)
	raw := make([]byte, ps)
	frames := 0
	origS0, origS1 := s0, s1
	outS0, outS1 := s0, s1
	for {
		if _, err := io.ReadFull(r, fh); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			out.Close()
			return 0, err
		}
		if _, err := io.ReadFull(r, page); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				slog.Debug("忽略复制时写了一半的 WAL 帧")
				break
			}
			out.Close()
			return 0, err
		}
		copy(raw, page)
		origS0, origS1 = walChecksum(fh[:8], order, origS0, origS1)
		origS0, origS1 = walChecksum(raw, order, origS0, origS1)
		if origS0 != binary.BigEndian.Uint32(fh[16:20]) || origS1 != binary.BigEndian.Uint32(fh[20:24]) {
			slog.Debug("WAL 帧校验失败，忽略其后的帧")
			break
		}
		ecbDecrypt(block, page)
		outS0, outS1 = walChecksum(fh[:8], order, outS0, outS1)
		outS0, outS1 = walChecksum(page, order, outS0, outS1)
		copy(wfh, fh)
		binary.BigEndian.PutUint32(wfh[16:20], outS0)
		binary.BigEndian.PutUint32(wfh[20:24], outS1)
		w.Write(wfh)
		w.Write(page)
		frames++
	}
	if err := w.Flush(); err != nil {
		out.Close()
		return frames, err
	}
	return frames, out.Close()
}

func finalize(path, requiredTable string) error {
	db, err := sqlitex.Open(path, "")
	if err != nil {
		return fmt.Errorf("解密后的数据库无法打开：密钥不匹配或数据损坏")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var mode string
	if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(new(int), new(int), new(int)); err != nil {
		return fmt.Errorf("解密后的数据库无效：密钥不匹配或数据损坏")
	}
	if err := db.QueryRow("PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return fmt.Errorf("解密后的数据库无法切换日志模式")
	}
	pageSize, err := sqlitePageSize(path)
	if err != nil {
		return fmt.Errorf("解密后的数据库头部无效")
	}
	if err := checkPageCount(path, pageSize); err != nil {
		return err
	}
	var check string
	if err := db.QueryRow("PRAGMA quick_check(1)").Scan(&check); err != nil {
		return fmt.Errorf("解密后的数据库完整性校验失败")
	}
	if check != "ok" {
		return fmt.Errorf("解密后的数据库完整性校验失败：%s", check)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", requiredTable).Scan(&n); err != nil {
		return fmt.Errorf("解密后的数据库无法读取表结构")
	}
	if n == 0 {
		return fmt.Errorf("不支持的钉钉数据库结构（缺少 %s 表）", requiredTable)
	}
	if err := db.QueryRow(`SELECT count(*) FROM "` + requiredTable + `"`).Scan(&n); err != nil {
		return fmt.Errorf("解密后的数据库已损坏")
	}
	return nil
}

func uniqueSnapshotPath(outDir string) string {
	base := time.Now().UnixMilli()
	for i := 0; ; i++ {
		name := fmt.Sprintf("dingtalk_%d.db", base)
		if i > 0 {
			name = fmt.Sprintf("dingtalk_%d_%d.db", base, i)
		}
		p := filepath.Join(outDir, name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		base++
	}
}

func uniqueRawPath(outDir string) string {
	base := time.Now().UnixMilli()
	for i := 0; ; i++ {
		name := fmt.Sprintf("raw_%d.db", base)
		if i > 0 {
			name = fmt.Sprintf("raw_%d_%d.db", base, i)
		}
		p := filepath.Join(outDir, name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		base++
	}
}

func removeSnapshot(p string) {
	for _, s := range []string{"", "-wal", "-shm", "-journal"} {
		os.Remove(p + s)
	}
}

func buildSnapshot(accountDir, uid, outDir string) (*buildResult, error) {
	start := time.Now()
	key, err := keyFor(accountDir, uid)
	if err != nil {
		return nil, fmt.Errorf("%w：读取账号密钥失败：user_config 缺失或已损坏", ErrDecrypt)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("%w：初始化解密失败", ErrDecrypt)
	}
	src := filepath.Join(accountDir, "DBFiles", "dingtalk.db")
	if _, err := os.Stat(src); err != nil {
		return nil, errNoSource
	}
	out := uniqueSnapshotPath(outDir)
	raw := uniqueRawPath(outDir)
	var frames int
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		before := fingerprint(accountDir, uid)
		if before == "" {
			return nil, errNoSource
		}
		if err := decryptPages(src, raw, block); err != nil {
			lastErr = errDecryptIO
		} else {
			lastErr = nil
			frames = 0
			dbPageSize, perr := sqlitePageSize(raw)
			if perr == nil {
				perr = checkPageAligned(raw, dbPageSize)
			}
			if perr != nil {
				lastErr = errDecryptIO
			} else {
				st, werr := os.Stat(src + "-wal")
				switch {
				case werr != nil && !os.IsNotExist(werr):
					lastErr = errWALIO
				case werr == nil && st.Size() > 0 && st.Size() < walHeaderSize:
					lastErr = errWALIO
				case werr == nil && st.Size() >= walHeaderSize:
					if frames, werr = decryptWAL(src+"-wal", raw+"-wal", block, dbPageSize); werr != nil {
						lastErr = errWALIO
					}
				}
			}
		}
		if lastErr == nil {
			lastErr = finalize(raw, "tbconversation")
		}
		if lastErr == nil && fingerprint(accountDir, uid) != before {
			lastErr = errors.New("同步期间源数据发生变化，请重试")
		}
		if lastErr == nil {
			for _, s := range []string{"-wal", "-shm"} {
				if st, err := os.Stat(raw + s); err == nil && st.Size() == 0 {
					os.Remove(raw + s)
				}
			}
			built, berr := snapshot.Build(raw, out, uid, filepath.Clean(accountDir), before)
			removeSnapshot(raw)
			if berr != nil {
				lastErr = berr
			} else {
				st, _ := os.Stat(out)
				return &buildResult{path: out, walFrames: frames, size: st.Size(), duration: time.Since(start), fingerprint: before, syncedAt: built.SyncedAtMS}, nil
			}
		}
		removeSnapshot(raw)
		removeSnapshot(out)
		slog.Debug("解密尝试失败", "attempt", attempt)
		time.Sleep(time.Duration(attempt) * time.Second)
	}
	if errors.Is(lastErr, errNoSource) {
		return nil, lastErr
	}
	return nil, fmt.Errorf("%w：%v", ErrDecrypt, lastErr)
}
