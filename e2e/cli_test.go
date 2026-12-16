package e2e_test

import (
	"bytes"
	"crypto/aes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

const (
	testUID   = "123456789"
	testSalt  = "abcsalt"
	testPeer  = "77777777"
	testV3Key = "5d6b06a070e74f40"
	testV2Key = "25f9e794323b4538"
)

var binPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dingtalk-reader-e2e-*")
	if err != nil {
		panic(err)
	}
	binPath = filepath.Join(dir, "dingtalk-reader")
	cmd := exec.Command("go", "build", "-o", binPath, "./cmd/dingtalk-reader")
	cmd.Dir = moduleRoot()
	if out, err := cmd.CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func moduleRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			panic("go.mod not found")
		}
		dir = parent
	}
}

func runCLI(t *testing.T, home string, args ...string) (string, string, int) {
	t.Helper()
	return runBinary(t, binPath, home, args...)
}

func runBinary(t *testing.T, bin, home string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + os.TempDir(), "LANG=C.UTF-8"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return stdout.String(), stderr.String(), code
}

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func execSQL(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func buildPlain(t *testing.T, path string, withWAL bool, myUID string) ([]byte, []byte, int64) {
	t.Helper()
	cid := myUID + ":" + testPeer
	db, err := sqlitex.Open(path, "mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, db, "PRAGMA page_size=4096")
	execSQL(t, db, "PRAGMA journal_mode=WAL")
	for _, q := range []string{
		`CREATE TABLE tbconversation (cid TEXT, type INTEGER, title TEXT, memberCount INTEGER, createAt INTEGER,
			lastModify INTEGER, unreadCount INTEGER, top INTEGER, ownerId INTEGER, isNotification INTEGER,
			extension TEXT, status INTEGER)`,
		`CREATE TABLE tbuser_profile_v2 (uid INTEGER, nick TEXT, realName TEXT, userType INTEGER)`,
		`CREATE TABLE tbuser_group_nick (cid TEXT, uid INTEGER, groupNick TEXT)`,
		`CREATE TABLE tbmsg_000 (mid INTEGER, cid TEXT, senderId INTEGER, createdAt INTEGER, contentType INTEGER,
			content TEXT, recallStatus INTEGER, atIds TEXT, attachments TEXT, creatorType INTEGER, extension TEXT)`,
		`CREATE TABLE tbmsg_001 (mid INTEGER, cid TEXT, senderId INTEGER, createdAt INTEGER, contentType INTEGER,
			content TEXT, recallStatus INTEGER, atIds TEXT, attachments TEXT, creatorType INTEGER, extension TEXT)`,
		`CREATE TABLE im_image_info (primary_key INTEGER, cid TEXT, mid INTEGER, url TEXT, local_path TEXT, image_type INTEGER)`,
	} {
		execSQL(t, db, q)
	}
	mediaDir := filepath.Join(filepath.Dir(path), "media")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(mediaDir, "original.png")
	thumbPath := filepath.Join(mediaDir, "thumb.png")
	secondPath := filepath.Join(mediaDir, "second.png")
	pdfPath := filepath.Join(mediaDir, "报告.pdf")
	for p, size := range map[string]int{imgPath: 2048, thumbPath: 1024, secondPath: 3072, pdfPath: 4096} {
		if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 10, 0, 0, 0, time.Local).UnixMilli()
	for _, u := range []struct {
		uid, nick, real string
		userType        int
	}{
		{myUID, "我", "我本人", 0},
		{"77777777", "张三", "张三", 0},
		{"88888888", "机器人", "机器人", 2},
	} {
		execSQL(t, db, `INSERT INTO tbuser_profile_v2 VALUES (?, ?, ?, ?)`, u.uid, u.nick, u.real, u.userType)
	}
	execSQL(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 3, ?, ?, 0, 1, 0, 0, ?, 1)`,
		"g1", "项目群", now-100000, now-10000, `{"sceneGroupCode":"project"}`)
	execSQL(t, db, `INSERT INTO tbconversation VALUES (?, 1, ?, 2, ?, ?, 1, 0, 0, 0, '', 1)`,
		cid, "", now-100000, now-20000)
	execSQL(t, db, `INSERT INTO tbmsg_000 VALUES (1, ?, 77777777, ?, 1, ?, 0, '', '', 0, '')`,
		cid, now-60000, `{"text":"你好，这是第一条消息"}`)
	execSQL(t, db, `INSERT INTO tbmsg_000 VALUES (2, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		cid, myUID, now-30000, `{"text":"收到"}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (3, 'g1', 77777777, ?, 1, ?, 0, '', '', 0, '')`,
		now-20000, `{"text":"群消息正文"}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (4, 'g1', 77777777, ?, 1, ?, 1, '', '', 0, '')`,
		now-15000, `{"text":"这条已撤回"}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (6, 'g1', 77777777, ?, 2, ?, 0, '', '', 0, '')`,
		now-14000, `{"text":""}`)
	execSQL(t, db, `INSERT INTO im_image_info VALUES (1, 'g1', 6, ?, ?, 2)`,
		"https://example.com/original.png", imgPath)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (7, 'g1', 77777777, ?, 501, ?, 0, '', ?, 0, '')`,
		now-13000,
		`{"attachments":[{"type":501,"extension":{"f_name":"报告.pdf","f_size":4096,"f_type":"pdf","path":"`+pdfPath+`"}}]}`,
		`[{"type":501,"url":"https://example.com/f","size":4096,"extension":{"f_name":"报告.pdf","f_size":4096,"f_type":"pdf","path":"`+pdfPath+`"}}]`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (8, 'g1', 77777777, ?, 3100, ?, 0, '', '', 0, ?)`,
		now-12000,
		`{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":"回复正文"}}]}}]}}}]}`,
		`{"topicSourceMsgId":"3","topicSourceCid":"g1"}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (9, 'g1', 77777777, ?, 2950, ?, 0, '', '', 0, ?)`,
		now-11000,
		`{"attachments":[{"type":2950,"extension":{"LastMessageI18n":{"zh_CN":"卡片消息"}}}]}`,
		`{"biz_custom_title":"周报卡片","biz_custom_desc":"本周进度","biz_custom_action_url":"https://example.com/card"}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (10, 'g1', 77777777, ?, 1, ?, 0, '', '', 0, ?)`,
		now-10000, `{"text":"点赞这条"}`,
		`{"interaction":{"emotionCount":1,"sampleEmotions":[{"name":"OK","count":1}]}}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (11, 'g1', 77777777, ?, 2, ?, 0, '', '', 0, '')`,
		now-9000, `{"text":""}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (12, 'g1', 77777777, ?, 2, ?, 0, '', '', 0, '')`,
		now-8000, `{"text":""}`)
	execSQL(t, db, `INSERT INTO im_image_info VALUES (2, 'g1', 12, ?, ?, 1)`,
		"https://example.com/thumb.png_360x360q90.jpg_.webp", thumbPath)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (13, 'g1', 77777777, ?, 1, ?, 0, '', '', 0, '')`,
		now-7000, `{"text":"图集 [图片]"}`)
	execSQL(t, db, `INSERT INTO im_image_info VALUES (3, 'g1', 13, ?, ?, 2)`,
		"https://example.com/embedded.png", imgPath)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (14, 'g1', 77777777, ?, 3100, ?, 0, '', '', 0, ?)`,
		now-6000,
		`{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":"还有 "}},{"type":"image","data":{"url":"media2"}}]}}]}}}]}`,
		`{"topicSourceMsgId":"6","topicSourceCid":"g1"}`)
	execSQL(t, db, `INSERT INTO im_image_info VALUES (4, 'g1', 14, ?, ?, 2)`,
		"https://example.com/reply.png", imgPath)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (15, 'g1', 77777777, ?, 3100, ?, 0, '', '', 0, '')`,
		now-5000, `{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":"前后 "}},{"type":"image","data":{"url":"media3"}},{"type":"text","data":{"text":" 中间 "}},{"type":"image","data":{"url":"media4"}}]}}]}}}]}`)
	execSQL(t, db, `INSERT INTO im_image_info VALUES (5, 'g1', 15, ?, ?, 2)`,
		"https://example.com/first.png", imgPath)
	execSQL(t, db, `INSERT INTO im_image_info VALUES (6, 'g1', 15, ?, ?, 2)`,
		"https://example.com/second.png", secondPath)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (16, 'g1', 77777777, ?, 1, ?, 0, '', ?, 0, ?)`,
		now-4000, `{"text":""}`,
		`[{"type":501,"url":"https://example.com/attach","size":2048,"extension":{"f_name":"附件.txt","f_size":2048,"path":"`+pdfPath+`"}}]`,
		`{"interaction":{"emotionCount":1,"sampleEmotions":[{"name":"赞","count":1}]}}`)
	execSQL(t, db, "PRAGMA wal_checkpoint(FULL)")
	latest := now
	if withWAL {
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (5, 'g1', 77777777, ?, 1, ?, 0, '', '', 0, '')`,
			now, `{"text":"WAL 中的新消息"}`)
	}
	rawDB, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rawWAL []byte
	if b, err := os.ReadFile(path + "-wal"); err == nil {
		rawWAL = b
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return rawDB, rawWAL, latest
}

func encryptPages(key, data []byte) []byte {
	out := bytes.Clone(data)
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	for i := 0; i+4096 <= len(out); i += 4096 {
		for j := 0; j < 4096; j += 16 {
			block.Encrypt(out[i+j:i+j+16], out[i+j:i+j+16])
		}
	}
	return out
}

func walChecksum(data []byte, order binary.ByteOrder, s0, s1 uint32) (uint32, uint32) {
	for i := 0; i+8 <= len(data); i += 8 {
		s0 += order.Uint32(data[i:]) + s1
		s1 += order.Uint32(data[i+4:]) + s0
	}
	return s0, s1
}

