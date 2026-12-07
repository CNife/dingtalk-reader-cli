package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

func TestDeriveKeyMatchesPythonReference(t *testing.T) {
	key, err := deriveKey("123456789", "abcsalt")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(key), "5d6b06a070e74f40"; got != want {
		t.Fatalf("key = %s, want %s", got, want)
	}
}

func TestDeriveKeyV2MatchesPythonReference(t *testing.T) {
	if got, want := string(deriveKeyV2("123456789")), "25f9e794323b4538"; got != want {
		t.Fatalf("key = %s, want %s", got, want)
	}
}

type knownVector struct {
	Key string `json:"key"`
	DB  string `json:"db"`
	WAL string `json:"wal"`
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func loadKnownVector(t *testing.T) (knownVector, []byte, []byte, []byte) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(moduleRoot(t), "testdata", "wal_vector.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v knownVector
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(v.Key)
	if err != nil {
		t.Fatal(err)
	}
	db, err := hex.DecodeString(v.DB)
	if err != nil {
		t.Fatal(err)
	}
	wal, err := hex.DecodeString(v.WAL)
	if err != nil {
		t.Fatal(err)
	}
	return v, key, db, wal
}

func TestKnownVectorKey(t *testing.T) {
	v := knownVector{}
	b, err := os.ReadFile(filepath.Join(moduleRoot(t), "testdata", "wal_vector.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	key, err := deriveKey("123456789", "abcsalt")
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(key); got != v.Key {
		t.Fatalf("derived key = %s, want vector key %s", got, v.Key)
	}
}

func TestKnownVectorDecryptAndReplay(t *testing.T) {
	_, key, dbBytes, walBytes := loadKnownVector(t)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "enc.db")
	dst := filepath.Join(dir, "plain.db")
	if err := os.WriteFile(src, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := decryptPages(src, dst, block); err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(plain, []byte("SQLite format 3\x00")) {
		t.Fatalf("decrypted page header = %x", plain[:16])
	}
	walSrc := filepath.Join(dir, "enc.db-wal")
	if err := os.WriteFile(walSrc, walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	frames, err := decryptWAL(walSrc, dst+"-wal", block, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if frames != 1 {
		t.Fatalf("frames = %d, want 1", frames)
	}
	assertVectorRows(t, dst, true)
}

func TestKnownVectorRejectsTamperedFrame(t *testing.T) {
	_, key, dbBytes, walBytes := loadKnownVector(t)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "enc.db")
	dst := filepath.Join(dir, "plain.db")
	if err := os.WriteFile(src, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := decryptPages(src, dst, block); err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Clone(walBytes)
	tampered[32+24+64] ^= 0xFF
	walSrc := filepath.Join(dir, "enc.db-wal")
	if err := os.WriteFile(walSrc, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	frames, err := decryptWAL(walSrc, dst+"-wal", block, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if frames != 0 {
		t.Fatalf("tampered frames = %d, want 0", frames)
	}
	assertVectorRows(t, dst, false)
}

func assertVectorRows(t *testing.T, path string, wantWAL bool) {
	t.Helper()
	db, err := sqlitex.Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	rows, err := db.Query(`SELECT mid FROM tbmsg_000 ORDER BY mid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if wantWAL {
		if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
			t.Fatalf("replayed rows = %v", ids)
		}
		return
	}
	if len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("rows = %v, want only the base row", ids)
	}
}

func setWALHeaderChecksum(hdr []byte) {
	var order binary.ByteOrder = binary.BigEndian
	if binary.BigEndian.Uint32(hdr) == 0x377F0682 {
		order = binary.LittleEndian
	}
	var s0, s1 uint32
	for i := 0; i < 24; i += 8 {
		s0 += order.Uint32(hdr[i:]) + s1
		s1 += order.Uint32(hdr[i+4:]) + s0
	}
	binary.BigEndian.PutUint32(hdr[24:28], s0)
	binary.BigEndian.PutUint32(hdr[28:32], s1)
}

func TestDecryptWALRejectsInvalidPageSize(t *testing.T) {
	_, key, _, walBytes := loadKnownVector(t)
	orig := bytes.Clone(walBytes)
	setWALHeaderChecksum(walBytes)
	if !bytes.Equal(walBytes[24:32], orig[24:32]) {
		t.Fatal("WAL header checksum helper disagrees with vector")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, ps := range []uint32{16, 8192} {
		tampered := bytes.Clone(walBytes)
		binary.BigEndian.PutUint32(tampered[8:12], ps)
		setWALHeaderChecksum(tampered)
		dir := t.TempDir()
		src := filepath.Join(dir, "enc.db-wal")
		if err := os.WriteFile(src, tampered, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := decryptWAL(src, filepath.Join(dir, "plain.db-wal"), block, 4096); err == nil {
			t.Fatalf("page size %d accepted", ps)
		}
	}
}

func ecbEncrypt(b cipher.Block, data []byte) {
	for i := 0; i+aes.BlockSize <= len(data); i += aes.BlockSize {
		b.Encrypt(data[i:i+aes.BlockSize], data[i:i+aes.BlockSize])
	}
}

func encryptedAccount(t *testing.T, pageSize int) (string, string, int) {
	t.Helper()
	uid := "123456789"
	accountDir := filepath.Join(t.TempDir(), uid+"_v2")
	dbDir := filepath.Join(accountDir, "DBFiles")
	if err := os.MkdirAll(dbDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dbDir, "dingtalk.db")
	db, err := sqlitex.Open(dbPath, "")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		fmt.Sprintf("PRAGMA page_size = %d", pageSize),
		"PRAGMA journal_mode = WAL",
		`CREATE TABLE tbconversation(cid TEXT)`,
		`CREATE TABLE tbmsg_000(mid INTEGER PRIMARY KEY)`,
		`INSERT INTO tbconversation VALUES('c1')`,
		`INSERT INTO tbmsg_000 VALUES(1)`,
		`INSERT INTO tbmsg_000 VALUES(999)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	var gotPageSize int
	if err := db.QueryRow("PRAGMA page_size").Scan(&gotPageSize); err != nil {
		db.Close()
		t.Fatal(err)
	}
	dbBytes, err := os.ReadFile(dbPath)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	walBytes, err := os.ReadFile(dbPath + "-wal")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if gotPageSize != pageSize {
		t.Fatalf("page size = %d, want %d", gotPageSize, pageSize)
	}
	frames := (len(walBytes) - walHeaderSize) / (walFrameHdrSize + pageSize)
	if frames == 0 {
		t.Fatal("fixture WAL has no frames")
	}
	block, err := aes.NewCipher(deriveKeyV2(uid))
	if err != nil {
		t.Fatal(err)
	}
	ecbEncrypt(block, dbBytes)
	if err := os.WriteFile(dbPath, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	walBytes = encryptWALPages(walBytes, pageSize, block)
	if err := os.WriteFile(dbPath+"-wal", walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return accountDir, uid, frames
}

func encryptWALPages(wal []byte, pageSize int, block cipher.Block) []byte {
	out := bytes.Clone(wal)
	var order binary.ByteOrder = binary.BigEndian
	if binary.BigEndian.Uint32(out) == 0x377F0682 {
		order = binary.LittleEndian
	}
	s0 := binary.BigEndian.Uint32(out[24:28])
	s1 := binary.BigEndian.Uint32(out[28:32])
	for off := walHeaderSize; off+walFrameHdrSize+pageSize <= len(out); off += walFrameHdrSize + pageSize {
		fh := out[off : off+walFrameHdrSize]
		page := out[off+walFrameHdrSize : off+walFrameHdrSize+pageSize]
		ecbEncrypt(block, page)
		s0, s1 = walChecksum(fh[:8], order, s0, s1)
		s0, s1 = walChecksum(page, order, s0, s1)
		binary.BigEndian.PutUint32(fh[16:20], s0)
		binary.BigEndian.PutUint32(fh[20:24], s1)
	}
	return out
}

func TestBuildSnapshotBindsWALToMainDBPageSize(t *testing.T) {
	for _, pageSize := range []int{4096, 8192} {
		t.Run(fmt.Sprintf("matching_%d", pageSize), func(t *testing.T) {
			accountDir, uid, frames := encryptedAccount(t, pageSize)
			res, err := buildSnapshot(accountDir, uid, t.TempDir())
			if err != nil {
				t.Fatalf("matching %d-byte page sizes rejected: %v", pageSize, err)
			}
			if res.walFrames != frames {
				t.Fatalf("replayed frames = %d, want %d", res.walFrames, frames)
			}
			db, err := sqlitex.Open(res.path, "")
			if err != nil {
				t.Fatal(err)
			}
			var mids int
			if err := db.QueryRow(`SELECT count(*) FROM tbmsg_000 WHERE mid IN (1, 999)`).Scan(&mids); err != nil {
				db.Close()
				t.Fatal(err)
			}
			db.Close()
			if mids != 2 {
				t.Fatalf("snapshot rows = %d, want 2 (WAL replay missing)", mids)
			}
		})
	}

	t.Run("mismatch", func(t *testing.T) {
		accountDir, uid, _ := encryptedAccount(t, 8192)
		walPath := filepath.Join(accountDir, "DBFiles", "dingtalk.db-wal")
		tampered, err := os.ReadFile(walPath)
		if err != nil {
			t.Fatal(err)
		}
		binary.BigEndian.PutUint32(tampered[8:12], 4096)
		if err := os.WriteFile(walPath, tampered, 0o600); err != nil {
			t.Fatal(err)
		}
		badDir := t.TempDir()
		if _, err := buildSnapshot(accountDir, uid, badDir); err == nil {
			t.Fatal("WAL page size 4096 accepted for main DB page size 8192")
		}
		entries, err := os.ReadDir(badDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("rejected snapshot published %d files", len(entries))
		}
	})
}

func TestBuildSnapshotRejectsAESAlignedButPageMisalignedDatabase(t *testing.T) {
	accountDir, uid, _ := encryptedAccount(t, 4096)
	dbPath := filepath.Join(accountDir, "DBFiles", "dingtalk.db")
	enc, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(enc)%4096 != 0 || len(enc) < 4096 {
		t.Fatalf("fixture database is %d bytes, want whole 4096-byte pages", len(enc))
	}
	truncated := enc[:len(enc)-aes.BlockSize]
	if len(truncated)%aes.BlockSize != 0 {
		t.Fatalf("truncated database is %d bytes, want AES block aligned", len(truncated))
	}
	if err := os.WriteFile(dbPath, truncated, 0o600); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	if _, err := buildSnapshot(accountDir, uid, outDir); err == nil {
		t.Fatal("AES block aligned but non-page aligned database accepted")
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("rejected snapshot published %d files", len(entries))
	}
}

func TestBuildSnapshotRejectsWholePageTruncatedDatabase(t *testing.T) {
	accountDir, uid, pages := encryptedMessagesAccount(t, 4096)
	dbPath := filepath.Join(accountDir, "DBFiles", "dingtalk.db")
	enc, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	truncated := enc[:(pages-1)*4096]
	if err := os.WriteFile(dbPath, truncated, 0o600); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	if _, err := buildSnapshot(accountDir, uid, outDir); err == nil {
		t.Fatal("whole-page truncated database accepted")
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("rejected snapshot published %d files", len(entries))
	}
}

func encryptedMessagesAccount(t *testing.T, pageSize int) (string, string, int) {
	t.Helper()
	uid := "123456789"
	accountDir := filepath.Join(t.TempDir(), uid+"_v2")
	dbDir := filepath.Join(accountDir, "DBFiles")
	if err := os.MkdirAll(dbDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dbDir, "dingtalk.db")
	db, err := sqlitex.Open(dbPath, "")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		fmt.Sprintf("PRAGMA page_size = %d", pageSize),
		`CREATE TABLE tbconversation(cid TEXT)`,
		`CREATE TABLE tbmsg_999(mid INTEGER PRIMARY KEY, body TEXT)`,
		`CREATE TABLE tbmsg_000(mid INTEGER PRIMARY KEY, body TEXT)`,
		`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 2000) ` +
			`INSERT INTO tbmsg_999 SELECT n, hex(zeroblob(64)) FROM seq`,
		`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 2000) ` +
			`INSERT INTO tbmsg_000 SELECT n, hex(zeroblob(64)) FROM seq`,
		`PRAGMA journal_mode = WAL`,
		`INSERT INTO tbconversation VALUES('c1')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	plain, err := os.ReadFile(dbPath)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	walBytes, err := os.ReadFile(dbPath + "-wal")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(plain)%pageSize != 0 {
		t.Fatalf("fixture database is %d bytes, want whole pages", len(plain))
	}
	pages := int(binary.BigEndian.Uint32(plain[28:32]))
	if pages*pageSize != len(plain) || pages < 3 {
		t.Fatalf("fixture has %d pages in %d bytes, want at least 3 whole pages", pages, len(plain))
	}
	if len(walBytes) < walHeaderSize+(walFrameHdrSize+pageSize) {
		t.Fatalf("fixture WAL is %d bytes, want at least one frame", len(walBytes))
	}
	block, err := aes.NewCipher(deriveKeyV2(uid))
	if err != nil {
		t.Fatal(err)
	}
	ecbEncrypt(block, plain)
	if err := os.WriteFile(dbPath, plain, 0o600); err != nil {
		t.Fatal(err)
	}
	walBytes = encryptWALPages(walBytes, pageSize, block)
	if err := os.WriteFile(dbPath+"-wal", walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return accountDir, uid, pages
}

func TestDecryptPagesSmallAndNonBlockMultiple(t *testing.T) {
	block, err := aes.NewCipher([]byte("0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]int{
		"nine_512_pages": 9 * 512,
		"two_512_pages":  2 * 512,
		"one_page_size":  512,
	}
	for name, size := range cases {
		t.Run(name, func(t *testing.T) {
			plain := make([]byte, size)
			for i := range plain {
				plain[i] = byte(i*7 + 3)
			}
			cipherText := bytes.Clone(plain)
			ecbEncrypt(block, cipherText)
			dir := t.TempDir()
			src := filepath.Join(dir, "enc.db")
			dst := filepath.Join(dir, "plain.db")
			if err := os.WriteFile(src, cipherText, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := decryptPages(src, dst, block); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(dst)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, plain) {
				t.Fatalf("%d-byte database not fully decrypted", size)
			}
		})
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "truncated.db")
	if err := os.WriteFile(src, bytes.Repeat([]byte{0xAA}, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := decryptPages(src, filepath.Join(dir, "out.db"), block); err == nil {
		t.Fatal("truncated database tail accepted")
	}
}

func TestSQLitePageSizeFromHeader(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		raw  uint16
		want int
	}{
		{512, 512},
		{8192, 8192},
		{1, 65536},
	} {
		path := filepath.Join(dir, fmt.Sprintf("page_%d.db", tc.raw))
		hdr := make([]byte, 100)
		copy(hdr, "SQLite format 3\x00")
		binary.BigEndian.PutUint16(hdr[16:18], tc.raw)
		if err := os.WriteFile(path, hdr, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := sqlitePageSize(path); err != nil || got != tc.want {
			t.Fatalf("raw %d: page size = %d, %v; want %d", tc.raw, got, err, tc.want)
		}
	}
	path := filepath.Join(dir, "invalid.db")
	hdr := make([]byte, 100)
	copy(hdr, "SQLite format 3\x00")
	binary.BigEndian.PutUint16(hdr[16:18], 3000)
	if err := os.WriteFile(path, hdr, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlitePageSize(path); err == nil {
		t.Fatal("invalid page size accepted")
	}
}

func TestPointerBindsSnapshotAndUID(t *testing.T) {
	dir := t.TempDir()
	v := &Vault{dataDir: dir}
	if err := ensurePrivateDir(filepath.Join(dir, "decrypted")); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(dir, "decrypted", "dingtalk_1.db")
	if err := os.WriteFile(snap, []byte("snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := v.publish(snap, "123456789"); err != nil {
		t.Fatal(err)
	}
	if path, uid, err := v.Current(); err != nil || path != snap || uid != "123456789" {
		t.Fatalf("Current = %q, %q, %v; want %q, 123456789", path, uid, err, snap)
	}
	if err := os.Remove(snap); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Current(); err == nil {
		t.Fatal("Current succeeded after snapshot removal")
	}
}