func encryptWAL(key, data []byte) []byte {
	if len(data) < 32 {
		return data
	}
	out := bytes.Clone(data)
	ps := int(binary.BigEndian.Uint32(out[8:12]))
	if ps == 1 {
		ps = 65536
	}
	var order binary.ByteOrder
	switch binary.BigEndian.Uint32(out) {
	case 0x377F0682:
		order = binary.LittleEndian
	case 0x377F0683:
		order = binary.BigEndian
	default:
		return out
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	s0, s1 := walChecksum(out[:24], order, 0, 0)
	for off := 32; off+24+ps <= len(out); off += 24 + ps {
		fh := out[off : off+24]
		page := out[off+24 : off+24+ps]
		for j := 0; j+16 <= len(page); j += 16 {
			block.Encrypt(page[j:j+16], page[j:j+16])
		}
		s0, s1 = walChecksum(fh[:8], order, s0, s1)
		s0, s1 = walChecksum(page, order, s0, s1)
		binary.BigEndian.PutUint32(fh[16:20], s0)
		binary.BigEndian.PutUint32(fh[20:24], s1)
	}
	return out
}

func createV3(t *testing.T, home string) string {
	t.Helper()
	uid := testUID
	salt := testSalt
	base := filepath.Join(home, ".config", "DingTalk")
	acct := filepath.Join(base, "8126bcaa211aed172677_v3")
	plain := filepath.Join(t.TempDir(), "plain.db")
	rawDB, rawWAL, _ := buildPlain(t, plain, true, uid)
	key := []byte(testV3Key)
	mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db"), encryptPages(key, rawDB))
	if len(rawWAL) > 32 {
		mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db-wal"), encryptWAL(key, rawWAL))
	}
	cfg := base64.StdEncoding.EncodeToString([]byte(`{"salt":"` + salt + `"}`))
	mustWrite(t, filepath.Join(acct, "user_config"), []byte(cfg))
	mustWrite(t, filepath.Join(base, "log", "cef_debug.log"),
		[]byte("2026-12-07 10:00:00 INFO real_uid="+uid+" noise=1\n"))
	return acct
}

func createLinksV3(t *testing.T, home string) string {
	t.Helper()
	uid := testUID
	base := filepath.Join(home, ".config", "DingTalk")
	acct := filepath.Join(base, "8126bcaa211aed172677_v3")
	plain := filepath.Join(t.TempDir(), "plain.db")
	db, err := sqlitex.Open(plain, "mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, db, "PRAGMA page_size=4096")
	execSQL(t, db, "PRAGMA journal_mode=WAL")
	for _, q := range []string{
		`CREATE TABLE tbconversation (cid TEXT, type INTEGER, title TEXT, memberCount INTEGER, createAt INTEGER,
			lastModify INTEGER, unreadCount INTEGER, top INTEGER, ownerId INTEGER, isNotification INTEGER,
			extension TEXT, status INTEGER)`,
		`CREATE TABLE tbuser_profile_v2 (uid INTEGER, nick TEXT, realName TEXT, userType INTEGER)`,
		`CREATE TABLE tbuser_group_nick (cid TEXT, uid INTEGER, groupNick TEXT)`,
		`CREATE TABLE tbmsg_000 (mid INTEGER, cid TEXT, senderId INTEGER, createdAt INTEGER, contentType INTEGER,
			content TEXT, recallStatus INTEGER, atIds TEXT, attachments TEXT, creatorType INTEGER, extension TEXT)`,
		`CREATE TABLE tbmsg_001 (mid INTEGER, cid TEXT, senderId INTEGER, createdAt INTEGER, contentType INTEGER,
			content TEXT, recallStatus INTEGER, atIds TEXT, attachments TEXT, creatorType INTEGER, extension TEXT)`,
		`CREATE TABLE im_image_info (primary_key INTEGER, cid TEXT, mid INTEGER, url TEXT, local_path TEXT, image_type INTEGER)`,
	} {
		execSQL(t, db, q)
	}
	now := time.Now().UnixMilli()
	execSQL(t, db, `INSERT INTO tbuser_profile_v2 VALUES (?, ?, ?, ?)`, uid, "我", "我本人", 0)
	execSQL(t, db, `INSERT INTO tbuser_profile_v2 VALUES (?, ?, ?, ?)`, testPeer, "张三", "张三", 0)
	execSQL(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 1, 0, 0, '', 1)`,
		"g1", "项目群", now-100000, now-1000)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (1, 'g1', 77777777, ?, 2900, ?, 0, '', '', 0, ?)`,
		now-4000,
		`{"attachments":[{"type":2900,"extension":{"LastMessageI18n":{"zh_CN":"互动卡片"}}}]}`,
		`{"biz_custom_title":"投票卡片","biz_custom_desc":"请投票","biz_custom_action_url":"https://example.com/poll"}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (2, 'g1', 77777777, ?, 2950, ?, 0, '', '', 0, ?)`,
		now-3000,
		`{"attachments":[{"type":2950,"extension":{"LastMessageI18n":{"zh_CN":"卡片消息"}}}]}`,
		`{"biz_custom_title":"周报卡片","biz_custom_desc":"本周进度","biz_custom_action_url":"https://example.com/card"}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (3, 'g1', 77777777, ?, 1201, ?, 0, '', '', 0, '')`,
		now-2000,
		`{"attachments":[{"type":1201,"extension":{"markdown":"## 待办\n处理审批","single_url":"https://example.com/single"}}]}`)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (4, 'g1', 77777777, ?, 1201, ?, 0, '', '', 0, '')`,
		now-1000,
		`{"attachments":[{"type":1201,"extension":{"markdown":"按钮操作","btn_json":"{\"action_url\":\"https://example.com/button\"}"}}]}`)
	execSQL(t, db, "PRAGMA wal_checkpoint(FULL)")
	rawDB, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	var rawWAL []byte
	if b, err := os.ReadFile(plain + "-wal"); err == nil {
		rawWAL = b
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	key := []byte(testV3Key)
	mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db"), encryptPages(key, rawDB))
	if len(rawWAL) > 32 {
		mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db-wal"), encryptWAL(key, rawWAL))
	}
	cfg := base64.StdEncoding.EncodeToString([]byte(`{"salt":"` + testSalt + `"}`))
	mustWrite(t, filepath.Join(acct, "user_config"), []byte(cfg))
	mustWrite(t, filepath.Join(base, "log", "cef_debug.log"),
		[]byte("2026-12-07 10:00:00 INFO real_uid="+uid+" noise=1\n"))
	return acct
}

func createV2(t *testing.T, home string) string {
	t.Helper()
	uid := testUID
	base := filepath.Join(home, ".config", "DingTalk")
	acct := filepath.Join(base, uid+"_v2")
	plain := filepath.Join(t.TempDir(), "plain.db")
	rawDB, _, _ := buildPlain(t, plain, false, uid)
	mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db"), encryptPages([]byte(testV2Key), rawDB))
	return acct
}

type knownVector struct {
	Key string `json:"key"`
	DB  string `json:"db"`
	WAL string `json:"wal"`
}

func loadKnownVector(t *testing.T) knownVector {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(moduleRoot(), "testdata", "wal_vector.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v knownVector
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func createKnownVector(t *testing.T, home string) (string, string) {
	t.Helper()
	v := loadKnownVector(t)
	base := filepath.Join(home, ".config", "DingTalk")
	acct := filepath.Join(base, "8126bcaa211aed172677_v3")
	db, err := hex.DecodeString(v.DB)
	if err != nil {
		t.Fatal(err)
	}
	wal, err := hex.DecodeString(v.WAL)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db"), db)
	mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db-wal"), wal)
	cfg := base64.StdEncoding.EncodeToString([]byte(`{"salt":"` + testSalt + `"}`))
	mustWrite(t, filepath.Join(acct, "user_config"), []byte(cfg))
	mustWrite(t, filepath.Join(base, "log", "cef_debug.log"),
		[]byte("2026-12-07 10:00:00 INFO real_uid="+testUID+" noise=1\n"))
	return acct, filepath.Join(acct, "DBFiles", "dingtalk.db-wal")
}

type fileStamp struct {
	sum   string
	mtime int64
	mode  os.FileMode
}

func snapshotDir(t *testing.T, root string) (map[string]fileStamp, []string) {
	t.Helper()
	out := map[string]fileStamp{}
	var names []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		sum := sha256.Sum256(b)
		out[rel] = fileStamp{sum: hex.EncodeToString(sum[:]), mtime: info.ModTime().UnixNano(), mode: info.Mode()}
		names = append(names, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	return out, names
}

func assertPrivateData(t *testing.T, root string) {
	t.Helper()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Mode().Perm() != 0o700 {
				t.Errorf("dir %s mode = %#o, want 0700", path, info.Mode().Perm())
			}
			return nil
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("file %s mode = %#o, want 0600", path, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCLIReadsV3(t *testing.T) {
	uid := testUID
	salt := testSalt
	home := t.TempDir()
	acct := createV3(t, home)
	cid := uid + ":" + testPeer
	dataDir := filepath.Join(t.TempDir(), "data")

	before, beforeNames := snapshotDir(t, acct)

	aliasData := filepath.Join(t.TempDir(), "alias")
	if err := os.MkdirAll(aliasData, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(acct, filepath.Join(aliasData, "decrypted")); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := runCLI(t, home, "sync", "--data", aliasData)
	if code != 1 || !strings.Contains(stderr, "重叠") {
		t.Fatalf("alias data dir exit=%d stderr=%s", code, stderr)
	}

	_, stderr, code = runCLI(t, home, "sync", "--data", acct)
	if code != 1 || !strings.Contains(stderr, "重叠") {
		t.Fatalf("source data dir exit=%d stderr=%s", code, stderr)
	}

	stdout, stderr, code := runCLI(t, home, "sync", "--data", dataDir)
	if code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}
	assertPrivateData(t, dataDir)
	var first struct {
		Skipped           bool   `json:"skipped"`
		DurationMS        int64  `json:"duration_ms"`
		WALFrames         int    `json:"wal_frames"`
		LatestMessageTime int64  `json:"latest_message_time"`
		LatestMessageAt   string `json:"latest_message_at"`
		Conversations     int    `json:"conversations"`
		Users             int    `json:"users"`
	}
	if err := json.Unmarshal([]byte(stdout), &first); err != nil {
		t.Fatalf("sync json: %v (%s)", err, stdout)
	}
	if first.Skipped || first.WALFrames < 1 || first.Conversations != 2 || first.Users != 3 || first.LatestMessageTime == 0 {
		t.Fatalf("first sync = %+v", first)
	}

	stdout, stderr, code = runCLI(t, home, "sync", "--data", dataDir)
	if code != 0 {
		t.Fatalf("second sync exit=%d stderr=%s", code, stderr)
	}
	var second struct {
		Skipped       bool `json:"skipped"`
		WALFrames     int  `json:"wal_frames"`
		Conversations int  `json:"conversations"`
		Users         int  `json:"users"`
	}
	if err := json.Unmarshal([]byte(stdout), &second); err != nil {
		t.Fatal(err)
	}
	if !second.Skipped || second.WALFrames != 0 || second.Conversations != 2 || second.Users != 3 {
		t.Fatalf("second sync = %+v", second)
	}

	stdout, stderr, code = runCLI(t, home, "conversations", "--data", dataDir)
	if code != 0 {
		t.Fatalf("conversations exit=%d stderr=%s", code, stderr)
	}
	var convs struct {
		Total         int `json:"total"`
		Conversations []struct {
			CID         string `json:"cid"`
			Type        string `json:"type"`
			Title       string `json:"title"`
			MemberCount int64  `json:"member_count"`
			UnreadCount int64  `json:"unread_count"`
			IsTop       bool   `json:"is_top"`
			IsProject   bool   `json:"is_project"`
			IsBot       bool   `json:"is_bot"`
		} `json:"conversations"`
	}
	if err := json.Unmarshal([]byte(stdout), &convs); err != nil {
		t.Fatal(err)
	}
	if convs.Total != 2 || len(convs.Conversations) != 2 {
		t.Fatalf("conversations = %s", stdout)
	}
	if convs.Conversations[0].CID != "g1" || !convs.Conversations[0].IsTop || !convs.Conversations[0].IsProject || convs.Conversations[0].MemberCount != 3 {
		t.Fatalf("first conversation = %+v", convs.Conversations[0])
	}
	if convs.Conversations[1].Type != "single" || convs.Conversations[1].Title != "张三" || convs.Conversations[1].UnreadCount != 1 {
		t.Fatalf("second conversation = %+v", convs.Conversations[1])
	}

	stdout, _, code = runCLI(t, home, "conversations", "--data", dataDir, "--type", "group", "--keyword", "项目")
	if code != 0 {
		t.Fatalf("filtered conversations exit=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &convs); err != nil || convs.Total != 1 {
		t.Fatalf("filtered conversations = %s (%v)", stdout, err)
	}

	stdout, stderr, code = runCLI(t, home, "conversations", "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "项目群") || !strings.Contains(stdout, "单聊「张三」") {
		t.Fatalf("text conversations exit=%d out=%s stderr=%s", code, stdout, stderr)
	}

	stdout, stderr, code = runCLI(t, home, "messages", cid, "--data", dataDir)
	if code != 0 {
		t.Fatalf("messages exit=%d stderr=%s", code, stderr)
	}
	var msgs struct {
		Total    int `json:"total"`
		Messages []struct {
			ID           int64  `json:"mid"`
			Text         string `json:"text"`
			SenderName   string `json:"sender_name"`
			IsMine       bool   `json:"is_mine"`
			CreatedAtStr string `json:"created_at_str"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(stdout), &msgs); err != nil {
		t.Fatal(err)
	}
	if msgs.Total != 2 || len(msgs.Messages) != 2 {
		t.Fatalf("messages = %s", stdout)
	}
	if msgs.Messages[0].Text != "你好，这是第一条消息" || msgs.Messages[0].SenderName != "张三" {
		t.Fatalf("first message = %+v", msgs.Messages[0])
	}
	if !msgs.Messages[1].IsMine || msgs.Messages[1].CreatedAtStr == "" {
		t.Fatalf("second message = %+v", msgs.Messages[1])
	}

	stdout, stderr, code = runCLI(t, home, "messages", cid, "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "你好，这是第一条消息") || !strings.Contains(stdout, "我: 收到") {
		t.Fatalf("text messages exit=%d out=%s stderr=%s", code, stdout, stderr)
	}

	stdout, _, code = runCLI(t, home, "messages", "g1", "--data", dataDir)
	if code != 0 {
		t.Fatalf("group messages exit=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &msgs); err != nil || msgs.Total != 13 {
		t.Fatalf("group messages = %s (%v)", stdout, err)
	}
	if msgs.Messages[len(msgs.Messages)-1].Text != "WAL 中的新消息" {
		t.Fatalf("WAL message missing: %s", stdout)
	}

	stdout, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--format", "text")
	if code != 0 {
		t.Fatalf("group text messages exit=%d stderr=%s", code, stderr)
	}
	for _, want := range []string{"[图片(原图): ", "original.png]", "[图片(缩略图): ", "thumb.png]", "[图片(未缓存)]", "[文件: 报告.pdf (4KB) ", "/报告.pdf]", "[引用 张三: 群消息正文]", "【小程序卡片】周报卡片", "[回应: OK×1]", "图集 [图片(原图): ", "[引用 张三: [图片]]", "还有 [图片(原图): ", "前后 [图片(原图): ", "original.png] 中间 [图片(原图): ", "second.png]", "[回应: 赞×1] [文件: 附件.txt (2KB) "} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("group text messages missing %q: %s", want, stdout)
		}
	}

	stdout, _, code = runCLI(t, home, "search", "第一条", "--data", dataDir)
	if code != 0 {
		t.Fatalf("search exit=%d", code)
	}
	var found struct {
		Total    int `json:"total"`
		Messages []struct {
			ID                int64  `json:"mid"`
			ConversationTitle string `json:"conversation_title"`
			CID               string `json:"cid"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(stdout), &found); err != nil || found.Total != 1 {
		t.Fatalf("search = %s (%v)", stdout, err)
	}
	if found.Messages[0].ConversationTitle != "张三" || found.Messages[0].CID != cid {
		t.Fatalf("search result = %+v", found.Messages[0])
	}

	stdout, _, code = runCLI(t, home, "search", "WAL", "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "[项目群]") || !strings.Contains(stdout, "cid=g1") {
		t.Fatalf("text search exit=%d out=%s", code, stdout)
	}

	stdout, stderr, code = runCLI(t, home, "search", "图集", "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "图集 [图片(原图): ") {
		t.Fatalf("text search embedded image exit=%d out=%s stderr=%s", code, stdout, stderr)
	}

	stdout, _, code = runCLI(t, home, "search", "WAL", "--data", dataDir, "--from", "today", "--to", "today")
	if code != 0 {
		t.Fatalf("date search exit=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &found); err != nil || found.Total != 1 {
		t.Fatalf("date search = %s (%v)", stdout, err)
	}

	stdout, _, code = runCLI(t, home, "search", "text", "--data", dataDir)
	if code != 0 {
		t.Fatalf("key search exit=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &found); err != nil || found.Total != 0 {
		t.Fatalf("json key search = %s (%v)", stdout, err)
	}

	stdout, _, code = runCLI(t, home, "search", "第一条", "--data", dataDir, "--to", "yesterday")
	if code != 0 {
		t.Fatalf("upper bound search exit=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &found); err != nil || found.Total != 0 {
		t.Fatalf("upper bound search = %s (%v)", stdout, err)
	}

	stdout, _, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--to", "yesterday")
	if code != 0 {
		t.Fatalf("upper bound messages exit=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &msgs); err != nil || msgs.Total != 0 {
		t.Fatalf("upper bound messages = %s (%v)", stdout, err)
	}

	stdout, _, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--limit", "0", "--offset", "1")
	if code != 0 {
		t.Fatalf("unlimited offset messages exit=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &msgs); err != nil || msgs.Total != 13 || len(msgs.Messages) != 12 || msgs.Messages[0].Text != "群消息正文" {
		t.Fatalf("unlimited offset messages = %s (%v)", stdout, err)
	}

	stdout, _, code = runCLI(t, home, "search", "消息", "--data", dataDir, "--limit", "0", "--offset", "1")
	if code != 0 {
		t.Fatalf("unlimited offset search exit=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &found); err != nil || found.Total != 5 || len(found.Messages) != 4 {
		t.Fatalf("unlimited offset search = %s (%v)", stdout, err)
	}

	_, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--date", "nonsense")
	if code != 2 || !strings.Contains(stderr, "时间") {
		t.Fatalf("bad date exit=%d stderr=%s", code, stderr)
	}

	_, stderr, code = runCLI(t, home, "search", "WAL", "--data", dataDir, "--from", "开")
	if code != 2 || !strings.Contains(stderr, "时间") {
		t.Fatalf("bad range exit=%d stderr=%s", code, stderr)
	}

	fresh := filepath.Join(t.TempDir(), "fresh")
	stdout, stderr, code = runCLI(t, home, "conversations", "--data", fresh)
	if code != 3 || stdout != "" {
		t.Fatalf("no snapshot exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "尚未同步") || !strings.Contains(stderr, "sync") {
		t.Fatalf("no snapshot hint = %s", stderr)
	}

	stdout, stderr, code = runCLI(t, home, "conversations", "--data", fresh, "--sync")
	if code != 0 || !strings.Contains(stdout, `"total"`) {
		t.Fatalf("read with --sync exit=%d out=%s stderr=%s", code, stdout, stderr)
	}

	badUIDData := filepath.Join(t.TempDir(), "bad-uid")
	_, stderr, code = runCLI(t, home, "sync", "--data", badUIDData, "--uid", "11111111")
	if code != 1 {
		t.Fatalf("v3 bad uid exit=%d stderr=%s", code, stderr)
	}
	for _, secret := range []string{uid, salt, "张三", "项目群", "第一条消息", "群消息正文"} {
		if strings.Contains(stderr, secret) {
			t.Fatalf("bad uid error leaks %q: %s", secret, stderr)
		}
	}

	verboseData := filepath.Join(t.TempDir(), "verbose")
	stdout, stderr, code = runCLI(t, home, "sync", "--data", verboseData, "--force", "-v")
	if code != 0 {
		t.Fatalf("verbose sync exit=%d stderr=%s", code, stderr)
	}
	for _, secret := range []string{uid, salt, "张三", "项目群", "第一条消息", "群消息正文"} {
		if strings.Contains(stderr, secret) {
			t.Fatalf("stderr leaks %q: %s", secret, stderr)
		}
		if strings.Contains(stdout, secret) {
			t.Fatalf("sync stdout leaks %q: %s", secret, stdout)
		}
	}

	after, afterNames := snapshotDir(t, acct)
	if strings.Join(beforeNames, ",") != strings.Join(afterNames, ",") {
		t.Fatalf("source file list changed: %v -> %v", beforeNames, afterNames)
	}
	for name, b := range before {
		a, ok := after[name]
		if !ok || a.sum != b.sum || a.mtime != b.mtime || a.mode != b.mode {
			t.Fatalf("source file changed: %s", name)
		}
	}
}

func TestCLIReadsV2(t *testing.T) {
	uid := testUID
	home := t.TempDir()
	createV2(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")

	stdout, stderr, code := runCLI(t, home, "sync", "--data", dataDir)
	if code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}
	var res struct {
		Skipped       bool `json:"skipped"`
		Conversations int  `json:"conversations"`
		Users         int  `json:"users"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatal(err)
	}
	if res.Skipped || res.Conversations != 2 || res.Users != 3 {
		t.Fatalf("sync = %+v", res)
	}

	stdout, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "群消息正文") {
		t.Fatalf("messages exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
	if strings.Contains(stdout, "这条已撤回") {
		t.Fatalf("recalled message shown: %s", stdout)
	}

	stdout, _, code = runCLI(t, home, "conversations", "--data", dataDir)
	if code != 0 {
		t.Fatalf("v2 conversations exit=%d", code)
	}
	var convs struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(stdout), &convs); err != nil || convs.Total != 2 {
		t.Fatalf("v2 conversations = %s (%v)", stdout, err)
	}

	stdout, _, code = runCLI(t, home, "search", "第一条", "--data", dataDir)
	if code != 0 {
		t.Fatalf("v2 search exit=%d", code)
	}
	var found struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(stdout), &found); err != nil || found.Total != 1 {
		t.Fatalf("v2 search = %s (%v)", stdout, err)
	}

	_, stderr, code = runCLI(t, home, "sync", "--data", dataDir, "--uid", "11111111")
	if code != 1 || !strings.Contains(stderr, "UID") {
		t.Fatalf("bad uid exit=%d stderr=%s", code, stderr)
	}
	if strings.Contains(stderr, uid) {
		t.Fatalf("bad uid error leaks uid: %s", stderr)
	}
}

func TestCLIWALChecksum(t *testing.T) {
	home := t.TempDir()
	acct := createV3(t, home)
	wal := filepath.Join(acct, "DBFiles", "dingtalk.db-wal")
	b, err := os.ReadFile(wal)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 32+24 {
		t.Fatalf("wal too short: %d", len(b))
	}
	binary.BigEndian.PutUint32(b[32+16:32+20], 0xDEADBEEF)
	if err := os.WriteFile(wal, b, 0o644); err != nil {
		t.Fatal(err)
	}

	dataDir := filepath.Join(t.TempDir(), "data")
	if _, stderr, code := runCLI(t, home, "sync", "--data", dataDir); code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}
	stdout, stderr, code := runCLI(t, home, "messages", "g1", "--data", dataDir)
	if code != 0 {
		t.Fatalf("messages exit=%d stderr=%s", code, stderr)
	}
	var msgs struct {
		Total    int `json:"total"`
		Messages []struct {
			Text string `json:"text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(stdout), &msgs); err != nil || msgs.Total != 12 {
		t.Fatalf("messages = %s (%v)", stdout, err)
	}
	for _, m := range msgs.Messages {
		if m.Text == "WAL 中的新消息" {
			t.Fatalf("corrupt WAL frame accepted: %s", stdout)
		}
	}
}

func TestCLITruncatedWALHeader(t *testing.T) {
	home := t.TempDir()
	acct := createV3(t, home)
	wal := filepath.Join(acct, "DBFiles", "dingtalk.db-wal")
	b, err := os.ReadFile(wal)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) <= 32 {
		t.Fatalf("wal too short: %d", len(b))
	}
	if err := os.WriteFile(wal, b[:16], 0o644); err != nil {
		t.Fatal(err)
	}

	dataDir := filepath.Join(t.TempDir(), "data")
	_, stderr, code := runCLI(t, home, "sync", "--data", dataDir)
	if code == 0 {
		t.Fatalf("truncated WAL header accepted: %s", stderr)
	}
}

func TestCLIPrivateDataDir(t *testing.T) {
	home := t.TempDir()
	createV3(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "decrypted"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "sync_state.json.tmp"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runCLI(t, home, "sync", "--data", dataDir)
	if code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}
	assertPrivateData(t, dataDir)
}

func TestCLIKnownVector(t *testing.T) {
	home := t.TempDir()
	_, walPath := createKnownVector(t, home)
	cid := testUID + ":" + testPeer
	dataDir := filepath.Join(t.TempDir(), "data")

	_, stderr, code := runCLI(t, home, "sync", "--data", dataDir)
	if code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}
	stdout, stderr, code := runCLI(t, home, "messages", cid, "--data", dataDir, "--format", "text")
	if code != 0 {
		t.Fatalf("messages exit=%d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "向量基准消息") || !strings.Contains(stdout, "WAL 向量消息") {
		t.Fatalf("known vector messages = %s", stdout)
	}

	wal, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatal(err)
	}
	wal[32+24+64] ^= 0xFF
	if err := os.WriteFile(walPath, wal, 0o644); err != nil {
		t.Fatal(err)
	}
	tamperedDir := filepath.Join(t.TempDir(), "tampered")
	if _, stderr, code := runCLI(t, home, "sync", "--data", tamperedDir); code != 0 {
		t.Fatalf("tampered sync exit=%d stderr=%s", code, stderr)
	}
	stdout, stderr, code = runCLI(t, home, "messages", cid, "--data", tamperedDir, "--format", "text")
	if code != 0 {
		t.Fatalf("tampered messages exit=%d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "向量基准消息") || strings.Contains(stdout, "WAL 向量消息") {
		t.Fatalf("tampered vector messages = %s", stdout)
	}
}

func TestCLIOptionParsing(t *testing.T) {
	home := t.TempDir()
	createV2(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")
	if _, stderr, code := runCLI(t, home, "sync", "--data", dataDir); code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}

	for _, literal := range []string{"--help", "--version"} {
		stdout, stderr, code := runCLI(t, home, "search", "--data", dataDir, "--", literal)
		var found struct {
			Total int `json:"total"`
		}
		if code != 0 || json.Unmarshal([]byte(stdout), &found) != nil || found.Total != 0 {
			t.Fatalf("search -- %s exit=%d out=%s stderr=%s", literal, code, stdout, stderr)
		}
	}

	stdout, _, code := runCLI(t, home, "conversations", "--data", dataDir, "--help")
	if code != 0 || !strings.Contains(stdout, "用法:") {
		t.Fatalf("option --help exit=%d out=%s", code, stdout)
	}

	plainOut, _, plainCode := runCLI(t, home, "version")
	if plainCode != 0 {
		t.Fatalf("version exit=%d out=%q", plainCode, plainOut)
	}
	plain := strings.TrimSpace(plainOut)

	for _, args := range [][]string{
		{"conversations", "--data", dataDir, "--version"},
		{"sync", "--data", dataDir, "--version"},
		{"messages", "g1", "--data", dataDir, "--version"},
		{"search", "q", "--data", dataDir, "--version"},
	} {
		stdout, stderr, code := runCLI(t, home, args...)
		if code != 0 || strings.TrimSpace(stdout) != plain {
			t.Fatalf("%v exit=%d out=%q stderr=%s", args, code, stdout, stderr)
		}
	}

	for _, args := range [][]string{
		{"version", "--format", "text"},
		{"--format", "text", "version"},
		{"--data", dataDir, "version"},
	} {
		stdout, stderr, code := runCLI(t, home, args...)
		if code != 0 || strings.TrimSpace(stdout) != plain {
			t.Fatalf("%v exit=%d out=%q stderr=%s", args, code, stdout, stderr)
		}
	}
	stdout, stderr, code := runCLI(t, home, "--data", dataDir, "version", "--help")
	if code != 0 || !strings.Contains(stdout, "用法:") || !strings.Contains(stdout, "输出版本号") {
		t.Fatalf("version global help exit=%d out=%s stderr=%s", code, stdout, stderr)
	}

	_, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--uid", "11111111")
	if code != 1 || !strings.Contains(stderr, "UID") {
		t.Fatalf("mismatched uid exit=%d stderr=%s", code, stderr)
	}
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func copyWorkingTree(t *testing.T, dst string) {
	t.Helper()
	src := moduleRoot()
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == ".git" || strings.HasPrefix(rel, ".git"+string(filepath.Separator)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func buildCLI(t *testing.T, dir, bin string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-trimpath", "-o", bin, "./cmd/dingtalk-reader")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
}

func decodeVersionJSON(t *testing.T, out string) struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Date      string `json:"date"`
	GoVersion string `json:"go_version"`
	Dirty     bool   `json:"dirty"`
} {
	t.Helper()
	var info struct {
		Version   string `json:"version"`
		Commit    string `json:"commit"`
		Date      string `json:"date"`
		GoVersion string `json:"go_version"`
		Dirty     bool   `json:"dirty"`
	}
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		t.Fatalf("version json invalid: %v\n%s", err, out)
	}
	return info
}

func versionFromBuildInfo(t *testing.T, bin string) struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Date      string `json:"date"`
	GoVersion string `json:"go_version"`
	Dirty     bool   `json:"dirty"`
} {
	t.Helper()
	cmd := exec.Command("go", "version", "-m", bin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go version -m %s: %v\n%s", bin, err, out)
	}
	var modVersion, revision, vcsTime, modified string
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch {
		case fields[0] == "mod" && len(fields) >= 3:
			modVersion = fields[2]
		case fields[0] == "build":
			for _, f := range fields[1:] {
				switch {
				case strings.HasPrefix(f, "vcs.revision="):
					revision = strings.TrimPrefix(f, "vcs.revision=")
				case strings.HasPrefix(f, "vcs.time="):
					vcsTime = strings.TrimPrefix(f, "vcs.time=")
				case strings.HasPrefix(f, "vcs.modified="):
					modified = strings.TrimPrefix(f, "vcs.modified=")
				}
			}
		}
	}
	want := struct {
		Version   string `json:"version"`
		Commit    string `json:"commit"`
		Date      string `json:"date"`
		GoVersion string `json:"go_version"`
		Dirty     bool   `json:"dirty"`
	}{Version: "dev", GoVersion: runtime.Version()}
	short := revision
	if len(short) > 7 {
		short = short[:7]
	}
	if short != "" {
		want.Commit = short
		want.Date = vcsTime
		want.Dirty = modified == "true"
	}
	if modVersion != "" && modVersion != "(devel)" {
		want.Version = strings.TrimPrefix(modVersion, "v")
		if strings.HasSuffix(want.Version, "+dirty") || strings.HasSuffix(want.Version, "-dirty") {
			want.Dirty = true
		}
		return want
	}
	if short != "" {
		want.Version = "dev+" + short
		if want.Dirty {
			want.Version += "-dirty"
		}
	}
	return want
}

func TestCLIVersion(t *testing.T) {
	home := t.TempDir()
	want := versionFromBuildInfo(t, binPath)
	wantVersion := want.Version

	plain, stderr, code := runCLI(t, home, "version")
	if code != 0 || strings.Count(plain, "\n") != 1 || strings.TrimSpace(plain) != wantVersion {
		t.Fatalf("version exit=%d out=%q want=%q stderr=%s", code, plain, wantVersion, stderr)
	}
	v := strings.TrimSpace(plain)

	for _, args := range [][]string{{"--version"}, {"-version"}} {
		out, stderr, code := runCLI(t, home, args...)
		if code != 0 || strings.TrimSpace(out) != v {
			t.Fatalf("%v exit=%d out=%q stderr=%s", args, code, out, stderr)
		}
	}

	wantVerbose := regexp.MustCompile("^" + regexp.QuoteMeta(v) + ` \(commit ` + regexp.QuoteMeta(want.Commit) + `, built ` + regexp.QuoteMeta(want.Date) + `, ` + regexp.QuoteMeta(runtime.Version()) + `\)\n$`)
	verbose, stderr, code := runCLI(t, home, "version", "-v")
	if code != 0 || !wantVerbose.MatchString(verbose) {
		t.Fatalf("version -v exit=%d out=%q stderr=%s", code, verbose, stderr)
	}

	jsonOut, stderr, code := runCLI(t, home, "version", "--format", "json")
	if code != 0 {
		t.Fatalf("version json exit=%d stderr=%s", code, stderr)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &fields); err != nil {
		t.Fatalf("version json invalid: %v\n%s", err, jsonOut)
	}
	for _, key := range []string{"version", "commit", "date", "go_version", "dirty"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("version json missing %q: %s", key, jsonOut)
		}
	}
	if len(fields) != 5 {
		t.Fatalf("version json keys = %v", fields)
	}
	info := decodeVersionJSON(t, jsonOut)
	if info.Version != want.Version || info.Commit != want.Commit || info.Dirty != want.Dirty || info.Date != want.Date || info.GoVersion != runtime.Version() {
		t.Fatalf("version json = %+v, want %+v", info, want)
	}

	for _, args := range [][]string{
		{"version", "--format", "text"},
		{"version", "--format="},
		{"version", "--format", ""},
		{"--format=", "version"},
	} {
		textOut, stderr, code := runCLI(t, home, args...)
		if code != 0 || strings.TrimSpace(textOut) != v {
			t.Fatalf("%v exit=%d out=%q stderr=%s", args, code, textOut, stderr)
		}
	}

	repo := t.TempDir()
	copyWorkingTree(t, repo)
	gitOutput(t, repo, "init", "-q")
	gitOutput(t, repo, "add", "-A")
	gitOutput(t, repo, "-c", "user.name=e2e", "-c", "user.email=e2e@example.com", "commit", "-qm", "init")
	repoHead := gitOutput(t, repo, "rev-parse", "HEAD")
	repoCommit := repoHead[:7]

	cleanBin := filepath.Join(t.TempDir(), "clean")
	buildCLI(t, repo, cleanBin)
	cleanWant := versionFromBuildInfo(t, cleanBin)
	if cleanWant.Commit != repoCommit || cleanWant.Dirty || cleanWant.Version == "dev" || strings.HasSuffix(cleanWant.Version, "-dirty") || strings.HasSuffix(cleanWant.Version, "+dirty") || cleanWant.Date == "" {
		t.Fatalf("clean build info = %+v", cleanWant)
	}
	cleanOut, stderr, code := runBinary(t, cleanBin, home, "version")
	if code != 0 || strings.TrimSpace(cleanOut) != cleanWant.Version {
		t.Fatalf("clean version exit=%d out=%q want=%q stderr=%s", code, cleanOut, cleanWant.Version, stderr)
	}
	cleanJSON, stderr, code := runBinary(t, cleanBin, home, "version", "--format", "json")
	if code != 0 {
		t.Fatalf("clean version json exit=%d stderr=%s", code, stderr)
	}
	cleanInfo := decodeVersionJSON(t, cleanJSON)
	if cleanInfo != cleanWant {
		t.Fatalf("clean version json = %+v, want %+v", cleanInfo, cleanWant)
	}

	versionGo := filepath.Join(repo, "cmd", "dingtalk-reader", "version.go")
	data, err := os.ReadFile(versionGo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(versionGo, append(data, []byte("\nvar dirtyProbe = true\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	dirtyBin := filepath.Join(t.TempDir(), "dirty")
	buildCLI(t, repo, dirtyBin)
	dirtyWant := versionFromBuildInfo(t, dirtyBin)
	if dirtyWant.Commit != repoCommit || !dirtyWant.Dirty || (!strings.HasSuffix(dirtyWant.Version, "-dirty") && !strings.HasSuffix(dirtyWant.Version, "+dirty")) || dirtyWant.Date == "" {
		t.Fatalf("dirty build info = %+v", dirtyWant)
	}
	dirtyOut, stderr, code := runBinary(t, dirtyBin, home, "version")
	if code != 0 || strings.TrimSpace(dirtyOut) != dirtyWant.Version {
		t.Fatalf("dirty version exit=%d out=%q want=%q stderr=%s", code, dirtyOut, dirtyWant.Version, stderr)
	}
	dirtyJSON, stderr, code := runBinary(t, dirtyBin, home, "version", "--format", "json")
	if code != 0 {
		t.Fatalf("dirty version json exit=%d stderr=%s", code, stderr)
	}
	dirtyInfo := decodeVersionJSON(t, dirtyJSON)
	if dirtyInfo != dirtyWant {
		t.Fatalf("dirty version json = %+v, want %+v", dirtyInfo, dirtyWant)
	}

	injected := filepath.Join(t.TempDir(), "dingtalk-reader-injected")
	build := exec.Command("go", "build", "-trimpath", "-ldflags",
		"-s -w -X main.version=0.2.0 -X main.commit=abc1234 -X main.date=2026-01-02T03:04:05Z",
		"-o", injected, "./cmd/dingtalk-reader")
	build.Dir = moduleRoot()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("injected build failed: %v\n%s", err, out)
	}
	out, stderr, code := runBinary(t, injected, home, "version")
	if code != 0 || strings.TrimSpace(out) != "0.2.0" {
		t.Fatalf("injected version exit=%d out=%q stderr=%s", code, out, stderr)
	}
	out, stderr, code = runBinary(t, injected, home, "--version")
	if code != 0 || strings.TrimSpace(out) != "0.2.0" {
		t.Fatalf("injected --version exit=%d out=%q stderr=%s", code, out, stderr)
	}
	out, stderr, code = runBinary(t, injected, home, "version", "--format=")
	if code != 0 || strings.TrimSpace(out) != "0.2.0" {
		t.Fatalf("injected version --format= exit=%d out=%q stderr=%s", code, out, stderr)
	}
	out, stderr, code = runBinary(t, injected, home, "version", "-v")
	wantVerboseInjected := "0.2.0 (commit abc1234, built 2026-01-02T03:04:05Z, " + runtime.Version() + ")\n"
	if code != 0 || out != wantVerboseInjected {
		t.Fatalf("injected version -v exit=%d out=%q stderr=%s", code, out, stderr)
	}
	out, stderr, code = runBinary(t, injected, home, "version", "--format", "json")
	if code != 0 {
		t.Fatalf("injected version json exit=%d stderr=%s", code, stderr)
	}
	injectedInfo := decodeVersionJSON(t, out)
	if injectedInfo.Version != "0.2.0" || injectedInfo.Commit != "abc1234" ||
		injectedInfo.Date != "2026-01-02T03:04:05Z" || injectedInfo.GoVersion != runtime.Version() || injectedInfo.Dirty {
		t.Fatalf("injected version json = %+v", injectedInfo)
	}
}

func TestCLIUsage(t *testing.T) {
	home := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")

	_, stderr, code := runCLI(t, home, "messages", "--data", dataDir, "--around", "1")
	if code != 2 || !strings.Contains(stderr, "cid") {
		t.Fatalf("around without cid exit=%d stderr=%s", code, stderr)
	}

	_, stderr, code = runCLI(t, home, "conversations", "--data", dataDir, "--format", "xml")
	if code != 2 || !strings.Contains(stderr, "--format") {
		t.Fatalf("bad format exit=%d stderr=%s", code, stderr)
	}

	_, stderr, code = runCLI(t, home, "nope")
	if code != 2 || !strings.Contains(stderr, "未知命令") {
		t.Fatalf("unknown command exit=%d stderr=%s", code, stderr)
	}

	stdout, _, code := runCLI(t, home, "version")
	if code != 0 || strings.TrimSpace(stdout) == "" {
		t.Fatalf("version exit=%d out=%q", code, stdout)
	}
}

func buildFeature(t *testing.T, path, myUID string) []byte {
	t.Helper()
	peer := "77777777"
	peerB := "66666666"
	bot := "88888888"
	single := myUID + ":" + peer
	botSingle := myUID + ":" + bot
	db, err := sqlitex.Open(path, "mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, db, "PRAGMA page_size=4096")
	execSQL(t, db, "PRAGMA journal_mode=WAL")
	for _, q := range []string{
		`CREATE TABLE tbconversation (cid TEXT, type INTEGER, title TEXT, memberCount INTEGER, createAt INTEGER,
			lastModify INTEGER, unreadCount INTEGER, top INTEGER, ownerId INTEGER, isNotification INTEGER,
			extension TEXT, status INTEGER)`,
		`CREATE TABLE tbuser_profile_v2 (uid INTEGER, nick TEXT, realName TEXT, nickPinyin TEXT,
			alias TEXT, mobile TEXT, email TEXT, userType INTEGER)`,
		`CREATE TABLE tbuser_alias_name (uid INTEGER, aliasName TEXT)`,
		`CREATE TABLE tbuser_group_nick (cid TEXT, uid INTEGER, groupNick TEXT, memberExtension TEXT)`,
		`CREATE TABLE tbmsg_000 (mid INTEGER, cid TEXT, senderId INTEGER, createdAt INTEGER, contentType INTEGER,
			content TEXT, recallStatus INTEGER, atIds TEXT, attachments TEXT, creatorType INTEGER, extension TEXT)`,
		`CREATE TABLE tbmsg_001 (mid INTEGER, cid TEXT, senderId INTEGER, createdAt INTEGER, contentType INTEGER,
			content TEXT, recallStatus INTEGER, atIds TEXT, attachments TEXT, creatorType INTEGER, extension TEXT)`,
		`CREATE TABLE im_image_info (primary_key INTEGER, cid TEXT, mid INTEGER, url TEXT, local_path TEXT, image_type INTEGER)`,
	} {
		execSQL(t, db, q)
	}
	base := time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 10, 0, 0, 0, time.Local)
	ms := func(seconds int64) int64 { return base.UnixMilli() + seconds*1000 }

	for _, u := range []struct {
		uid, nick, real, pinyin, alias, mobile, email string
		userType                                      int
	}{
		{myUID, "我", "我本人", "wobenren", "", "", "", 0},
		{peer, "张三", "张三", "zhangsan", "阿三", "13800000001", "zs@example.com", 0},
		{peerB, "王五", "王五", "wangwu", "", "", "", 0},
		{bot, "机器人", "机器人", "jiqiren", "", "", "", 2},
	} {
		execSQL(t, db, `INSERT INTO tbuser_profile_v2 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			u.uid, u.nick, u.real, u.pinyin, u.alias, u.mobile, u.email, u.userType)
	}
	execSQL(t, db, `INSERT INTO tbuser_alias_name VALUES (?, ?)`, peer, "老张")
	execSQL(t, db, `INSERT INTO tbuser_group_nick VALUES (?, ?, ?, ?)`, "g1", peer, "张三（项目）", `{"role":"负责人"}`)
	execSQL(t, db, `INSERT INTO tbuser_group_nick VALUES (?, ?, ?, ?)`, "g1", peerB, "老王", "")

	conv := func(cid string, typ int, title string, members, last, unread, top, owner int64, ext string, status int) {
		execSQL(t, db, `INSERT INTO tbconversation VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
			cid, typ, title, members, ms(-100), last, unread, top, owner, ext, status)
	}
	conv(single, 1, "", 2, ms(300), 3, 0, 0, "", 1)
	conv("g1", 2, "项目群", 4, ms(180), 2, 1, 77777777, `{"sceneGroupCode":"project"}`, 1)
	conv("g2", 2, "项目二", 3, ms(60), 0, 0, 66666666, `{"sceneGroupCode":"project"}`, 1)
	conv("g3", 2, "普通群", 2, ms(30), 1, 0, 0, "", 1)
	conv(botSingle, 1, "", 2, ms(10), 1, 0, 0, "", 1)
	conv("g4", 2, "已归档", 2, ms(-5000), 0, 0, 0, "", 0)

	msg := func(table string, mid, cid, sender string, created int64, text, at string) {
		execSQL(t, db, `INSERT INTO "`+table+`" VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
			mid, cid, sender, created, `{"text":"`+text+`"}`, at)
	}
	msg("tbmsg_000", "1", single, peer, ms(0), "单聊问题", "")
	msg("tbmsg_000", "2", single, myUID, ms(30), "单聊回答", "")
	msg("tbmsg_000", "3", single, peer, ms(120), "单聊追问", "")
	msg("tbmsg_001", "10", "g1", peer, ms(40), "群消息一", "")
	msg("tbmsg_001", "11", "g1", myUID, ms(50), "我来过", "")
	msg("tbmsg_001", "12", "g1", peer, ms(60), "各位 @所有人 通知", "")
	msg("tbmsg_001", "13", "g1", peerB, ms(180), "@"+myUID+" 请查看", `{"`+myUID+`":"我"}`)
	msg("tbmsg_001", "20", "g2", peerB, ms(60), "项目二消息", "")
	msg("tbmsg_001", "21", "g3", peerB, ms(30), "普通群消息", "")
	msg("tbmsg_001", "30", botSingle, bot, ms(10), "机器人播报", "")

	execSQL(t, db, "PRAGMA wal_checkpoint(FULL)")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return raw
}

func createFeature(t *testing.T, home string) string {
	t.Helper()
	acct := filepath.Join(home, ".config", "DingTalk", testUID+"_v2")
	plain := filepath.Join(t.TempDir(), "plain.db")
	raw := buildFeature(t, plain, testUID)
	mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db"), encryptPages([]byte(testV2Key), raw))
	return acct
}

func setupFeature(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	createFeature(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")
	if _, stderr, code := runCLI(t, home, "sync", "--data", dataDir); code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}
	return home, dataDir
}

func TestCLIQueryOverview(t *testing.T) {
	home, dataDir := setupFeature(t)
	single := testUID + ":77777777"

	stdout, stderr, code := runCLI(t, home, "status", "--data", dataDir)
	if code != 0 {
		t.Fatalf("status exit=%d stderr=%s", code, stderr)
	}
	var status struct {
		Snapshot          string `json:"snapshot"`
		UID               string `json:"uid"`
		SyncedAt          string `json:"synced_at"`
		LatestMessageAt   string `json:"latest_message_at"`
		LatestMessageTime int64  `json:"latest_message_time"`
		Conversations     int    `json:"conversations"`
		Users             int    `json:"users"`
		Messages          int64  `json:"messages"`
	}
	if err := json.Unmarshal([]byte(stdout), &status); err != nil {
		t.Fatal(err)
	}
	if status.UID != testUID || status.Snapshot == "" || status.SyncedAt == "" {
		t.Fatalf("status = %+v", status)
	}
	if status.Conversations != 5 || status.Users != 4 || status.Messages != 10 || status.LatestMessageTime == 0 {
		t.Fatalf("status stats = %+v", status)
	}
	if _, err := os.Stat(status.Snapshot); err != nil {
		t.Fatalf("snapshot path = %s: %v", status.Snapshot, err)
	}
	stdout, _, code = runCLI(t, home, "status", "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "快照:") || !strings.Contains(stdout, "账号: "+testUID) || !strings.Contains(stdout, "会话 5 个") {
		t.Fatalf("status text exit=%d out=%s", code, stdout)
	}
	before, beforeNames := snapshotDir(t, dataDir)
	dirs := []string{dataDir, filepath.Join(dataDir, "decrypted")}
	for _, dir := range dirs {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, stderr, code := runCLI(t, home, "status", "--data", dataDir); code != 0 {
		t.Fatalf("read-only status exit=%d stderr=%s", code, stderr)
	}
	for _, dir := range dirs {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Fatalf("status changed %s mode to %#o", dir, info.Mode().Perm())
		}
	}
	after, afterNames := snapshotDir(t, dataDir)
	if strings.Join(beforeNames, ",") != strings.Join(afterNames, ",") {
		t.Fatalf("status created files: %v -> %v", beforeNames, afterNames)
	}
	for name, b := range before {
		a := after[name]
		if a.sum != b.sum || a.mtime != b.mtime {
			t.Fatalf("status modified %s", name)
		}
	}

	type convList struct {
		Total         int `json:"total"`
		Conversations []struct {
			CID        string `json:"cid"`
			Title      string `json:"title"`
			IsArchived bool   `json:"is_archived"`
			Awaiting   *struct {
				Reason   string `json:"reason"`
				LastText string `json:"last_text"`
			} `json:"awaiting"`
		} `json:"conversations"`
	}
	list := func(args ...string) convList {
		t.Helper()
		stdout, stderr, code := runCLI(t, home, append([]string{"conversations", "--data", dataDir}, args...)...)
		if code != 0 {
			t.Fatalf("conversations %v exit=%d stderr=%s", args, code, stderr)
		}
		var out convList
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if c := list(); c.Total != 5 || c.Conversations[0].CID != "g1" {
		t.Fatalf("conversations = %+v", c)
	}
	if c := list("--no-bots"); c.Total != 4 {
		t.Fatalf("no-bots conversations = %+v", c)
	}
	if c := list("--project-only"); c.Total != 2 {
		t.Fatalf("project-only conversations = %+v", c)
	}
	if c := list("--include-archived"); c.Total != 6 || !c.Conversations[5].IsArchived {
		t.Fatalf("include-archived conversations = %+v", c)
	}
	if c := list("--keyword", "老张"); c.Total != 1 || c.Conversations[0].CID != single {
		t.Fatalf("alias keyword conversations = %+v", c)
	}
	if c := list("--keyword", "zhang"); c.Total != 1 || c.Conversations[0].CID != single {
		t.Fatalf("pinyin keyword conversations = %+v", c)
	}
	if c := list("--no-top"); c.Total != 5 || c.Conversations[0].CID != single {
		t.Fatalf("no-top conversations = %+v", c)
	}
	if c := list("--active-since", "today"); c.Total != 5 {
		t.Fatalf("active-since conversations = %+v", c)
	}
	awaiting := list("--awaiting-reply")
	if awaiting.Total != 2 {
		t.Fatalf("awaiting conversations = %+v", awaiting)
	}
	reasons := map[string]string{}
	for _, c := range awaiting.Conversations {
		if c.Awaiting == nil {
			t.Fatalf("missing awaiting detail: %+v", c)
		}
		reasons[c.CID] = c.Awaiting.Reason
	}
	if reasons["g1"] != "群里@我未回复" || reasons[single] != "单聊未回复" {
		t.Fatalf("awaiting reasons = %+v", reasons)
	}
	stdout, _, code = runCLI(t, home, "conversations", "--data", dataDir, "--awaiting-reply", "--format", "text")
	if code != 0 || !strings.Contains(stdout, "待回复") || !strings.Contains(stdout, "单聊追问") {
		t.Fatalf("awaiting text exit=%d out=%s", code, stdout)
	}
	if c := list("--unread-only"); c.Total != 4 {
		t.Fatalf("unread-only conversations = %+v", c)
	}
	if c := list("--unread-only", "--no-bots"); c.Total != 3 {
		t.Fatalf("unread-only no-bots conversations = %+v", c)
	}
	if _, _, code := runCLI(t, home, "conversations", "--data", dataDir, "--active-since", "nonsense"); code != 2 {
		t.Fatalf("bad active-since exit=%d", code)
	}

	stdout, stderr, code = runCLI(t, home, "unread", "--data", dataDir)
	if code != 0 {
		t.Fatalf("unread exit=%d stderr=%s", code, stderr)
	}
	var unread struct {
		Total         int `json:"total"`
		Conversations []struct {
			CID        string `json:"cid"`
			MentionsMe bool   `json:"mentions_me"`
			Unread     int64  `json:"unread"`
			Messages   []struct {
				MID    int64  `json:"mid"`
				IsMine bool   `json:"is_mine"`
				Text   string `json:"text"`
			} `json:"messages"`
		} `json:"conversations"`
	}
	if err := json.Unmarshal([]byte(stdout), &unread); err != nil {
		t.Fatal(err)
	}
	if unread.Total != 4 || unread.Conversations[0].CID != "g1" || !unread.Conversations[0].MentionsMe {
		t.Fatalf("unread = %+v", unread)
	}
	for _, c := range unread.Conversations {
		if len(c.Messages) == 0 {
			t.Fatalf("unread %s has no messages", c.CID)
		}
		for _, m := range c.Messages {
			if m.IsMine || m.MID == 0 {
				t.Fatalf("unread message = %+v", m)
			}
		}
	}
	stdout, _, code = runCLI(t, home, "unread", "--data", dataDir, "--max-messages", "1", "--no-bots")
	if code != 0 || strings.Contains(stdout, `"cid": "`+testUID+":88888888") {
		t.Fatalf("unread filtered exit=%d out=%s", code, stdout)
	}
	if err := json.Unmarshal([]byte(stdout), &unread); err != nil || unread.Total != 3 {
		t.Fatalf("unread filtered = %s (%v)", stdout, err)
	}
	for _, c := range unread.Conversations {
		if len(c.Messages) != 1 {
			t.Fatalf("unread max=1 = %+v", c)
		}
	}
	stdout, _, code = runCLI(t, home, "unread", "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "@我") || !strings.Contains(stdout, "请查看") {
		t.Fatalf("unread text exit=%d out=%s", code, stdout)
	}

	stdout, stderr, code = runCLI(t, home, "contacts", "老张", "--data", dataDir)
	if code != 0 {
		t.Fatalf("contacts exit=%d stderr=%s", code, stderr)
	}
	var contacts struct {
		Total    int `json:"total"`
		Contacts []struct {
			UID       int64    `json:"uid"`
			Name      string   `json:"name"`
			Alias     string   `json:"alias"`
			Aliases   []string `json:"aliases"`
			SingleCID string   `json:"single_cid"`
			Groups    []struct {
				CID   string `json:"cid"`
				Title string `json:"title"`
			} `json:"groups"`
		} `json:"contacts"`
	}
	if err := json.Unmarshal([]byte(stdout), &contacts); err != nil {
		t.Fatal(err)
	}
	if contacts.Total != 1 || contacts.Contacts[0].UID != 77777777 || contacts.Contacts[0].Name != "张三" {
		t.Fatalf("contacts = %+v", contacts)
	}
	peer := contacts.Contacts[0]
	if peer.Alias != "阿三" || len(peer.Aliases) != 1 || peer.Aliases[0] != "老张" {
		t.Fatalf("contact profile = %+v", peer)
	}
	var rawContacts map[string]any
	if err := json.Unmarshal([]byte(stdout), &rawContacts); err != nil {
		t.Fatal(err)
	}
	contactObj := rawContacts["contacts"].([]any)[0].(map[string]any)
	for _, field := range []string{"nick", "pinyin", "is_bot", "mobile", "email"} {
		if _, ok := contactObj[field]; ok {
			t.Fatalf("contacts JSON leaked field %q: %s", field, stdout)
		}
	}
	if peer.SingleCID != single || len(peer.Groups) != 1 || peer.Groups[0].CID != "g1" {
		t.Fatalf("contact relations = %+v", peer)
	}
	stdout, _, code = runCLI(t, home, "contacts", "zhang", "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "张三") || !strings.Contains(stdout, "共同群:项目群") {
		t.Fatalf("contacts text exit=%d out=%s", code, stdout)
	}
	stdout, _, code = runCLI(t, home, "contacts", "--data", dataDir, "--no-bots")
	if code != 0 {
		t.Fatalf("contacts no-bots exit=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &contacts); err != nil || contacts.Total != 2 {
		t.Fatalf("contacts no-bots = %s (%v)", stdout, err)
	}

	stdout, stderr, code = runCLI(t, home, "members", "g1", "--data", dataDir)
	if code != 0 {
		t.Fatalf("members exit=%d stderr=%s", code, stderr)
	}
	var members struct {
		Total   int    `json:"total"`
		CID     string `json:"cid"`
		Title   string `json:"title"`
		Members []struct {
			UID       int64  `json:"uid"`
			Name      string `json:"name"`
			GroupNick string `json:"group_nick"`
			Role      string `json:"role"`
			IsOwner   bool   `json:"is_owner"`
			Messages  int64  `json:"messages"`
		} `json:"members"`
	}
	if err := json.Unmarshal([]byte(stdout), &members); err != nil {
		t.Fatal(err)
	}
	if members.Total != 3 || members.CID != "g1" || members.Title != "项目群" {
		t.Fatalf("members = %+v", members)
	}
	if !members.Members[0].IsOwner || members.Members[0].UID != 77777777 || members.Members[0].Messages != 2 {
		t.Fatalf("owner member = %+v", members.Members[0])
	}
	if members.Members[0].GroupNick != "张三（项目）" || members.Members[0].Role != "负责人" {
		t.Fatalf("owner member profile = %+v", members.Members[0])
	}
	stdout, _, code = runCLI(t, home, "members", "g1", "--data", dataDir, "--keyword", "老王", "--format", "text")
	if code != 0 || !strings.Contains(stdout, "王五") || !strings.Contains(stdout, "发言1") {
		t.Fatalf("members keyword exit=%d out=%s", code, stdout)
	}
	_, stderr, code = runCLI(t, home, "members", single, "--data", dataDir)
	if code != 2 || !strings.Contains(stderr, "群聊") {
		t.Fatalf("members single exit=%d stderr=%s", code, stderr)
	}
}

func TestCLIAwaitingFilters(t *testing.T) {
	home, dataDir := setupFeature(t)
	stdout, stderr, code := runCLI(t, home, "status", "--data", dataDir)
	if code != 0 {
		t.Fatalf("status exit=%d stderr=%s", code, stderr)
	}
	var snap struct {
		Snapshot string `json:"snapshot"`
	}
	if err := json.Unmarshal([]byte(stdout), &snap); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitex.Open(snap.Snapshot, "mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 10, 0, 0, 0, time.Local)
	ms := func(seconds int64) int64 { return base.UnixMilli() + seconds*1000 }
	at := `{"` + testUID + `":"我"}`
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		80, "g4", "66666666", ms(1000), `{"text":"归档群 @你"}`, at)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		81, "g2", "66666666", ms(1100), `{"text":"项目二群 @你 请回复"}`, at)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 102, ?, 0, '', '', 2, '')`,
		82, "g2", testUID, ms(1200), `{"text":"系统记录"}`)
	old := ms(-8 * 24 * 3600)
	execSQL(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
		"g5", "旧群", ms(0), old)
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		83, "g5", "66666666", old, `{"text":"旧群 @你"}`, at)
	execSQL(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
		"g6", "日程群", ms(0), ms(1300))
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2950, ?, 0, ?, '', 0, ?)`,
		84, "g6", "66666666", ms(1300),
		`{"attachments":[{"type":2950,"extension":{"LastMessageI18n":{"zh_CN":"日程提醒"}}}]}`, at,
		`{"biz_custom_title":"日程提醒"}`)
	execSQL(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
		"g7", "已读群", ms(0), ms(1400))
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, ?)`,
		85, "g7", "66666666", ms(1400), `{"text":"@你 请确认"}`, at,
		`{"interaction":{"emotionCount":1,"sampleEmotions":[{"name":"OK","count":1,"uids":[`+testUID+`]}]}}`)
	execSQL(t, db, "PRAGMA wal_checkpoint(TRUNCATE)")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	type awaitingConv struct {
		CID      string `json:"cid"`
		Awaiting *struct {
			LastMID int64 `json:"last_mid"`
		} `json:"awaiting"`
	}
	list := func(args ...string) (int, map[string]awaitingConv) {
		t.Helper()
		stdout, stderr, code := runCLI(t, home, append([]string{"conversations", "--data", dataDir}, args...)...)
		if code != 0 {
			t.Fatalf("conversations %v exit=%d stderr=%s", args, code, stderr)
		}
		var out struct {
			Total         int            `json:"total"`
			Conversations []awaitingConv `json:"conversations"`
		}
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			t.Fatal(err)
		}
		byCID := map[string]awaitingConv{}
		for _, c := range out.Conversations {
			byCID[c.CID] = c
		}
		return out.Total, byCID
	}

	total, byCID := list("--awaiting-reply")
	if total != 3 {
		t.Fatalf("default awaiting total=%d convs=%+v", total, byCID)
	}
	if c, ok := byCID["g2"]; !ok || c.Awaiting == nil || c.Awaiting.LastMID != 81 {
		t.Fatalf("system message counted as my reply: %+v", byCID)
	}
	if _, ok := byCID["g4"]; ok {
		t.Fatalf("archived awaiting leaked without --include-archived: %+v", byCID)
	}
	if _, ok := byCID[testUID+":88888888"]; ok {
		t.Fatalf("bot awaiting leaked by default: %+v", byCID)
	}
	for _, cid := range []string{"g5", "g6", "g7"} {
		if _, ok := byCID[cid]; ok {
			t.Fatalf("filtered awaiting leaked %s: %+v", cid, byCID)
		}
	}

	total, byCID = list("--awaiting-reply", "--include-archived")
	if total != 4 {
		t.Fatalf("awaiting include-archived total=%d convs=%+v", total, byCID)
	}
	if c, ok := byCID["g4"]; !ok || c.Awaiting == nil || c.Awaiting.LastMID != 80 {
		t.Fatalf("archived awaiting missing with --include-archived: %+v", byCID)
	}

	total, byCID = list("--awaiting-reply", "--no-bots")
	if total != 3 {
		t.Fatalf("awaiting no-bots total=%d convs=%+v", total, byCID)
	}
	if _, ok := byCID[testUID+":88888888"]; ok {
		t.Fatalf("bot awaiting leaked with --no-bots: %+v", byCID)
	}

	total, byCID = list("--awaiting-reply", "--include-archived", "--no-bots")
	if total != 4 {
		t.Fatalf("awaiting include-archived no-bots total=%d convs=%+v", total, byCID)
	}
	if _, ok := byCID["g4"]; !ok {
		t.Fatalf("archived awaiting missing with combined filters: %+v", byCID)
	}

	total, byCID = list("--awaiting-reply", "--awaiting-since", "all")
	if total != 4 {
		t.Fatalf("awaiting-since all total=%d convs=%+v", total, byCID)
	}
	if c, ok := byCID["g5"]; !ok || c.Awaiting == nil || c.Awaiting.LastMID != 83 {
		t.Fatalf("awaiting-since all missing old mention: %+v", byCID)
	}
	for _, cid := range []string{"g6", "g7"} {
		if _, ok := byCID[cid]; ok {
			t.Fatalf("awaiting-since all leaked noise %s: %+v", cid, byCID)
		}
	}
	for _, since := range []string{"2020-01-01", "-30"} {
		total, byCID = list("--awaiting-reply", "--awaiting-since", since)
		if total != 4 {
			t.Fatalf("awaiting-since %s total=%d convs=%+v", since, total, byCID)
		}
		if _, ok := byCID["g5"]; !ok {
			t.Fatalf("awaiting-since %s missing old mention: %+v", since, byCID)
		}
	}
}

func TestCLIMessageFlow(t *testing.T) {
	home, dataDir := setupFeature(t)
	single := testUID + ":77777777"

	type msgList struct {
		Total    int `json:"total"`
		Messages []struct {
			MID               int64  `json:"mid"`
			CID               string `json:"cid"`
			Text              string `json:"text"`
			SenderID          int64  `json:"sender_id"`
			ConversationTitle string `json:"conversation_title"`
		} `json:"messages"`
	}
	runList := func(args ...string) msgList {
		t.Helper()
		stdout, stderr, code := runCLI(t, home, append([]string{"messages", "--data", dataDir}, args...)...)
		if code != 0 {
			t.Fatalf("messages %v exit=%d stderr=%s", args, code, stderr)
		}
		var out msgList
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			t.Fatalf("%v: %v (%s)", args, err, stdout)
		}
		return out
	}

	feed := runList()
	if feed.Total != 10 || len(feed.Messages) != 10 || feed.Messages[0].MID != 13 {
		t.Fatalf("cross feed = %+v", feed)
	}
	if feed.Messages[1].MID != 3 || feed.Messages[2].MID != 20 {
		t.Fatalf("cross feed order = %+v", feed.Messages)
	}
	stdout, _, code := runCLI(t, home, "messages", "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "[项目群]") || !strings.Contains(stdout, "cid=g1") {
		t.Fatalf("cross feed text exit=%d out=%s", code, stdout)
	}
	if feed := runList("--mentions-me"); feed.Total != 1 || feed.Messages[0].MID != 13 {
		t.Fatalf("mentions-me = %+v", feed)
	}
	if feed := runList("--mentions-me", "--limit", "1"); feed.Total != 1 || len(feed.Messages) != 1 || feed.Messages[0].MID != 13 {
		t.Fatalf("mentions-me paging = %+v", feed)
	}
	if feed := runList("--mentions-me", "--limit", "1", "--offset", "1"); feed.Total != 1 || len(feed.Messages) != 0 {
		t.Fatalf("mentions-me offset = %+v", feed)
	}
	if feed := runList("--mentions-all"); feed.Total != 1 || feed.Messages[0].MID != 12 {
		t.Fatalf("mentions-all = %+v", feed)
	}
	if feed := runList("--sender", "王五"); feed.Total != 3 {
		t.Fatalf("sender = %+v", feed)
	}
	for _, m := range runList("--sender", "王五").Messages {
		if m.SenderID != 66666666 {
			t.Fatalf("sender leaked %+v", m)
		}
	}
	if feed := runList("--no-bots"); feed.Total != 9 {
		t.Fatalf("no-bots feed = %+v", feed)
	}
	if feed := runList("--limit", "2", "--offset", "1"); feed.Total != 10 || feed.Messages[0].MID != 3 || feed.Messages[1].MID != 20 {
		t.Fatalf("feed paging = %+v", feed)
	}
	if feed := runList("--from", "today"); feed.Total != 10 {
		t.Fatalf("feed today = %+v", feed)
	}
	if feed := runList("--date", "yesterday"); feed.Total != 0 {
		t.Fatalf("feed yesterday = %+v", feed)
	}

	if feed := runList(single, "--limit", "1"); feed.Total != 3 || len(feed.Messages) != 1 || feed.Messages[0].MID != 3 {
		t.Fatalf("single paging = %+v", feed)
	}

	stdout, _, code = runCLI(t, home, "messages", "--data", dataDir, "--group-by-conv")
	if code != 0 {
		t.Fatalf("group-by-conv exit=%d", code)
	}
	var grouped struct {
		Total  int `json:"total"`
		Groups []struct {
			CID      string `json:"cid"`
			Title    string `json:"title"`
			Type     string `json:"type"`
			Messages []struct {
				MID int64 `json:"mid"`
			} `json:"messages"`
		} `json:"groups"`
	}
	if err := json.Unmarshal([]byte(stdout), &grouped); err != nil {
		t.Fatal(err)
	}
	if grouped.Total != 10 || len(grouped.Groups) != 5 {
		t.Fatalf("grouped = %+v", grouped)
	}
	order := []string{single, testUID + ":88888888", "g1", "g2", "g3"}
	for i, cid := range order {
		if grouped.Groups[i].CID != cid {
			t.Fatalf("group order[%d] = %s, want %s (%+v)", i, grouped.Groups[i].CID, cid, grouped.Groups)
		}
	}
	if grouped.Groups[2].Title != "项目群" || len(grouped.Groups[2].Messages) != 4 {
		t.Fatalf("g1 group = %+v", grouped.Groups[2])
	}
	stdout, _, code = runCLI(t, home, "messages", "--data", dataDir, "--group-by-conv", "--no-bots", "--format", "text")
	if code != 0 || strings.Contains(stdout, "机器人播报") || !strings.Contains(stdout, "[项目群] 项目群") {
		t.Fatalf("grouped text exit=%d out=%s", code, stdout)
	}

	stdout, _, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--around", "12", "--context", "1")
	if code != 0 {
		t.Fatalf("around exit=%d", code)
	}
	var around struct {
		Total    int   `json:"total"`
		Around   int64 `json:"around"`
		Messages []struct {
			MID int64 `json:"mid"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(stdout), &around); err != nil {
		t.Fatal(err)
	}
	if around.Total != 3 || around.Around != 12 || around.Messages[1].MID != 12 {
		t.Fatalf("around = %+v", around)
	}
	stdout, _, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--around", "12", "--context", "1", "--format", "text")
	if code != 0 || !strings.Contains(stdout, "▶ [#12]") {
		t.Fatalf("around text exit=%d out=%s", code, stdout)
	}
	if feed := runList(testUID+":88888888", "--around", "30", "--no-bots"); feed.Total != 0 || len(feed.Messages) != 0 {
		t.Fatalf("around bot with --no-bots = %+v", feed)
	}

	type searchList struct {
		Total    int `json:"total"`
		Messages []struct {
			MID  int64  `json:"mid"`
			CID  string `json:"cid"`
			Text string `json:"text"`
		} `json:"messages"`
	}
	runSearch := func(args ...string) searchList {
		t.Helper()
		stdout, stderr, code := runCLI(t, home, append([]string{"search", "--data", dataDir}, args...)...)
		if code != 0 {
			t.Fatalf("search %v exit=%d stderr=%s", args, code, stderr)
		}
		var out searchList
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			t.Fatalf("%v: %v (%s)", args, err, stdout)
		}
		return out
	}

	if found := runSearch("项目", "消息"); found.Total != 1 || found.Messages[0].MID != 20 {
		t.Fatalf("search AND = %+v", found)
	}
	if found := runSearch(`"项目二消息"`); found.Total != 1 || found.Messages[0].MID != 20 {
		t.Fatalf("search phrase = %+v", found)
	}
	if found := runSearch("消息", "--sender", "王五"); found.Total != 2 {
		t.Fatalf("search sender = %+v", found)
	}
	if found := runSearch("消息", "--type", "group"); found.Total != 3 {
		t.Fatalf("search type = %+v", found)
	}
	if found := runSearch("消息", "--cid", "g1"); found.Total != 1 || found.Messages[0].MID != 10 {
		t.Fatalf("search cid = %+v", found)
	}
	if found := runSearch("请查看", "--mentions-me"); found.Total != 1 || found.Messages[0].MID != 13 {
		t.Fatalf("search mentions = %+v", found)
	}
	if found := runSearch("机器人", "--no-bots"); found.Total != 0 {
		t.Fatalf("search no-bots = %+v", found)
	}
	if found := runSearch("机器人"); found.Total != 1 || found.Messages[0].MID != 30 {
		t.Fatalf("search bot = %+v", found)
	}

	today := time.Now().Format("2006-01-02")
	if feed := runList("--from", today+" 10:00", "--to", today+" 10:03"); feed.Total != 9 {
		t.Fatalf("minute window = %+v", feed)
	}
	start := time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 10, 0, 30, 0, time.Local)
	if feed := runList("--from", start.Format(time.RFC3339), "--to", start.Add(2*time.Minute).Format(time.RFC3339)); feed.Total != 7 {
		t.Fatalf("rfc3339 window = %+v", feed)
	}
	if found := runSearch("消息", "--from", today+" 10:00", "--to", today+" 10:03"); found.Total != 3 {
		t.Fatalf("search minute window = %+v", found)
	}
	stdout, statusStderr, code := runCLI(t, home, "status", "--data", dataDir)
	if code != 0 {
		t.Fatalf("status exit=%d stderr=%s", code, statusStderr)
	}
	var snap struct {
		Snapshot string `json:"snapshot"`
	}
	if err := json.Unmarshal([]byte(stdout), &snap); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitex.Open(snap.Snapshot, "mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, m := range []struct {
		mid int64
		at  time.Time
	}{
		{50, now.Add(-45 * time.Minute)},
		{51, now.Add(-15 * time.Minute)},
	} {
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			m.mid, "rel-window", "77777777", m.at.UnixMilli(), `{"text":"相对窗口"}`)
	}
	execSQL(t, db, "PRAGMA wal_checkpoint(TRUNCATE)")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if feed := runList("rel-window", "--from", "-30m"); feed.Total != 1 || len(feed.Messages) != 1 || feed.Messages[0].MID != 51 {
		t.Fatalf("relative window = %+v", feed)
	}
	if feed := runList("rel-window", "--from", "-1h"); feed.Total != 2 {
		t.Fatalf("relative wider window = %+v", feed)
	}

	stdout, _, code = runCLI(t, home, "search", "请查看", "--data", dataDir, "--format", "text")
	if code != 0 || !strings.Contains(stdout, "[#13]") || !strings.Contains(stdout, "cid=g1") {
		t.Fatalf("search text mid exit=%d out=%s", code, stdout)
	}
	stdout, _, code = runCLI(t, home, "search", "消息", "--data", dataDir)
	if code != 0 {
		t.Fatalf("search json exit=%d", code)
	}
	if !strings.Contains(stdout, `"mid": 10`) {
		t.Fatalf("search json mid missing: %s", stdout)
	}
}

func TestCLIHelpAndValidation(t *testing.T) {
	home, dataDir := setupFeature(t)
	single := testUID + ":77777777"

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"--help"}, []string{"命令:", "contacts", "时间格式 T", "--format json|text"}},
		{[]string{"messages", "--help"}, []string{"--around", "--group-by-conv", "时间格式 T", "--context N"}},
		{[]string{"search", "--help"}, []string{"引号", "AND", "--sender", "--mentions-me"}},
		{[]string{"conversations", "--help"}, []string{"--awaiting-reply", "--include-archived", "--no-top"}},
		{[]string{"unread", "--help"}, []string{"--max-messages", "未读"}},
		{[]string{"contacts", "--help"}, []string{"QUERY", "共同群"}},
		{[]string{"members", "--help"}, []string{"群昵称", "发言次数"}},
		{[]string{"status", "--help"}, []string{"快照路径", "同步时间"}},
		{[]string{"version", "--help"}, []string{"用法:", "输出版本号"}},
		{[]string{"help", "version"}, []string{"用法:", "输出版本号"}},
		{[]string{"sync", "--help"}, []string{"--force", "指纹"}},
		{[]string{"help", "search"}, []string{"引号", "时间格式 T"}},
	} {
		stdout, stderr, code := runCLI(t, home, tc.args...)
		if code != 0 {
			t.Fatalf("%v exit=%d stderr=%s", tc.args, code, stderr)
		}
		for _, want := range tc.want {
			if !strings.Contains(stdout, want) {
				t.Fatalf("%v help missing %q: %s", tc.args, want, stdout)
			}
		}
	}

	bad := [][]string{
		{"messages", "--data", dataDir, "--around", "12"},
		{"messages", "--data", dataDir, "--around", "12", "--date", "today"},
		{"messages", "--data", dataDir, "--date", todayArg(), "--from", "today"},
		{"messages", "--data", dataDir, "--context", "-1", single},
		{"members", "--data", dataDir},
		{"contacts", "--data", dataDir, "a", "b"},
		{"unread", "--data", dataDir, "--max-messages", "-2"},
		{"search", "--data", dataDir, "--type", "all", "x"},
		{"search", "--data", dataDir, "--from", "nonsense", "x"},
		{"conversations", "--data", dataDir, "--type", "all"},
	}
	for _, args := range bad {
		_, stderr, code := runCLI(t, home, args...)
		if code != 2 {
			t.Fatalf("%v exit=%d stderr=%s", args, code, stderr)
		}
	}
	_, stderr, code := runCLI(t, home, "messages", "g1", "--data", dataDir, "--around", "999", "--context", "1")
	if code != 1 || !strings.Contains(stderr, "未找到") {
		t.Fatalf("missing mid exit=%d stderr=%s", code, stderr)
	}
	fresh := filepath.Join(t.TempDir(), "fresh")
	_, stderr, code = runCLI(t, home, "status", "--data", fresh)
	if code != 3 || !strings.Contains(stderr, "尚未同步") {
		t.Fatalf("status no snapshot exit=%d stderr=%s", code, stderr)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatalf("status created data dir: %v", err)
	}
}

func TestCLITextCardAndActionLinks(t *testing.T) {
	home := t.TempDir()
	createLinksV3(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")
	if _, stderr, code := runCLI(t, home, "sync", "--data", dataDir); code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}
	stdout, stderr, code := runCLI(t, home, "messages", "g1", "--data", dataDir, "--format", "text")
	if code != 0 {
		t.Fatalf("text messages exit=%d stderr=%s", code, stderr)
	}
	for _, want := range []string{
		"【互动卡片】投票卡片",
		"[链接: https://example.com/poll]",
		"【小程序卡片】周报卡片",
		"[链接: https://example.com/card]",
		"待办",
		"处理审批",
		"[链接: https://example.com/single]",
		"按钮操作",
		"[链接: https://example.com/button]",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("text messages missing %q: %s", want, stdout)
		}
	}
	stdout, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir)
	if code != 0 {
		t.Fatalf("json messages exit=%d stderr=%s", code, stderr)
	}
	var msgs struct {
		Messages []struct {
			Text string `json:"text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(stdout), &msgs); err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs.Messages {
		if strings.Contains(m.Text, "[链接:") || strings.Contains(m.Text, "https://example.com/") {
			t.Fatalf("json text unexpectedly contains link: %q", m.Text)
		}
	}
}

func todayArg() string {
	return time.Now().Format("2006-01-02")
}

func TestCLINewFlagsHelpAndValidation(t *testing.T) {
	home, dataDir := setupFeature(t)
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"messages", "--help"}, []string{"--include-recalled"}},
		{[]string{"search", "--help"}, []string{"--include-recalled"}},
		{[]string{"conversations", "--help"}, []string{"--awaiting-since"}},
	} {
		stdout, stderr, code := runCLI(t, home, tc.args...)
		if code != 0 {
			t.Fatalf("%v exit=%d stderr=%s", tc.args, code, stderr)
		}
		for _, want := range tc.want {
			if !strings.Contains(stdout, want) {
				t.Fatalf("%v help missing %q: %s", tc.args, want, stdout)
			}
		}
	}
	if _, stderr, code := runCLI(t, home, "conversations", "--data", dataDir, "--awaiting-reply", "--awaiting-since", "nonsense"); code != 2 {
		t.Fatalf("invalid awaiting-since exit=%d stderr=%s", code, stderr)
	}
}

func TestCLIAwaitingSinceValidationBeforeSnapshot(t *testing.T) {
	home := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")
	for _, args := range [][]string{
		{"conversations", "--data", dataDir, "--awaiting-since", "nonsense"},
		{"conversations", "--data", dataDir, "--awaiting-since", ""},
		{"conversations", "--data", dataDir, "--awaiting-since", "nonsense", "--sync"},
	} {
		_, stderr, code := runCLI(t, home, args...)
		if code != 2 {
			t.Fatalf("%v exit=%d stderr=%s", args, code, stderr)
		}
	}
	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatalf("validation created data dir: %v", err)
	}
}

func TestCLIRecalledFlag(t *testing.T) {
	home := t.TempDir()
	createV3(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")
	if _, stderr, code := runCLI(t, home, "sync", "--data", dataDir); code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}
	var msgs struct {
		Messages []struct {
			ID           int64  `json:"mid"`
			RecallStatus int    `json:"recall_status"`
			Text         string `json:"text"`
		} `json:"messages"`
	}
	stdout, stderr, code := runCLI(t, home, "messages", "g1", "--data", dataDir)
	if code != 0 {
		t.Fatalf("messages exit=%d stderr=%s", code, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &msgs); err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs.Messages {
		if m.ID == 4 || m.RecallStatus != 0 {
			t.Fatalf("default messages exposed recalled: %+v", msgs.Messages)
		}
	}
	stdout, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--include-recalled")
	if code != 0 {
		t.Fatalf("messages --include-recalled exit=%d stderr=%s", code, stderr)
	}
	msgs.Messages = nil
	if err := json.Unmarshal([]byte(stdout), &msgs); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range msgs.Messages {
		if m.ID == 4 && m.RecallStatus == 1 && m.Text == "这条已撤回" {
			found = true
		}
	}
	if !found {
		t.Fatalf("include-recalled messages missing recalled row: %+v", msgs.Messages)
	}
	stdout, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--include-recalled", "--format", "text")
	if code != 0 || !strings.Contains(stdout, "[已撤回]") || !strings.Contains(stdout, "这条已撤回") {
		t.Fatalf("text recalled message exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
	var search struct {
		Total int `json:"total"`
	}
	stdout, stderr, code = runCLI(t, home, "search", "这条已撤回", "--data", dataDir)
	if code != 0 || json.Unmarshal([]byte(stdout), &search) != nil || search.Total != 0 {
		t.Fatalf("default search exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
	stdout, stderr, code = runCLI(t, home, "search", "这条已撤回", "--data", dataDir, "--include-recalled")
	if code != 0 || json.Unmarshal([]byte(stdout), &search) != nil || search.Total != 1 {
		t.Fatalf("include-recalled search exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
	if _, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--around", "4", "--context", "1"); code != 1 || !strings.Contains(stderr, "未找到") {
		t.Fatalf("default around recalled exit=%d stderr=%s", code, stderr)
	}
	stdout, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir, "--around", "4", "--context", "1", "--include-recalled")
	if code != 0 || !strings.Contains(stdout, "这条已撤回") {
		t.Fatalf("include-recalled around exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
}

func TestCLIRichTextQuoteFullOriginal(t *testing.T) {
	home, dataDir := setupFeature(t)
	stdout, stderr, code := runCLI(t, home, "status", "--data", dataDir)
	if code != 0 {
		t.Fatalf("status exit=%d stderr=%s", code, stderr)
	}
	var snap struct {
		Snapshot string `json:"snapshot"`
	}
	if err := json.Unmarshal([]byte(stdout), &snap); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitex.Open(snap.Snapshot, "mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	orig := "要上线的数据集：\nVarisk：/mnt/genos100-new/integrated_expansion_20261109_v1/dataset.parquet"
	now := time.Now().UnixMilli()
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		40, "g1", "77777777", now, `{"text":`+strconv.Quote(orig)+`}`)
	md := "> ###### 张三\n> 要上线的数据集：\n> Varisk：...\n\n---------------\n#### 请核对列表"
	ext := `{"markdown":` + strconv.Quote(md) + `,"md_original_mid":"40","md_original_cid":"g1"}`
	execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
		41, "g1", "77777777", now+1000, `{"attachments":[{"type":1200,"extension":`+strconv.Quote(ext)+`}]}`)
	execSQL(t, db, "PRAGMA wal_checkpoint(TRUNCATE)")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = runCLI(t, home, "messages", "g1", "--data", dataDir)
	if code != 0 {
		t.Fatalf("messages exit=%d stderr=%s", code, stderr)
	}
	var msgs struct {
		Messages []struct {
			ID   int64  `json:"mid"`
			Text string `json:"text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(stdout), &msgs); err != nil {
		t.Fatal(err)
	}
	want := "> 要上线的数据集：\n> Varisk：/mnt/genos100-new/integrated_expansion_20261109_v1/dataset.parquet\n\n#### 请核对列表"
	found := false
	for _, m := range msgs.Messages {
		if m.ID == 41 {
			found = m.Text == want
		}
	}
	if !found {
		t.Fatalf("rich text quote full original missing: %+v", msgs.Messages)
	}
	var search struct {
		Total int `json:"total"`
	}
	stdout, stderr, code = runCLI(t, home, "search", "integrated_expansion_20261109_v1", "--data", dataDir)
	if code != 0 || json.Unmarshal([]byte(stdout), &search) != nil || search.Total != 2 {
		t.Fatalf("search full rich quote exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
}

func TestCLISnapshotStaleWarningWithDingTalkDir(t *testing.T) {
	home := t.TempDir()
	acct := filepath.Join(t.TempDir(), testUID+"_v2")
	plain := filepath.Join(t.TempDir(), "plain.db")
	rawDB, _, _ := buildPlain(t, plain, false, testUID)
	mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db"), encryptPages([]byte(testV2Key), rawDB))
	dataDir := filepath.Join(t.TempDir(), "data")
	stdout, stderr, code := runCLI(t, home, "sync", "--data", dataDir, "--dingtalk-dir", acct)
	if code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, stderr)
	}
	if strings.Contains(stdout, acct) || strings.Contains(stderr, acct) {
		t.Fatalf("sync leaked source path out=%s stderr=%s", stdout, stderr)
	}
	statePath := filepath.Join(dataDir, "sync_state.json")
	b, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]any
	if err := json.Unmarshal(b, &legacy); err != nil {
		t.Fatal(err)
	}
	for k, v := range legacy {
		if s, ok := v.(string); ok && filepath.Clean(s) == filepath.Clean(acct) {
			delete(legacy, k)
		}
	}
	if legacy["fingerprint"] == nil {
		t.Fatalf("legacy state lost fingerprint: %s", b)
	}
	b, err = json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = runCLI(t, home, "sync", "--data", dataDir, "--dingtalk-dir", acct)
	if code != 0 {
		t.Fatalf("second sync exit=%d stderr=%s", code, stderr)
	}
	var res struct {
		Skipped bool `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil || !res.Skipped {
		t.Fatalf("second sync not skipped: out=%s err=%v", stdout, err)
	}
	if strings.Contains(stdout, acct) || strings.Contains(stderr, acct) {
		t.Fatalf("skipped sync leaked source path out=%s stderr=%s", stdout, stderr)
	}
	if _, stderr, code = runCLI(t, home, "conversations", "--data", dataDir); code != 0 || strings.Contains(stderr, "提示") {
		t.Fatalf("fresh conversations exit=%d stderr=%s", code, stderr)
	}
	source := filepath.Join(acct, "DBFiles", "dingtalk.db")
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(source, future, future); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = runCLI(t, home, "conversations", "--data", dataDir)
	if code != 0 || !strings.Contains(stderr, "提示") {
		t.Fatalf("stale conversations exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
	if strings.Contains(stdout, acct) || strings.Contains(stderr, acct) {
		t.Fatalf("stale conversations leaked source path out=%s stderr=%s", stdout, stderr)
	}
	var tmp struct {
		Conversations []json.RawMessage `json:"conversations"`
	}
	if err := json.Unmarshal([]byte(stdout), &tmp); err != nil {
		t.Fatalf("stale stdout is not pure JSON: %v: %s", err, stdout)
	}
	stdout, stderr, code = runCLI(t, home, "status", "--data", dataDir)
	if code != 0 || strings.Contains(stderr, "提示") || strings.Contains(stdout, acct) || strings.Contains(stderr, acct) {
		t.Fatalf("status exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
	stdout, stderr, code = runCLI(t, home, "sync", "--data", dataDir, "--dingtalk-dir", acct)
	if code != 0 {
		t.Fatalf("refresh sync exit=%d stderr=%s", code, stderr)
	}
	if strings.Contains(stdout, acct) || strings.Contains(stderr, acct) {
		t.Fatalf("refresh sync leaked source path out=%s stderr=%s", stdout, stderr)
	}
	if _, stderr, code = runCLI(t, home, "conversations", "--data", dataDir); code != 0 || strings.Contains(stderr, "提示") {
		t.Fatalf("refreshed conversations exit=%d stderr=%s", code, stderr)
	}
}

func TestCLISnapshotStaleWarning(t *testing.T) {
	home, dataDir := setupFeature(t)
	if _, stderr, code := runCLI(t, home, "conversations", "--data", dataDir); code != 0 || strings.Contains(stderr, "提示") {
		t.Fatalf("fresh conversations exit=%d stderr=%s", code, stderr)
	}
	source := filepath.Join(home, ".config", "DingTalk", testUID+"_v2", "DBFiles", "dingtalk.db")
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(source, future, future); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runCLI(t, home, "conversations", "--data", dataDir)
	if code != 0 || !strings.Contains(stderr, "提示") {
		t.Fatalf("stale conversations exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
	var tmp struct {
		Conversations []json.RawMessage `json:"conversations"`
	}
	if err := json.Unmarshal([]byte(stdout), &tmp); err != nil {
		t.Fatalf("stale stdout is not pure JSON: %v: %s", err, stdout)
	}
	if _, stderr, code = runCLI(t, home, "status", "--data", dataDir); code != 0 || strings.Contains(stderr, "提示") {
		t.Fatalf("status warned exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code = runCLI(t, home, "conversations", "--data", dataDir, "--sync"); code != 0 || strings.Contains(stderr, "提示") {
		t.Fatalf("sync conversations exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code = runCLI(t, home, "conversations", "--data", dataDir); code != 0 || strings.Contains(stderr, "提示") {
		t.Fatalf("refreshed conversations exit=%d stderr=%s", code, stderr)
	}
}
