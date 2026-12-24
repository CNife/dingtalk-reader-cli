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
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
	"github.com/toon-format/toon-go"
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
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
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

func decodeTOON(t *testing.T, out string) map[string]any {
	t.Helper()
	v, err := toon.DecodeString(out)
	if err != nil {
		t.Fatalf("TOON 解析失败: %v\n%s", err, out)
	}
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("TOON 根节点不是对象: %T\n%s", v, out)
	}
	return m
}

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("期望对象，得到 %T (%v)", v, v)
	}
	return m
}

func asObjects(t *testing.T, v any) []map[string]any {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("期望数组，得到 %T (%v)", v, v)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("期望对象数组项，得到 %T", item)
		}
		out = append(out, m)
	}
	return out
}

func asStrings(t *testing.T, v any) []string {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("期望字符串数组，得到 %T (%v)", v, v)
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("期望字符串项，得到 %T", item)
		}
		out = append(out, s)
	}
	return out
}

func fieldOf(t *testing.T, m map[string]any, key string) any {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("缺少字段 %q: %v", key, m)
	}
	return v
}

func strField(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	v := fieldOf(t, m, key)
	s, ok := v.(string)
	if !ok {
		t.Fatalf("字段 %q 不是字符串: %T (%v)", key, v, v)
	}
	return s
}

func numField(t *testing.T, m map[string]any, key string) int64 {
	t.Helper()
	v := fieldOf(t, m, key)
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("字段 %q 不是数字: %T (%v)", key, v, v)
	}
	return int64(f)
}

func boolField(t *testing.T, m map[string]any, key string) bool {
	t.Helper()
	v := fieldOf(t, m, key)
	b, ok := v.(bool)
	if !ok {
		t.Fatalf("字段 %q 不是布尔: %T (%v)", key, v, v)
	}
	return b
}

func mapField(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	return asMap(t, fieldOf(t, m, key))
}

func listField(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	v := fieldOf(t, m, key)
	l, ok := v.([]any)
	if !ok {
		t.Fatalf("字段 %q 不是数组: %T (%v)", key, v, v)
	}
	return l
}

func hasKey(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

func runCLIObject(t *testing.T, home string, args ...string) map[string]any {
	t.Helper()
	out, stderr, code := runCLI(t, home, args...)
	if code != 0 {
		t.Fatalf("%v exit=%d stderr=%s out=%s", args, code, stderr, out)
	}
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("%v unexpected stderr: %s", args, stderr)
	}
	return decodeTOON(t, out)
}

func runCLIError(t *testing.T, home string, wantExit int, args ...string) (map[string]any, string) {
	t.Helper()
	out, stderr, code := runCLI(t, home, args...)
	if code != wantExit {
		t.Fatalf("%v exit=%d want=%d stderr=%s out=%s", args, code, wantExit, stderr, out)
	}
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("%v error went to stderr: %s", args, stderr)
	}
	m := decodeTOON(t, out)
	fieldOf(t, m, "error")
	fieldOf(t, m, "code")
	return m, out
}

func assertError(t *testing.T, m map[string]any, code string, substr string) {
	t.Helper()
	if got := strField(t, m, "code"); got != code {
		t.Fatalf("code=%q want=%q", got, code)
	}
	if sub := strField(t, m, "error"); !strings.Contains(sub, substr) {
		t.Fatalf("error=%q 缺少 %q", sub, substr)
	}
}

func helpList(t *testing.T, m map[string]any) []string {
	t.Helper()
	return asStrings(t, listField(t, m, "help"))
}

func assertHelpContains(t *testing.T, m map[string]any, substr string) {
	t.Helper()
	for _, h := range helpList(t, m) {
		if strings.Contains(h, substr) {
			return
		}
	}
	t.Fatalf("help 缺少 %q: %v", substr, helpList(t, m))
}

func keysOf(m map[string]any) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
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

func snapshotPath(t *testing.T, dataDir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dataDir, "decrypted", "current"))
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Snapshot string `json:"snapshot"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dataDir, "decrypted", p.Snapshot)
}

func mutateSource(t *testing.T, home, dataDir string, mutate func(db *sql.DB)) {
	t.Helper()
	source := filepath.Join(home, ".config", "DingTalk", testUID+"_v2", "DBFiles", "dingtalk.db")
	enc, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	plain := bytes.Clone(enc)
	block, err := aes.NewCipher([]byte(testV2Key))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+4096 <= len(plain); i += 4096 {
		for j := 0; j < 4096; j += 16 {
			block.Decrypt(plain[i+j:i+j+16], plain[i+j:i+j+16])
		}
	}
	plainPath := filepath.Join(t.TempDir(), "plain.db")
	if err := os.WriteFile(plainPath, plain, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitex.Open(plainPath, "mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	mutate(db)
	var mode string
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.QueryRow(`PRAGMA journal_mode=DELETE`).Scan(&mode); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(plainPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, encryptPages([]byte(testV2Key), raw), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		os.Remove(source + suffix)
	}
	runCLIObject(t, home, "sync", "--data", dataDir, "--force")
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

func fixtureMS(offsetMillis int64) int64 {
	return time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 10, 0, 0, 0, time.Local).UnixMilli() + offsetMillis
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
	ms := func(seconds int64) int64 { return fixtureMS(seconds * 1000) }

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
	m := runCLIObject(t, home, "sync", "--data", dataDir)
	if strField(t, m, "status") != "synced" || boolField(t, m, "skipped") {
		t.Fatalf("sync = %v", m)
	}
	return home, dataDir
}

func TestHome(t *testing.T) {
	home := t.TempDir()
	emptyData := filepath.Join(t.TempDir(), "empty")
	out, stderr, code := runCLI(t, home, "--data", emptyData)
	if code != 0 || stderr != "" {
		t.Fatalf("home no-snapshot exit=%d stderr=%s out=%s", code, stderr, out)
	}
	m := decodeTOON(t, out)
	if bin := strField(t, m, "bin"); !strings.Contains(bin, "dingtalk-reader") || !(strings.HasPrefix(bin, "/") || strings.HasPrefix(bin, "~")) {
		t.Fatalf("bin = %q", bin)
	}
	if strField(t, m, "description") == "" {
		t.Fatalf("description empty")
	}
	if v, ok := m["snapshot"].(string); !ok || v != "none" {
		t.Fatalf("snapshot = %#v, want none", m["snapshot"])
	}
	assertHelpContains(t, m, "dingtalk-reader sync")
	if _, err := os.Stat(emptyData); !os.IsNotExist(err) {
		t.Fatalf("home no-snapshot created data dir: %v", err)
	}

	home2, dataDir2 := setupFeature(t)
	m = runCLIObject(t, home2, "--data", dataDir2)
	snap := mapField(t, m, "snapshot")
	if strField(t, snap, "synced_at") == "" || strField(t, snap, "latest_message_at") == "" {
		t.Fatalf("snapshot times empty: %v", snap)
	}
	if hasKey(snap, "stale") {
		t.Fatalf("fresh snapshot has stale: %v", snap)
	}
	if numField(t, snap, "conversations") != 5 || numField(t, snap, "unread_conversations") != 4 || numField(t, snap, "unread_messages") != 7 {
		t.Fatalf("snapshot aggregates = %v", snap)
	}
	unread := asObjects(t, fieldOf(t, m, "unread"))
	if len(unread) != 4 {
		t.Fatalf("home unread len=%d", len(unread))
	}
	kinds := map[string]string{}
	for _, row := range unread {
		kinds[strField(t, row, "cid")] = strField(t, row, "kind")
		if !hasKey(row, "title") || !hasKey(row, "unread") || !hasKey(row, "last_at") {
			t.Fatalf("home unread row fields: %v", row)
		}
	}
	single := testUID + ":" + testPeer
	if kinds["g1"] != "project" || kinds[single] != "single" || kinds["g3"] != "group" || kinds[testUID+":88888888"] != "bot" {
		t.Fatalf("home kinds = %v", kinds)
	}
	h := helpList(t, m)
	if len(h) < 3 || len(h) > 4 {
		t.Fatalf("home help len=%d: %v", len(h), h)
	}
	assertHelpContains(t, m, "conversations --unread-only")
	assertHelpContains(t, m, `messages <cid> --limit 20`)
	assertHelpContains(t, m, `search "<关键词>"`)
	assertHelpContains(t, m, "sync")

	home3, dataDir3 := setupFeature(t)
	mutateSource(t, home3, dataDir3, func(db *sql.DB) {
		execSQL(t, db, `UPDATE tbconversation SET unreadCount = 0`)
	})
	m = runCLIObject(t, home3, "--data", dataDir3)
	snap = mapField(t, m, "snapshot")
	if numField(t, snap, "unread_conversations") != 0 || numField(t, snap, "unread_messages") != 0 {
		t.Fatalf("zero unread aggregates = %v", snap)
	}
	if v, ok := m["unread"].(string); !ok || v != "0 个未读会话" {
		t.Fatalf("zero unread field = %#v", m["unread"])
	}
	recent := asObjects(t, fieldOf(t, m, "recent"))
	if len(recent) != 5 {
		t.Fatalf("recent len=%d", len(recent))
	}
	for _, row := range recent {
		if !hasKey(row, "cid") || !hasKey(row, "kind") || !hasKey(row, "title") || !hasKey(row, "last_at") {
			t.Fatalf("recent row = %v", row)
		}
		if strField(t, row, "title") == "已归档" {
			t.Fatalf("recent includes archived: %v", recent)
		}
	}

	source := filepath.Join(home3, ".config", "DingTalk", testUID+"_v2", "DBFiles", "dingtalk.db")
	beforeSnap := snapshotPath(t, dataDir3)
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(source, future, future); err != nil {
		t.Fatal(err)
	}
	m = runCLIObject(t, home3, "--data", dataDir3)
	snap = mapField(t, m, "snapshot")
	if hasKey(snap, "stale") {
		t.Fatalf("home snapshot should not report stale: %v", snap)
	}
	if afterSnap := snapshotPath(t, dataDir3); afterSnap == beforeSnap {
		t.Fatalf("mtime change did not auto-sync snapshot: %s", afterSnap)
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
	m, _ := runCLIError(t, home, 1, "sync", "--data", aliasData)
	assertError(t, m, "RUNTIME_ERROR", "重叠")
	m, _ = runCLIError(t, home, 1, "sync", "--data", acct)
	assertError(t, m, "RUNTIME_ERROR", "重叠")

	m = runCLIObject(t, home, "sync", "--data", dataDir)
	if strField(t, m, "status") != "synced" || boolField(t, m, "skipped") {
		t.Fatalf("sync = %v", m)
	}
	if numField(t, m, "wal_frames") < 1 || numField(t, m, "conversations") != 2 || numField(t, m, "users") != 3 {
		t.Fatalf("sync stats = %v", m)
	}
	if strField(t, m, "latest_message_at") == "" || numField(t, m, "duration_ms") < 0 {
		t.Fatalf("sync detail = %v", m)
	}
	assertPrivateData(t, dataDir)

	m = runCLIObject(t, home, "sync", "--data", dataDir)
	if strField(t, m, "status") != "unchanged" || !boolField(t, m, "skipped") || numField(t, m, "wal_frames") != 0 || numField(t, m, "conversations") != 2 || numField(t, m, "users") != 3 {
		t.Fatalf("second sync = %v", m)
	}

	m = runCLIObject(t, home, "conversations", "--data", dataDir)
	if numField(t, m, "count") != 2 {
		t.Fatalf("conversations count = %v", m)
	}
	rows := asObjects(t, fieldOf(t, m, "conversations"))
	if len(rows) != 2 {
		t.Fatalf("conversations len = %d", len(rows))
	}
	if keys := keysOf(rows[0]); len(keys) != 5 || !keys["cid"] || !keys["kind"] || !keys["title"] || !keys["unread"] || !keys["last_at"] {
		t.Fatalf("conversation default keys = %v", keys)
	}
	if strField(t, rows[0], "cid") != "g1" || strField(t, rows[0], "kind") != "project" {
		t.Fatalf("first conversation = %v", rows[0])
	}
	if strField(t, rows[1], "cid") != cid || strField(t, rows[1], "kind") != "single" || strField(t, rows[1], "title") != "张三" || numField(t, rows[1], "unread") != 1 {
		t.Fatalf("second conversation = %v", rows[1])
	}

	m = runCLIObject(t, home, "conversations", "--data", dataDir, "--type", "group", "--keyword", "项目")
	if numField(t, m, "count") != 1 {
		t.Fatalf("filtered conversations = %v", m)
	}

	m = runCLIObject(t, home, "messages", cid, "--data", dataDir)
	if numField(t, m, "count") != 2 {
		t.Fatalf("messages count = %v", m)
	}
	msgs := asObjects(t, fieldOf(t, m, "messages"))
	if len(msgs) != 2 {
		t.Fatalf("messages len = %d", len(msgs))
	}
	if keys := keysOf(msgs[0]); len(keys) != 4 || !keys["mid"] || !keys["at"] || !keys["sender"] || !keys["text"] {
		t.Fatalf("single message default keys = %v", keys)
	}
	if strField(t, msgs[0], "text") != "你好，这是第一条消息" || strField(t, msgs[0], "sender") != "张三" {
		t.Fatalf("first message = %v", msgs[0])
	}
	if strField(t, msgs[1], "sender") != "我" || strField(t, msgs[1], "text") != "收到" || strField(t, msgs[1], "at") == "" {
		t.Fatalf("second message = %v", msgs[1])
	}

	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir)
	if numField(t, m, "count") != 13 {
		t.Fatalf("group messages = %v", m)
	}
	msgs = asObjects(t, fieldOf(t, m, "messages"))
	if strField(t, msgs[len(msgs)-1], "text") != "WAL 中的新消息" {
		t.Fatalf("WAL message missing: %v", msgs[len(msgs)-1])
	}
	var allText strings.Builder
	for _, row := range msgs {
		allText.WriteString(strField(t, row, "text"))
		allText.WriteString("\n")
	}
	for _, want := range []string{"[图片(原图): ", "original.png]", "[图片(缩略图): ", "thumb.png]", "[图片(未缓存)]", "[文件: 报告.pdf (4KB) ", "/报告.pdf]", "[引用 张三: 群消息正文]", "【小程序卡片】周报卡片", "[回应: OK×1]", "图集 [图片(原图): ", "[引用 张三: [图片]]", "还有 [图片(原图): ", "前后 [图片(原图): ", "original.png] 中间 [图片(原图): ", "second.png]", "[回应: 赞×1] [文件: 附件.txt (2KB) "} {
		if !strings.Contains(allText.String(), want) {
			t.Fatalf("messages rendering missing %q: %s", want, allText.String())
		}
	}

	m = runCLIObject(t, home, "search", "第一条", "--data", dataDir)
	if numField(t, m, "count") != 1 {
		t.Fatalf("search = %v", m)
	}
	found := asObjects(t, fieldOf(t, m, "messages"))
	if len(found) != 1 || strField(t, found[0], "conv") != "张三" || strField(t, found[0], "cid") != cid {
		t.Fatalf("search result = %v", found)
	}
	if keys := keysOf(found[0]); !keys["mid"] || !keys["cid"] || !keys["conv"] || !keys["at"] || !keys["sender"] || !keys["text"] {
		t.Fatalf("search columns = %v", keys)
	}

	m = runCLIObject(t, home, "search", "WAL", "--data", dataDir, "--from", "today", "--to", "today")
	if numField(t, m, "count") != 1 {
		t.Fatalf("date search = %v", m)
	}
	m = runCLIObject(t, home, "search", "text", "--data", dataDir)
	if numField(t, m, "count") != 0 {
		t.Fatalf("empty search = %v", m)
	}
	if empty := strField(t, m, "messages"); !strings.Contains(empty, "0 条匹配消息") || !strings.Contains(empty, "q=text") {
		t.Fatalf("empty search message = %q", empty)
	}
	assertHelpContains(t, m, `search "<关键词>" --any`)

	m = runCLIObject(t, home, "search", "第一条", "--data", dataDir, "--to", "yesterday")
	if numField(t, m, "count") != 0 {
		t.Fatalf("upper bound search = %v", m)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--to", "yesterday")
	if numField(t, m, "count") != 0 {
		t.Fatalf("upper bound messages = %v", m)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--limit", "0", "--offset", "1")
	if count := strField(t, m, "count"); count != "12 of 13 total" {
		t.Fatalf("unlimited offset count = %q", count)
	}
	if len(asObjects(t, fieldOf(t, m, "messages"))) != 12 {
		t.Fatalf("unlimited offset len = %v", m)
	}

	m, _ = runCLIError(t, home, 2, "messages", "g1", "--data", dataDir, "--date", "nonsense")
	assertError(t, m, "VALIDATION_ERROR", "时间")
	m, _ = runCLIError(t, home, 2, "search", "WAL", "--data", dataDir, "--from", "开")
	assertError(t, m, "VALIDATION_ERROR", "时间")

	fresh := filepath.Join(t.TempDir(), "fresh")
	m = runCLIObject(t, home, "conversations", "--data", fresh)
	if numField(t, m, "count") != 2 {
		t.Fatalf("read with auto-sync = %v", m)
	}
	if _, err := os.Stat(filepath.Join(fresh, "decrypted", "current")); err != nil {
		t.Fatalf("auto-sync snapshot pointer missing: %v", err)
	}

	badUIDData := filepath.Join(t.TempDir(), "bad-uid")
	out, stderr, code := runCLI(t, home, "sync", "--data", badUIDData, "--uid", "11111111")
	if code != 1 || stderr != "" {
		t.Fatalf("v3 bad uid exit=%d stderr=%s out=%s", code, stderr, out)
	}
	bad := decodeTOON(t, out)
	assertError(t, bad, "RUNTIME_ERROR", "UID")
	for _, secret := range []string{uid, salt, "张三", "项目群", "第一条消息", "群消息正文"} {
		if strings.Contains(out, secret) || strings.Contains(stderr, secret) {
			t.Fatalf("bad uid error leaks %q: out=%s stderr=%s", secret, out, stderr)
		}
	}

	verboseData := filepath.Join(t.TempDir(), "verbose")
	vout, vstderr, vcode := runCLI(t, home, "sync", "--data", verboseData, "--force", "--verbose")
	if vcode != 0 {
		t.Fatalf("verbose sync exit=%d stderr=%s out=%s", vcode, vstderr, vout)
	}
	if vstderr == "" {
		t.Fatalf("verbose sync produced no debug logs")
	}
	for _, secret := range []string{uid, salt, "张三", "项目群", "第一条消息", "群消息正文"} {
		if strings.Contains(vstderr, secret) {
			t.Fatalf("stderr leaks %q: %s", secret, vstderr)
		}
		if strings.Contains(vout, secret) {
			t.Fatalf("sync stdout leaks %q: %s", secret, vout)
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

	m := runCLIObject(t, home, "sync", "--data", dataDir)
	if boolField(t, m, "skipped") || numField(t, m, "conversations") != 2 || numField(t, m, "users") != 3 {
		t.Fatalf("sync = %v", m)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir)
	if numField(t, m, "count") != 12 {
		t.Fatalf("messages = %v", m)
	}
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		text := strField(t, row, "text")
		if text == "这条已撤回" {
			t.Fatalf("recalled message shown: %v", row)
		}
	}
	foundGroup := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if strings.Contains(strField(t, row, "text"), "群消息正文") {
			foundGroup = true
		}
	}
	if !foundGroup {
		t.Fatalf("group message missing: %v", m)
	}
	m = runCLIObject(t, home, "search", "第一条", "--data", dataDir)
	if numField(t, m, "count") != 1 {
		t.Fatalf("search = %v", m)
	}
	m, out := runCLIError(t, home, 1, "sync", "--data", dataDir, "--uid", "11111111")
	assertError(t, m, "RUNTIME_ERROR", "UID")
	if strings.Contains(out, uid) {
		t.Fatalf("bad uid error leaks uid: %s", out)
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
	runCLIObject(t, home, "sync", "--data", dataDir)
	m := runCLIObject(t, home, "messages", "g1", "--data", dataDir)
	if numField(t, m, "count") != 12 {
		t.Fatalf("messages = %v", m)
	}
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if strings.Contains(strField(t, row, "text"), "WAL 中的新消息") {
			t.Fatalf("corrupt WAL frame accepted: %v", row)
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
	out, errOut, code := runCLI(t, home, "sync", "--data", dataDir)
	if code != 1 || errOut != "" {
		t.Fatalf("truncated WAL header exit=%d stderr=%s out=%s", code, errOut, out)
	}
	decodeTOON(t, out)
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
	runCLIObject(t, home, "sync", "--data", dataDir)
	assertPrivateData(t, dataDir)
}

func TestCLIKnownVector(t *testing.T) {
	home := t.TempDir()
	_, walPath := createKnownVector(t, home)
	cid := testUID + ":" + testPeer
	dataDir := filepath.Join(t.TempDir(), "data")
	runCLIObject(t, home, "sync", "--data", dataDir)
	m := runCLIObject(t, home, "messages", cid, "--data", dataDir)
	var joined strings.Builder
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		joined.WriteString(strField(t, row, "text"))
	}
	if !strings.Contains(joined.String(), "向量基准消息") || !strings.Contains(joined.String(), "WAL 向量消息") {
		t.Fatalf("known vector messages = %s", joined.String())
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
	runCLIObject(t, home, "sync", "--data", tamperedDir)
	m = runCLIObject(t, home, "messages", cid, "--data", tamperedDir)
	joined.Reset()
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		joined.WriteString(strField(t, row, "text"))
	}
	if !strings.Contains(joined.String(), "向量基准消息") || strings.Contains(joined.String(), "WAL 向量消息") {
		t.Fatalf("tampered vector messages = %s", joined.String())
	}
}

func TestCLIQueryOverview(t *testing.T) {
	home, dataDir := setupFeature(t)
	single := testUID + ":77777777"

	m := runCLIObject(t, home, "status", "--data", dataDir)
	if strField(t, m, "snapshot") == "" || strField(t, m, "uid") != testUID || strField(t, m, "synced_at") == "" {
		t.Fatalf("status = %v", m)
	}
	if _, err := os.Stat(strField(t, m, "snapshot")); err != nil {
		t.Fatalf("snapshot path: %v", err)
	}
	if numField(t, m, "conversations") != 5 || numField(t, m, "unread_conversations") != 4 || numField(t, m, "unread_messages") != 7 || numField(t, m, "users") != 4 || numField(t, m, "messages") != 10 || strField(t, m, "latest_message_at") == "" {
		t.Fatalf("status stats = %v", m)
	}
	if hasKey(m, "synced_at_ms") || hasKey(m, "latest_message_time") {
		t.Fatalf("status default optional fields present: %v", m)
	}
	if hasKey(m, "stale") || hasKey(m, "help") {
		t.Fatalf("fresh status should be self-contained: %v", m)
	}
	m = runCLIObject(t, home, "status", "--data", dataDir, "--fields", "synced_at_ms,latest_message_time")
	if numField(t, m, "synced_at_ms") == 0 || numField(t, m, "latest_message_time") == 0 {
		t.Fatalf("status raw fields = %v", m)
	}
	m, _ = runCLIError(t, home, 2, "status", "--data", dataDir, "--fields", "bogus")
	assertError(t, m, "VALIDATION_ERROR", "合法字段")
	for _, legal := range []string{"synced_at_ms", "latest_message_time", "conversations", "unread_messages"} {
		if !strings.Contains(strField(t, m, "error"), legal) {
			t.Fatalf("invalid fields error missing %s: %v", legal, m)
		}
	}
	assertHelpContains(t, m, "合法参数")

	before, beforeNames := snapshotDir(t, dataDir)
	for _, dir := range []string{dataDir, filepath.Join(dataDir, "decrypted")} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	runCLIObject(t, home, "status", "--data", dataDir)
	for _, dir := range []string{dataDir, filepath.Join(dataDir, "decrypted")} {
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

	convList := func(args ...string) (map[string]any, []map[string]any) {
		t.Helper()
		m := runCLIObject(t, home, append([]string{"conversations", "--data", dataDir}, args...)...)
		return m, asObjects(t, fieldOf(t, m, "conversations"))
	}
	m, rows := convList()
	if numField(t, m, "count") != 5 || len(rows) != 5 || strField(t, rows[0], "cid") != "g1" {
		t.Fatalf("conversations = %v", m)
	}
	if keys := keysOf(rows[0]); len(keys) != 5 {
		t.Fatalf("conversation default keys = %v", keys)
	}
	m, _ = convList("--no-bots")
	if numField(t, m, "count") != 4 {
		t.Fatalf("no-bots conversations = %v", m)
	}
	m, _ = convList("--project-only")
	if numField(t, m, "count") != 2 {
		t.Fatalf("project-only conversations = %v", m)
	}
	m, rows = convList("--include-archived")
	if numField(t, m, "count") != 6 || strField(t, rows[5], "title") != "已归档" {
		t.Fatalf("include-archived conversations = %v", m)
	}
	m, rows = convList("--keyword", "老张")
	if numField(t, m, "count") != 1 || strField(t, rows[0], "cid") != single {
		t.Fatalf("alias keyword conversations = %v", m)
	}
	m, rows = convList("--keyword", "zhang")
	if numField(t, m, "count") != 1 || strField(t, rows[0], "cid") != single {
		t.Fatalf("pinyin keyword conversations = %v", m)
	}
	m, rows = convList("--no-top")
	if numField(t, m, "count") != 5 || strField(t, rows[0], "cid") != single {
		t.Fatalf("no-top conversations = %v", m)
	}
	m, _ = convList("--active-since", "today")
	if numField(t, m, "count") != 5 {
		t.Fatalf("active-since conversations = %v", m)
	}
	m, rows = convList("--awaiting-reply")
	if numField(t, m, "count") != 2 {
		t.Fatalf("awaiting conversations = %v", m)
	}
	awaitingByCID := map[string]map[string]any{}
	for _, row := range rows {
		for _, f := range []string{"awaiting_sender", "awaiting_at", "awaiting_text"} {
			if !hasKey(row, f) {
				t.Fatalf("awaiting row missing %s: %v", f, row)
			}
		}
		awaitingByCID[strField(t, row, "cid")] = row
	}
	if strField(t, awaitingByCID["g1"], "awaiting_text") == "" || !strings.Contains(strField(t, awaitingByCID[single], "awaiting_text"), "单聊追问") || strField(t, awaitingByCID[single], "awaiting_sender") != "张三" {
		t.Fatalf("awaiting details = %v", awaitingByCID)
	}
	m, rows = convList("--awaiting-reply", "--fields", "member_count,is_top")
	if !hasKey(rows[0], "member_count") || !hasKey(rows[0], "is_top") || !hasKey(rows[0], "awaiting_text") {
		t.Fatalf("awaiting fields row = %v", rows[0])
	}
	m, rows = convList("--fields", "member_count,is_top,is_archived,owner_id,other_uid,create_at,last_modify")
	ownerRow := map[string]map[string]any{}
	for _, row := range rows {
		ownerRow[strField(t, row, "cid")] = row
	}
	if strField(t, ownerRow[single], "other_uid") != testPeer || numField(t, ownerRow["g1"], "member_count") != 4 || !boolField(t, ownerRow["g1"], "is_top") || numField(t, ownerRow["g1"], "owner_id") != 77777777 {
		t.Fatalf("fields conversations = %v", ownerRow)
	}
	if strField(t, ownerRow[single], "create_at") == "" || strField(t, ownerRow[single], "last_modify") == "" || !hasKey(ownerRow[single], "is_archived") {
		t.Fatalf("conversation time fields = %v", ownerRow[single])
	}
	m, _ = convList("--unread-only")
	if numField(t, m, "count") != 4 {
		t.Fatalf("unread-only conversations = %v", m)
	}
	m, _ = convList("--unread-only", "--no-bots")
	if numField(t, m, "count") != 3 {
		t.Fatalf("unread-only no-bots conversations = %v", m)
	}
	m, _ = convList("--limit", "2")
	if strField(t, m, "count") != "2 of 5 total" || len(asObjects(t, fieldOf(t, m, "conversations"))) != 2 {
		t.Fatalf("conversations limit = %v", m)
	}
	assertHelpContains(t, m, "--offset 2")
	m, rows = convList("--limit", "2", "--offset", "2")
	if strField(t, m, "count") != "2 of 5 total" || len(rows) != 2 {
		t.Fatalf("conversations offset = %v", m)
	}
	m, _ = runCLIError(t, home, 2, "conversations", "--data", dataDir, "--fields", "bogus")
	assertError(t, m, "VALIDATION_ERROR", "合法字段")
	for _, legal := range []string{"member_count", "is_top", "is_archived", "owner_id", "other_uid", "create_at", "last_modify"} {
		if !strings.Contains(strField(t, m, "error"), legal) {
			t.Fatalf("conversations invalid fields missing %s: %v", legal, m)
		}
	}
	m, _ = runCLIError(t, home, 2, "conversations", "--data", dataDir, "--active-since", "nonsense")
	assertError(t, m, "VALIDATION_ERROR", "时间")

	m = runCLIObject(t, home, "unread", "--data", dataDir)
	if numField(t, m, "count") != 4 {
		t.Fatalf("unread = %v", m)
	}
	unread := asObjects(t, fieldOf(t, m, "conversations"))
	if strField(t, unread[0], "cid") != "g1" || !strings.Contains(strField(t, unread[0], "flags"), "@我") || strField(t, unread[0], "kind") != "project" {
		t.Fatalf("unread first = %v", unread[0])
	}
	for _, row := range unread {
		if keys := keysOf(row); !keys["cid"] || !keys["kind"] || !keys["title"] || !keys["unread"] || !keys["flags"] || !keys["last_at"] || !keys["messages"] {
			t.Fatalf("unread row keys = %v", keys)
		}
		msgs := asObjects(t, fieldOf(t, row, "messages"))
		if len(msgs) == 0 {
			t.Fatalf("unread %s has no messages", strField(t, row, "cid"))
		}
		for _, mm := range msgs {
			if keys := keysOf(mm); len(keys) != 4 || strField(t, mm, "sender") == "我" || numField(t, mm, "mid") == 0 || strField(t, mm, "at") == "" {
				t.Fatalf("unread message = %v", mm)
			}
		}
	}
	m = runCLIObject(t, home, "unread", "--data", dataDir, "--max-messages", "1", "--no-bots")
	if numField(t, m, "count") != 3 {
		t.Fatalf("unread filtered = %v", m)
	}
	for _, row := range asObjects(t, fieldOf(t, m, "conversations")) {
		if strField(t, row, "cid") == testUID+":88888888" || len(asObjects(t, fieldOf(t, row, "messages"))) != 1 {
			t.Fatalf("unread max=1 = %v", row)
		}
	}

	m = runCLIObject(t, home, "contacts", "--data", dataDir)
	if numField(t, m, "count") != 3 {
		t.Fatalf("contacts = %v", m)
	}
	contacts := asObjects(t, fieldOf(t, m, "contacts"))
	if keys := keysOf(contacts[0]); len(keys) != 4 || !keys["uid"] || !keys["name"] || !keys["single_cid"] || !keys["groups_count"] {
		t.Fatalf("contact default keys = %v", keys)
	}
	m = runCLIObject(t, home, "contacts", "老张", "--data", dataDir)
	if numField(t, m, "count") != 1 {
		t.Fatalf("contacts query = %v", m)
	}
	peer := asObjects(t, fieldOf(t, m, "contacts"))[0]
	if numField(t, peer, "uid") != 77777777 || strField(t, peer, "name") != "张三" || strField(t, peer, "single_cid") != single || numField(t, peer, "groups_count") != 1 {
		t.Fatalf("peer contact = %v", peer)
	}
	if hasKey(peer, "alias") || hasKey(peer, "groups") {
		t.Fatalf("contacts default leaked optional fields: %v", peer)
	}
	m = runCLIObject(t, home, "contacts", "老张", "--data", dataDir, "--fields", "alias,aliases,groups")
	peer = asObjects(t, fieldOf(t, m, "contacts"))[0]
	if strField(t, peer, "alias") != "阿三" || strField(t, peer, "aliases") != "老张" || !strings.Contains(strField(t, peer, "groups"), "项目群(g1)") {
		t.Fatalf("contact optional fields = %v", peer)
	}
	m = runCLIObject(t, home, "contacts", "--data", dataDir, "--no-bots")
	if numField(t, m, "count") != 2 {
		t.Fatalf("contacts no-bots = %v", m)
	}
	m = runCLIObject(t, home, "contacts", "--data", dataDir, "--limit", "1")
	if strField(t, m, "count") != "1 of 3 total" || len(asObjects(t, fieldOf(t, m, "contacts"))) != 1 {
		t.Fatalf("contacts limit = %v", m)
	}
	assertHelpContains(t, m, "contacts --limit 1 --offset 1")
	if strings.Contains(strings.Join(helpList(t, m), " "), "<关键词>") {
		t.Fatalf("contacts pagination help invented keyword: %v", helpList(t, m))
	}
	m = runCLIObject(t, home, "contacts", "--data", dataDir, "--limit", "1", "--offset", "1")
	if strField(t, m, "count") != "1 of 3 total" || len(asObjects(t, fieldOf(t, m, "contacts"))) != 1 {
		t.Fatalf("contacts offset = %v", m)
	}
	assertHelpContains(t, m, "contacts --limit 1 --offset 2")
	m = runCLIObject(t, home, "contacts", "--data", dataDir, "--limit", "1", "--offset", "9")
	if strField(t, m, "count") != "0 of 3 total" {
		t.Fatalf("contacts empty page count = %v", m)
	}
	if arr, ok := m["contacts"].([]any); !ok || len(arr) != 0 {
		t.Fatalf("contacts empty page should be empty array: %v", m)
	}
	m, _ = runCLIError(t, home, 2, "contacts", "--data", dataDir, "--offset", "-1")
	assertError(t, m, "VALIDATION_ERROR", "--offset")
	m = runCLIObject(t, home, "contacts", "不存在的人", "--data", dataDir)
	if numField(t, m, "count") != 0 {
		t.Fatalf("contacts empty count = %v", m)
	}
	if empty := strField(t, m, "contacts"); !strings.Contains(empty, "0 个匹配联系人") || !strings.Contains(empty, "query=不存在的人") {
		t.Fatalf("contacts empty = %q", empty)
	}
	assertHelpContains(t, m, "contacts --limit 200")
	m, _ = runCLIError(t, home, 2, "contacts", "--data", dataDir, "--fields", "bogus")
	assertError(t, m, "VALIDATION_ERROR", "合法字段")
	for _, legal := range []string{"groups", "alias", "aliases"} {
		if !strings.Contains(strField(t, m, "error"), legal) {
			t.Fatalf("contacts invalid fields missing %s: %v", legal, m)
		}
	}

	m = runCLIObject(t, home, "members", "g1", "--data", dataDir)
	if numField(t, m, "count") != 3 || strField(t, m, "cid") != "g1" || strField(t, m, "title") != "项目群" {
		t.Fatalf("members = %v", m)
	}
	members := asObjects(t, fieldOf(t, m, "members"))
	if keys := keysOf(members[0]); len(keys) != 4 || !keys["uid"] || !keys["name"] || !keys["role"] || !keys["messages"] {
		t.Fatalf("member default keys = %v", keys)
	}
	owner := members[0]
	if numField(t, owner, "uid") != 77777777 || numField(t, owner, "messages") != 2 || strField(t, owner, "role") != "负责人" || strField(t, owner, "name") != "张三" {
		t.Fatalf("owner member = %v", owner)
	}
	m = runCLIObject(t, home, "members", "g1", "--data", dataDir, "--fields", "group_nick,is_owner,is_bot")
	members = asObjects(t, fieldOf(t, m, "members"))
	if strField(t, members[0], "group_nick") != "张三（项目）" || !boolField(t, members[0], "is_owner") || boolField(t, members[0], "is_bot") {
		t.Fatalf("member optional = %v", members)
	}
	m = runCLIObject(t, home, "members", "g1", "--data", dataDir, "--keyword", "老王")
	if numField(t, m, "count") != 1 || strField(t, asObjects(t, fieldOf(t, m, "members"))[0], "name") != "王五" {
		t.Fatalf("members keyword = %v", m)
	}
	m = runCLIObject(t, home, "members", "g1", "--data", dataDir, "--limit", "1")
	if strField(t, m, "count") != "1 of 3 total" || len(asObjects(t, fieldOf(t, m, "members"))) != 1 {
		t.Fatalf("members limit = %v", m)
	}
	assertHelpContains(t, m, "members g1 --limit 1 --offset 1")
	m = runCLIObject(t, home, "members", "g1", "--data", dataDir, "--limit", "1", "--offset", "1")
	if strField(t, m, "count") != "1 of 3 total" || len(asObjects(t, fieldOf(t, m, "members"))) != 1 {
		t.Fatalf("members offset = %v", m)
	}
	assertHelpContains(t, m, "members g1 --limit 1 --offset 2")
	m = runCLIObject(t, home, "members", "g1", "--data", dataDir, "--limit", "1", "--offset", "9")
	if strField(t, m, "count") != "0 of 3 total" {
		t.Fatalf("members empty page count = %v", m)
	}
	if arr, ok := m["members"].([]any); !ok || len(arr) != 0 {
		t.Fatalf("members empty page should be empty array: %v", m)
	}
	m, _ = runCLIError(t, home, 2, "members", "g1", "--data", dataDir, "--offset", "-1")
	assertError(t, m, "VALIDATION_ERROR", "--offset")
	m, _ = runCLIError(t, home, 2, "members", single, "--data", dataDir)
	assertError(t, m, "VALIDATION_ERROR", "群聊")
	m = runCLIObject(t, home, "members", "missing", "--data", dataDir)
	if numField(t, m, "count") != 0 {
		t.Fatalf("members missing = %v", m)
	}
	if empty := strField(t, m, "members"); !strings.Contains(empty, "0 个匹配成员") {
		t.Fatalf("members empty = %q", empty)
	}
	m, _ = runCLIError(t, home, 2, "members", "g1", "--data", dataDir, "--fields", "bogus")
	assertError(t, m, "VALIDATION_ERROR", "合法字段")
	for _, legal := range []string{"group_nick", "alias", "aliases", "is_owner", "is_bot"} {
		if !strings.Contains(strField(t, m, "error"), legal) {
			t.Fatalf("members invalid fields missing %s: %v", legal, m)
		}
	}
}

func TestCLIMessageFlow(t *testing.T) {
	home, dataDir := setupFeature(t)
	single := testUID + ":77777777"

	feed := func(args ...string) (map[string]any, []map[string]any) {
		t.Helper()
		m := runCLIObject(t, home, append([]string{"messages", "--data", dataDir}, args...)...)
		rows := []map[string]any{}
		if v, ok := m["messages"].([]any); ok {
			rows = asObjects(t, v)
		}
		return m, rows
	}
	m, rows := feed()
	if numField(t, m, "count") != 10 || len(rows) != 10 || numField(t, rows[0], "mid") != 13 {
		t.Fatalf("cross feed = %v", m)
	}
	if numField(t, rows[1], "mid") != 3 || numField(t, rows[2], "mid") != 20 {
		t.Fatalf("cross feed order = %v", rows)
	}
	if keys := keysOf(rows[0]); len(keys) != 6 || !keys["cid"] || !keys["conv"] {
		t.Fatalf("cross feed columns = %v", keys)
	}
	m, rows = feed("--mentions-me")
	if numField(t, m, "count") != 1 || numField(t, rows[0], "mid") != 13 || strField(t, rows[0], "text") != "@我 请查看" {
		t.Fatalf("mentions-me = %v", m)
	}
	m, rows = feed("--mentions-all")
	if numField(t, m, "count") != 1 || numField(t, rows[0], "mid") != 12 {
		t.Fatalf("mentions-all = %v", m)
	}
	m, rows = feed("--sender", "王五", "--fields", "sender_id")
	if numField(t, m, "count") != 3 {
		t.Fatalf("sender = %v", m)
	}
	for _, row := range rows {
		if numField(t, row, "sender_id") != 66666666 {
			t.Fatalf("sender leaked %v", row)
		}
	}
	m, _ = feed("--no-bots")
	if numField(t, m, "count") != 9 {
		t.Fatalf("no-bots feed = %v", m)
	}
	m, rows = feed("--limit", "2", "--offset", "1")
	if strField(t, m, "count") != "2 of 10 total" || numField(t, rows[0], "mid") != 3 || numField(t, rows[1], "mid") != 20 {
		t.Fatalf("feed paging = %v", m)
	}
	assertHelpContains(t, m, "--offset 3")
	m, _ = feed("--from", "today")
	if numField(t, m, "count") != 10 {
		t.Fatalf("feed today = %v", m)
	}
	m, _ = feed("--date", "yesterday")
	if numField(t, m, "count") != 0 {
		t.Fatalf("feed yesterday = %v", m)
	}
	if empty := strField(t, m, "messages"); !strings.Contains(empty, "0 条匹配消息") || !strings.Contains(empty, "date=yesterday") {
		t.Fatalf("feed empty = %q", empty)
	}
	assertHelpContains(t, m, "messages --from today")
	m, rows = feed(single, "--limit", "1")
	if strField(t, m, "count") != "1 of 3 total" || len(rows) != 1 || numField(t, rows[0], "mid") != 3 {
		t.Fatalf("single paging = %v", m)
	}

	m = runCLIObject(t, home, "messages", "--data", dataDir, "--group-by-conv")
	if numField(t, m, "count") != 10 {
		t.Fatalf("grouped = %v", m)
	}
	groups := asObjects(t, fieldOf(t, m, "groups"))
	if len(groups) != 5 {
		t.Fatalf("grouped len=%d: %v", len(groups), groups)
	}
	order := []string{single, testUID + ":88888888", "g1", "g2", "g3"}
	for i, cid := range order {
		if strField(t, groups[i], "cid") != cid {
			t.Fatalf("group order[%d] = %s want %s", i, strField(t, groups[i], "cid"), cid)
		}
	}
	if strField(t, groups[2], "title") != "项目群" || numField(t, groups[2], "count") != 4 || len(asObjects(t, fieldOf(t, groups[2], "messages"))) != 4 {
		t.Fatalf("g1 group = %v", groups[2])
	}
	m = runCLIObject(t, home, "messages", "--data", dataDir, "--group-by-conv", "--no-bots")
	groups = asObjects(t, fieldOf(t, m, "groups"))
	if len(groups) != 4 {
		t.Fatalf("grouped no-bots = %v", m)
	}
	for _, grp := range groups {
		if strField(t, grp, "kind") == "bot" {
			t.Fatalf("grouped no-bots leaked bot: %v", grp)
		}
	}

	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--around", "12", "--context", "1")
	if numField(t, m, "count") != 3 || numField(t, m, "around") != 12 {
		t.Fatalf("around = %v", m)
	}
	aroundRows := asObjects(t, fieldOf(t, m, "messages"))
	if numField(t, aroundRows[0], "mid") != 11 || numField(t, aroundRows[1], "mid") != 12 || numField(t, aroundRows[2], "mid") != 13 {
		t.Fatalf("around rows = %v", aroundRows)
	}
	m, _ = feed(testUID+":88888888", "--around", "30", "--no-bots")
	if numField(t, m, "count") != 1 || numField(t, asObjects(t, fieldOf(t, m, "messages"))[0], "mid") != 30 {
		t.Fatalf("around bot anchor with --no-bots = %v", m)
	}

	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--fields", "sender_id,content_type,created_at,flags")
	rows = asObjects(t, fieldOf(t, m, "messages"))
	var mentionRow map[string]any
	for _, row := range rows {
		if numField(t, row, "mid") == 13 {
			mentionRow = row
		}
	}
	if mentionRow == nil || numField(t, mentionRow, "sender_id") != 66666666 || numField(t, mentionRow, "content_type") != 1 || numField(t, mentionRow, "created_at") == 0 || !strings.Contains(strField(t, mentionRow, "flags"), "@我") {
		t.Fatalf("message optional fields = %v", mentionRow)
	}
	m, _ = runCLIError(t, home, 2, "messages", "g1", "--data", dataDir, "--fields", "bogus")
	assertError(t, m, "VALIDATION_ERROR", "合法字段")
	for _, legal := range []string{"sender_id", "content_type", "created_at", "quote", "card", "attachments", "images", "reactions", "at_ids", "flags"} {
		if !strings.Contains(strField(t, m, "error"), legal) {
			t.Fatalf("messages invalid fields missing %s: %v", legal, m)
		}
	}

	searchList := func(args ...string) map[string]any {
		t.Helper()
		return runCLIObject(t, home, append([]string{"search", "--data", dataDir}, args...)...)
	}
	m = searchList("项目", "消息")
	if numField(t, m, "count") != 1 || numField(t, asObjects(t, fieldOf(t, m, "messages"))[0], "mid") != 20 {
		t.Fatalf("search AND = %v", m)
	}
	m = searchList(`"项目二消息"`)
	if numField(t, m, "count") != 1 || numField(t, asObjects(t, fieldOf(t, m, "messages"))[0], "mid") != 20 {
		t.Fatalf("search phrase = %v", m)
	}
	m = searchList("消息", "--sender", "王五")
	if numField(t, m, "count") != 2 {
		t.Fatalf("search sender = %v", m)
	}
	m = searchList("消息", "--type", "group")
	if numField(t, m, "count") != 3 {
		t.Fatalf("search type = %v", m)
	}
	m = searchList("消息", "--cid", "g1")
	if numField(t, m, "count") != 1 || numField(t, asObjects(t, fieldOf(t, m, "messages"))[0], "mid") != 10 {
		t.Fatalf("search cid = %v", m)
	}
	m = searchList("请查看", "--mentions-me")
	if numField(t, m, "count") != 1 || numField(t, asObjects(t, fieldOf(t, m, "messages"))[0], "mid") != 13 {
		t.Fatalf("search mentions = %v", m)
	}
	m = searchList("机器人", "--no-bots")
	if numField(t, m, "count") != 0 {
		t.Fatalf("search no-bots = %v", m)
	}
	if empty := strField(t, m, "messages"); !strings.Contains(empty, "0 条匹配消息") || !strings.Contains(empty, "no-bots") {
		t.Fatalf("search no-bots empty = %q", empty)
	}
	m = searchList("机器人")
	if numField(t, m, "count") != 1 || numField(t, asObjects(t, fieldOf(t, m, "messages"))[0], "mid") != 30 {
		t.Fatalf("search bot = %v", m)
	}
	m = searchList("请查看", "--fields", "sender_id,flags")
	row := asObjects(t, fieldOf(t, m, "messages"))[0]
	if numField(t, row, "sender_id") != 66666666 || !strings.Contains(strField(t, row, "flags"), "@我") {
		t.Fatalf("search fields = %v", row)
	}

	today := time.Now().Format("2006-01-02")
	m, _ = feed("--from", today+" 10:00", "--to", today+" 10:03")
	if numField(t, m, "count") != 9 {
		t.Fatalf("minute window = %v", m)
	}
	start := time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 10, 0, 30, 0, time.Local)
	m, _ = feed("--from", start.Format(time.RFC3339), "--to", start.Add(2*time.Minute).Format(time.RFC3339))
	if numField(t, m, "count") != 7 {
		t.Fatalf("rfc3339 window = %v", m)
	}
	m = searchList("消息", "--from", today+" 10:00", "--to", today+" 10:03")
	if numField(t, m, "count") != 3 {
		t.Fatalf("search minute window = %v", m)
	}
}

func TestCLIHelpAndValidation(t *testing.T) {
	home, dataDir := setupFeature(t)
	single := testUID + ":77777777"

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"--help"}, []string{"命令:", "contacts", "TOON", "--verbose", "--fields"}},
		{[]string{"messages", "--help"}, []string{"--around", "--group-by-conv", "时间格式 T", "--context N", "--fields", "--full"}},
		{[]string{"search", "--help"}, []string{"引号", "AND", "--any", "--sender", "--mentions-me", "--fields"}},
		{[]string{"conversations", "--help"}, []string{"--awaiting-reply", "--include-archived", "--no-top", "--fields", "--full"}},
		{[]string{"unread", "--help"}, []string{"--max-messages", "未读", "--full"}},
		{[]string{"contacts", "--help"}, []string{"QUERY", "共同群", "--fields"}},
		{[]string{"members", "--help"}, []string{"群昵称", "发言次数", "--fields"}},
		{[]string{"status", "--help"}, []string{"快照路径", "同步时间", "--fields"}},
		{[]string{"version", "--help"}, []string{"用法:", "输出版本号", "--verbose"}},
		{[]string{"help", "version"}, []string{"用法:", "输出版本号"}},
		{[]string{"sync", "--help"}, []string{"--force", "指纹"}},
		{[]string{"help", "search"}, []string{"引号", "时间格式 T"}},
		{[]string{"message", "--help"}, []string{"<cid>", "<mid>", "--fields", "--body-only", "--full", "flags"}},
	} {
		stdout, stderr, code := runCLI(t, home, tc.args...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v exit=%d stderr=%s", tc.args, code, stderr)
		}
		for _, want := range tc.want {
			if !strings.Contains(stdout, want) {
				t.Fatalf("%v help missing %q: %s", tc.args, want, stdout)
			}
		}
		if strings.Contains(stdout, "--format") {
			t.Fatalf("%v help still mentions --format: %s", tc.args, stdout)
		}
	}
	for _, tc := range []struct {
		args    []string
		removed []string
	}{
		{[]string{"search", "--help"}, []string{"--fallback", "--sync"}},
		{[]string{"messages", "--help"}, []string{"--before-count", "--after-count", "--quote-chain", "--sync"}},
		{[]string{"conversations", "--help"}, []string{"--sync"}},
		{[]string{"contacts", "--help"}, []string{"--sync"}},
		{[]string{"unread", "--help"}, []string{"--sync"}},
		{[]string{"members", "--help"}, []string{"--sync"}},
		{[]string{"message", "--help"}, []string{"--sync"}},
		{[]string{"sql", "--help"}, []string{"--sync"}},
	} {
		stdout, stderr, code := runCLI(t, home, tc.args...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v exit=%d stderr=%s", tc.args, code, stderr)
		}
		for _, removed := range tc.removed {
			if strings.Contains(stdout, removed) {
				t.Fatalf("%v help still mentions %s: %s", tc.args, removed, stdout)
			}
		}
	}

	bad := [][]string{
		{"messages", "--data", dataDir, "--around", "12"},
		{"messages", "--data", dataDir, "--around", "12", "--date", "today"},
		{"messages", "--data", dataDir, "--date", todayArg(), "--from", "today"},
		{"messages", "--data", dataDir, "--context", "-1", single},
		{"members", "--data", dataDir},
		{"members", "--data", dataDir, single},
		{"unread", "--data", dataDir, "--max-messages", "-2"},
		{"search", "--data", dataDir, "--type", "all", "x"},
		{"search", "--data", dataDir, "--from", "nonsense", "x"},
		{"conversations", "--data", dataDir, "--type", "all"},
		{"messages", "--data", dataDir, "--limit", "1", "--offset", "-1"},
		{"message", "--data", dataDir, "g1"},
		{"message", "--data", dataDir, "g1", "abc"},
	}
	for _, args := range bad {
		m, _ := runCLIError(t, home, 2, args...)
		assertError(t, m, "VALIDATION_ERROR", "")
		if _, ok := m["help"]; !ok {
			t.Fatalf("%v missing help: %v", args, m)
		}
	}
	m, _ := runCLIError(t, home, 1, "messages", "g1", "--data", dataDir, "--around", "999", "--context", "1")
	assertError(t, m, "NOT_FOUND", "未找到")
	assertHelpContains(t, m, "message g1 999")
	m, _ = runCLIError(t, home, 2, "help", "nope")
	assertError(t, m, "VALIDATION_ERROR", "未知命令")
	m, _ = runCLIError(t, home, 2, "nope")
	assertError(t, m, "VALIDATION_ERROR", "未知命令")
	assertHelpContains(t, m, "可用命令")
	m, _ = runCLIError(t, home, 2, "--nope")
	assertError(t, m, "VALIDATION_ERROR", "未知参数")
	m, out := runCLIError(t, home, 2, "conversations", "--data", dataDir, "--foo")
	assertError(t, m, "VALIDATION_ERROR", "未知参数")
	if !strings.Contains(out, "conversations 合法参数:") || !strings.Contains(out, "--keyword") || !strings.Contains(out, "全局参数:") || !strings.Contains(out, "--data") || !strings.Contains(out, "--verbose") {
		t.Fatalf("unknown flag help missing legal params: %s", out)
	}
	if !strings.Contains(out, "--foo") {
		t.Fatalf("unknown flag error does not echo --foo: %s", out)
	}

	for _, args := range [][]string{
		{"conversations", "--data", dataDir, "-v"},
		{"sync", "--data", dataDir, "-v"},
		{"version", "-v"},
		{"messages", "g1", "--data", dataDir, "-v"},
	} {
		m, _ := runCLIError(t, home, 2, args...)
		assertError(t, m, "VALIDATION_ERROR", "`-v` 已用于查看版本，调试日志请用 `--verbose`")
		assertHelpContains(t, m, "全局参数")
		if args[0] != "version" {
			assertHelpContains(t, m, "合法参数")
		}
	}
	for _, args := range [][]string{
		{"conversations", "--data", dataDir, "--format", "text"},
		{"version", "--format", "json"},
		{"--format", "text", "version"},
		{"messages", "g1", "--data", dataDir, "--format=json"},
	} {
		m, _ := runCLIError(t, home, 2, args...)
		assertError(t, m, "VALIDATION_ERROR", "`--format` 已移除，现统一输出 TOON")
	}

	fresh := filepath.Join(t.TempDir(), "fresh")
	m, _ = runCLIError(t, home, 3, "status", "--data", fresh)
	assertError(t, m, "NO_SNAPSHOT", "尚未同步")
	assertHelpContains(t, m, "dingtalk-reader sync --data "+fresh)
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatalf("status no snapshot created data dir: %v", err)
	}

	m, _ = runCLIError(t, home, 2, "conversations", "--data", fresh, "--fields", "bad")
	assertError(t, m, "VALIDATION_ERROR", "合法字段")
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatalf("invalid fields touched vault: %v", err)
	}
	m, _ = runCLIError(t, home, 2, "conversations", "--data", fresh, "--foo")
	assertError(t, m, "VALIDATION_ERROR", "未知参数")
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatalf("unknown flag touched vault: %v", err)
	}
	// 不存在的 mid 是 NOT_FOUND，不是空态
	m, _ = runCLIError(t, home, 1, "message", "g1", "424242", "--data", dataDir)
	assertError(t, m, "NOT_FOUND", "未找到指定消息")
}

func TestCLIUsage(t *testing.T) {
	home := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")

	m, _ := runCLIError(t, home, 2, "messages", "--data", dataDir, "--around", "1")
	assertError(t, m, "VALIDATION_ERROR", "cid")
	m, _ = runCLIError(t, home, 2, "conversations", "--data", dataDir, "--format", "xml")
	assertError(t, m, "VALIDATION_ERROR", "`--format` 已移除，现统一输出 TOON")
	m, _ = runCLIError(t, home, 2, "nope")
	assertError(t, m, "VALIDATION_ERROR", "未知命令")
	stdout, stderr, code := runCLI(t, home, "version")
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) == "" || strings.Contains(stdout, ":") {
		t.Fatalf("version exit=%d out=%q stderr=%s", code, stdout, stderr)
	}
}

func TestCLIOptionParsing(t *testing.T) {
	home := t.TempDir()
	createV2(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")
	runCLIObject(t, home, "sync", "--data", dataDir)

	for _, literal := range []string{"--help", "--version"} {
		m := runCLIObject(t, home, "search", "--data", dataDir, "--", literal)
		if numField(t, m, "count") != 0 {
			t.Fatalf("search -- %s = %v", literal, m)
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
		{"-v"},
		{"-V"},
		{"--version"},
		{"--data", dataDir, "version"},
	} {
		out, stderr, code := runCLI(t, home, args...)
		if code != 0 || strings.TrimSpace(out) != plain {
			t.Fatalf("%v exit=%d out=%q want=%q stderr=%s", args, code, out, plain, stderr)
		}
	}
	for _, args := range [][]string{
		{"version", "--version"},
		{"conversations", "--data", dataDir, "--version"},
		{"messages", "g1", "--data", dataDir, "--version"},
		{"messages", "g1", "--data", dataDir, "--sync"},
	} {
		m, _ := runCLIError(t, home, 2, args...)
		assertError(t, m, "VALIDATION_ERROR", "未知参数")
	}
	stdout, stderr, code := runCLI(t, home, "--data", dataDir, "version", "--help")
	if code != 0 || !strings.Contains(stdout, "用法:") || !strings.Contains(stdout, "输出版本号") {
		t.Fatalf("version global help exit=%d out=%s stderr=%s", code, stdout, stderr)
	}
	m, _ := runCLIError(t, home, 1, "messages", "g1", "--data", dataDir, "--uid", "11111111")
	assertError(t, m, "RUNTIME_ERROR", "UID")
	assertHelpContains(t, m, "sync")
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
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
}

type versionOutput struct {
	Version   string
	Commit    string
	Date      string
	GoVersion string
	Dirty     bool
}

func gitVersionOutput(t *testing.T, repo string, dirty bool) versionOutput {
	t.Helper()
	head := gitOutput(t, repo, "rev-parse", "HEAD")
	commitTime, err := time.Parse(time.RFC3339, gitOutput(t, repo, "show", "-s", "--format=%cI", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	commitTime = commitTime.UTC()
	want := versionOutput{
		Version:   "0.0.0-" + commitTime.Format("20060102150405") + "-" + head[:12],
		Commit:    head[:7],
		Date:      commitTime.Format(time.RFC3339),
		GoVersion: runtime.Version(),
		Dirty:     dirty,
	}
	if dirty {
		want.Version += "+dirty"
	}
	return want
}

func assertVersionText(t *testing.T, bin, home string, want versionOutput) {
	t.Helper()
	plain, stderr, code := runBinary(t, bin, home, "version")
	if code != 0 || strings.Count(plain, "\n") != 1 || strings.TrimSpace(plain) != want.Version {
		t.Fatalf("version exit=%d out=%q want=%q stderr=%s", code, plain, want.Version, stderr)
	}
	for _, args := range [][]string{{"-v"}, {"-V"}, {"--version"}} {
		out, stderr, code := runBinary(t, bin, home, args...)
		if code != 0 || strings.TrimSpace(out) != want.Version {
			t.Fatalf("%v exit=%d out=%q want=%q stderr=%s", args, code, out, want.Version, stderr)
		}
	}
	verbose, stderr, code := runBinary(t, bin, home, "version", "--verbose")
	wantVerbose := want.Version + " (commit " + want.Commit + ", built " + want.Date + ", " + runtime.Version() + ")\n"
	if code != 0 || verbose != wantVerbose {
		t.Fatalf("version --verbose exit=%d out=%q want=%q stderr=%s", code, verbose, wantVerbose, stderr)
	}
	out, stderr, code := runBinary(t, bin, home, "version", "-v")
	if code != 2 || stderr != "" {
		t.Fatalf("version -v exit=%d out=%s stderr=%s", code, out, stderr)
	}
	m := decodeTOON(t, out)
	assertError(t, m, "VALIDATION_ERROR", "`-v` 已用于查看版本，调试日志请用 `--verbose`")
	out, stderr, code = runBinary(t, bin, home, "version", "--format", "json")
	if code != 2 || stderr != "" {
		t.Fatalf("version --format exit=%d out=%s stderr=%s", code, out, stderr)
	}
	m = decodeTOON(t, out)
	assertError(t, m, "VALIDATION_ERROR", "`--format` 已移除，现统一输出 TOON")
}

func TestCLIVersion(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	copyWorkingTree(t, repo)
	gitOutput(t, repo, "init", "-q")
	gitOutput(t, repo, "add", "-A")
	gitOutput(t, repo, "-c", "user.name=e2e", "-c", "user.email=e2e@example.com", "commit", "-qm", "init")

	cleanBin := filepath.Join(t.TempDir(), "clean")
	buildCLI(t, repo, cleanBin)
	assertVersionText(t, cleanBin, home, gitVersionOutput(t, repo, false))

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
	assertVersionText(t, dirtyBin, home, gitVersionOutput(t, repo, true))

	archive := t.TempDir()
	copyWorkingTree(t, archive)
	archiveBin := filepath.Join(t.TempDir(), "archive")
	buildCLI(t, archive, archiveBin)
	plain, stderr, code := runBinary(t, archiveBin, home, "version")
	if code != 0 || strings.TrimSpace(plain) != "dev" {
		t.Fatalf("no-vcs version exit=%d out=%q stderr=%s", code, plain, stderr)
	}
	verbose, stderr, code := runBinary(t, archiveBin, home, "version", "--verbose")
	wantNoVCSVerbose := "dev (commit unknown, built unknown, " + runtime.Version() + ")\n"
	if code != 0 || verbose != wantNoVCSVerbose {
		t.Fatalf("no-vcs version --verbose exit=%d out=%q want=%q stderr=%s", code, verbose, wantNoVCSVerbose, stderr)
	}

	injected := filepath.Join(t.TempDir(), "dingtalk-reader-injected")
	build := exec.Command("go", "build", "-trimpath", "-ldflags",
		"-s -w -X main.version=0.2.0 -X main.commit=abc1234 -X main.date=2026-01-02T03:04:05Z",
		"-o", injected, "./cmd/dingtalk-reader")
	build.Dir = moduleRoot()
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("injected build failed: %v\n%s", err, out)
	}
	assertVersionText(t, injected, home, versionOutput{
		Version:   "0.2.0",
		Commit:    "abc1234",
		Date:      "2026-01-02T03:04:05Z",
		GoVersion: runtime.Version(),
	})
}

func TestCLITextCardAndActionLinks(t *testing.T) {
	home := t.TempDir()
	createLinksV3(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")
	runCLIObject(t, home, "sync", "--data", dataDir)
	m := runCLIObject(t, home, "messages", "g1", "--data", dataDir)
	var joined strings.Builder
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		joined.WriteString(strField(t, row, "text"))
		joined.WriteString("\n")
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
		if !strings.Contains(joined.String(), want) {
			t.Fatalf("messages missing %q: %s", want, joined.String())
		}
	}
}

func TestCLIMessageDetail(t *testing.T) {
	home := t.TempDir()
	createV3(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")
	runCLIObject(t, home, "sync", "--data", dataDir)

	m := runCLIObject(t, home, "message", "g1", "4", "--data", dataDir)
	if numField(t, m, "mid") != 4 || strField(t, m, "cid") != "g1" || strField(t, m, "text") != "这条已撤回" {
		t.Fatalf("recalled message = %v", m)
	}
	if !strings.Contains(strField(t, m, "flags"), "已撤回") {
		t.Fatalf("recalled flags = %v", m)
	}
	if hasKey(m, "help") {
		t.Fatalf("short message detail should omit help: %v", m)
	}

	m = runCLIObject(t, home, "message", "g1", "8", "--data", dataDir)
	if !strings.Contains(strField(t, m, "text"), "回复正文") || !strings.Contains(strField(t, m, "text"), "引用 张三") {
		t.Fatalf("quote message text = %v", m)
	}
	if hasKey(m, "quote") {
		t.Fatalf("default detail should omit quote metadata: %v", m)
	}
	m = runCLIObject(t, home, "message", "g1", "8", "--data", dataDir, "--fields", "quote")
	quote := mapField(t, m, "quote")
	if strField(t, quote, "sender_name") != "张三" || !strings.Contains(strField(t, quote, "text"), "群消息正文") {
		t.Fatalf("quote metadata = %v", quote)
	}

	m = runCLIObject(t, home, "message", "g1", "9", "--data", dataDir, "--fields", "card")
	if !strings.Contains(strField(t, m, "text"), "周报卡片") {
		t.Fatalf("card text = %v", m)
	}
	card := mapField(t, m, "card")
	if strField(t, card, "title") != "周报卡片" || strField(t, card, "url") != "https://example.com/card" {
		t.Fatalf("card metadata = %v", card)
	}

	m = runCLIObject(t, home, "message", "g1", "16", "--data", dataDir, "--fields", "attachments,reactions")
	atts := asObjects(t, fieldOf(t, m, "attachments"))
	if len(atts) != 1 || strField(t, atts[0], "filename") != "附件.txt" {
		t.Fatalf("attachments metadata = %v", atts)
	}
	reactions := mapField(t, m, "reactions")
	if numField(t, reactions, "emotion_count") != 1 {
		t.Fatalf("reactions metadata = %v", reactions)
	}

	m = runCLIObject(t, home, "message", "g1", "13", "--data", dataDir, "--fields", "images")
	images := asObjects(t, fieldOf(t, m, "images"))
	if len(images) != 1 || strField(t, images[0], "local_path") == "" {
		t.Fatalf("images metadata = %v", images)
	}
	if !strings.Contains(strField(t, m, "text"), "图集 [图片(原图): ") {
		t.Fatalf("images text = %v", m)
	}

	m, _ = runCLIError(t, home, 1, "message", "g1", "99999", "--data", dataDir)
	assertError(t, m, "NOT_FOUND", "未找到指定消息")
	assertHelpContains(t, m, "messages <cid> --around <mid>")

	freshData := filepath.Join(t.TempDir(), "fresh")
	m = runCLIObject(t, home, "message", testUID+":"+testPeer, "1", "--data", freshData)
	if numField(t, m, "mid") != 1 {
		t.Fatalf("message auto-sync = %v", m)
	}
}

func TestCLITruncation(t *testing.T) {
	home, dataDir := setupFeature(t)
	single := testUID + ":77777777"
	longText := strings.Repeat("长", 350)
	longerText := strings.Repeat("更", 1200)
	base := time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 10, 0, 0, 0, time.Local).UnixMilli()
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		insertLong := func(mid int64, cid, sender, text string) {
			execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
				mid, cid, sender, base+int64(mid)*1000, `{"text":"`+text+`"}`)
		}
		insertLong(200, "g1", "77777777", longText)
		insertLong(201, "g1", "77777777", longerText)
		execSQL(t, db, `INSERT INTO tbmsg_000 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			202, single, "77777777", base+400000, `{"text":"`+longText+`"}`)
		execSQL(t, db, `UPDATE tbconversation SET unreadCount = 4 WHERE cid = ?`, single)
	})

	m := runCLIObject(t, home, "messages", "g1", "--data", dataDir)
	var row200 map[string]any
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 200 {
			row200 = row
		}
	}
	if row200 == nil {
		t.Fatalf("long message missing: %v", m)
	}
	text := strField(t, row200, "text")
	if !strings.HasSuffix(text, "... (已截断，共 350 字)") || len([]rune(strings.TrimSuffix(text, "... (已截断，共 350 字)"))) != 300 {
		t.Fatalf("truncated list text = %q", text)
	}
	assertHelpContains(t, m, "messages g1 --full --limit 50 --offset 0")

	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--full")
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 200 && strField(t, row, "text") != longText {
			t.Fatalf("--full message text not full")
		}
	}

	m = runCLIObject(t, home, "search", "长", "--data", dataDir)
	var searchRow map[string]any
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 200 {
			searchRow = row
		}
	}
	if searchRow == nil || !strings.HasSuffix(strField(t, searchRow, "text"), "... (已截断，共 350 字)") {
		t.Fatalf("search truncation = %v", searchRow)
	}
	assertHelpContains(t, m, "search 长 --full --limit 50 --offset 0")

	m = runCLIObject(t, home, "message", "g1", "201", "--data", dataDir)
	if text := strField(t, m, "text"); !strings.HasSuffix(text, "... (已截断，共 1200 字)") {
		t.Fatalf("detail truncation = %q", text[len(text)-40:])
	}
	assertHelpContains(t, m, "message g1 201 --full")
	m = runCLIObject(t, home, "message", "g1", "201", "--data", dataDir, "--full")
	if strField(t, m, "text") != longerText || hasKey(m, "help") {
		t.Fatalf("detail --full self-contained = %v", m)
	}

	m = runCLIObject(t, home, "unread", "--data", dataDir)
	foundLong := false
	for _, conv := range asObjects(t, fieldOf(t, m, "conversations")) {
		for _, mm := range asObjects(t, fieldOf(t, conv, "messages")) {
			if strings.HasSuffix(strField(t, mm, "text"), "... (已截断，共 350 字)") {
				foundLong = true
			}
		}
	}
	if !foundLong {
		t.Fatalf("unread did not truncate long text: %v", m)
	}
	assertHelpContains(t, m, "unread --full")
	m = runCLIObject(t, home, "unread", "--data", dataDir, "--full")
	for _, conv := range asObjects(t, fieldOf(t, m, "conversations")) {
		for _, mm := range asObjects(t, fieldOf(t, conv, "messages")) {
			if strField(t, mm, "text") == longText {
				foundLong = false
			}
		}
	}
	if foundLong {
		t.Fatalf("unread --full still truncated")
	}

	m = runCLIObject(t, home, "conversations", "--data", dataDir, "--awaiting-reply")
	var awaitingSingle map[string]any
	for _, row := range asObjects(t, fieldOf(t, m, "conversations")) {
		if strField(t, row, "cid") == single {
			awaitingSingle = row
		}
	}
	if awaitingSingle == nil || !strings.HasSuffix(strField(t, awaitingSingle, "awaiting_text"), "... (已截断，共 350 字)") {
		t.Fatalf("awaiting truncation = %v", awaitingSingle)
	}
	assertHelpContains(t, m, "conversations --awaiting-reply --full --limit 50 --offset 0")
	m = runCLIObject(t, home, "conversations", "--data", dataDir, "--awaiting-reply", "--full")
	for _, row := range asObjects(t, fieldOf(t, m, "conversations")) {
		if strField(t, row, "cid") == single && strField(t, row, "awaiting_text") != longText {
			t.Fatalf("awaiting --full not full")
		}
	}
}

func TestCLIReviewRegressions(t *testing.T) {
	home, dataDir := setupFeature(t)
	now := time.Now().UnixMilli()
	multiline := "第一行\n 第二行  末尾"
	quoteText := strings.Repeat("原", 1300)
	attachText := strings.Repeat("附", 1300)
	descText := strings.Repeat("述", 1300)
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			300, "g1", "77777777", now+300000, `{"text":`+strconv.Quote(multiline)+`}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			301, "g1", "77777777", now+301000, `{"text":`+strconv.Quote(quoteText)+`}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 3100, ?, 0, '', '', 0, ?)`,
			302, "g1", "77777777", now+302000,
			`{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":"回复长引用"}}]}}]}}}]}`,
			`{"topicSourceMsgId":"301","topicSourceCid":"g1"}`)
		content := `{"text":"附件消息","attachments":[{"type":501,"extension":{"markdown":` + strconv.Quote(attachText) + `,"desc":` + strconv.Quote(descText) + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			303, "g1", "77777777", now+303000, content)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			304, "g1", "77777777", now+304000, `{"text":`+strconv.Quote("   ")+`}`)
		colAtt := `[{"type":501,"url":"u","size":1,"extension":{"f_name":"col.pdf","markdown":"列MD","desc":"列描述"}}]`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', ?, 0, '')`,
			305, "g1", "77777777", now+305000, `{"text":"列附件"}`, colAtt)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			306, "g1", "77777777", now+306000, `{"text":`+strconv.Quote(strings.Repeat("部署失败 ", 120))+`}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
			307, "g1", "77777777", now+307000, `{"text":"@77777777 请看"}`, `{"77777777":"张三"}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, ?)`,
			308, "g1", "77777777", now+308000, `{"text":" "}`,
			`{"interaction":{"emotionCount":1,"sampleEmotions":[{"name":"OK","count":1}]}}`)
		fallbackContent := `{"attachments":[{"type":501,"extension":{"markdown":"内容MD","desc":"内容描述"}}]}`
		fallbackCol := `[{"type":501,"url":"u","size":1,"extension":{"f_name":"fallback.pdf"}}]`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', ?, 0, '')`,
			309, "g1", "77777777", now-100000, fallbackContent, fallbackCol)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			310, "g1", "77777777", now-101000, `{"text":`+strconv.Quote("[图片]"+strings.Repeat("长", 1320))+`}`)
		fileCol := `[{"type":501,"extension":{"f_name":"f.pdf"}}]`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', ?, 0, '')`,
			311, "g1", "77777777", now-102000, `{"text":`+strconv.Quote("[文件]"+strings.Repeat("长", 1320))+`}`, fileCol)
	})

	m := runCLIObject(t, home, "message", "g1", "300", "--data", dataDir, "--full")
	if got := strField(t, m, "text"); got != multiline {
		t.Fatalf("multiline detail text = %q", got)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--full")
	foundMultiline := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 300 && strField(t, row, "text") == multiline {
			foundMultiline = true
		}
	}
	if !foundMultiline {
		t.Fatalf("multiline list text lost whitespace: %v", m)
	}
	m = runCLIObject(t, home, "message", "g1", "304", "--data", dataDir, "--full")
	if got := strField(t, m, "text"); got != "   " {
		t.Fatalf("whitespace detail text = %q", got)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--full")
	foundWhitespace := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 304 && strField(t, row, "text") == "   " {
			foundWhitespace = true
		}
	}
	if !foundWhitespace {
		t.Fatalf("whitespace list text lost: %v", m)
	}
	m = runCLIObject(t, home, "message", "g1", "305", "--data", dataDir, "--fields", "attachments", "--full")
	colAtts := asObjects(t, fieldOf(t, m, "attachments"))
	if len(colAtts) != 1 || strField(t, colAtts[0], "markdown") != "列MD" || strField(t, colAtts[0], "description") != "列描述" {
		t.Fatalf("column attachment metadata = %v", colAtts)
	}
	m = runCLIObject(t, home, "message", "g1", "309", "--data", dataDir, "--fields", "attachments", "--full")
	colAtts = asObjects(t, fieldOf(t, m, "attachments"))
	if len(colAtts) != 1 || strField(t, colAtts[0], "markdown") != "内容MD" || strField(t, colAtts[0], "description") != "内容描述" {
		t.Fatalf("column attachment content fallback metadata = %v", colAtts)
	}
	m = runCLIObject(t, home, "message", "g1", "310", "--data", dataDir)
	if text := strField(t, m, "text"); !strings.HasPrefix(text, "[图片(未缓存)]") || !strings.HasSuffix(text, "... (已截断，共 1324 字)") {
		t.Fatalf("truncated image rendering = %q", text)
	}
	m = runCLIObject(t, home, "message", "g1", "311", "--data", dataDir)
	if text := strField(t, m, "text"); !strings.HasPrefix(text, "[文件: f.pdf ") || !strings.HasSuffix(text, "... (已截断，共 1324 字)") {
		t.Fatalf("truncated file rendering = %q", text)
	}
	m = runCLIObject(t, home, "message", "g1", "307", "--data", dataDir, "--full")
	if got := strField(t, m, "text"); got != "@77777777 请看" {
		t.Fatalf("full @ mention text rewritten: %q", got)
	}
	m = runCLIObject(t, home, "message", "g1", "307", "--data", dataDir)
	if got := strField(t, m, "text"); got != "@张三 请看" {
		t.Fatalf("default @ mention text = %q", got)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--full")
	foundRawMention := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 307 && strField(t, row, "text") == "@77777777 请看" {
			foundRawMention = true
		}
	}
	if !foundRawMention {
		t.Fatalf("messages --full rewrote @ mention: %v", m)
	}
	m = runCLIObject(t, home, "search", "请看", "--data", dataDir, "--full")
	foundRawSearchMention := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 307 && strField(t, row, "text") == "@77777777 请看" {
			foundRawSearchMention = true
		}
	}
	if !foundRawSearchMention {
		t.Fatalf("search --full rewrote @ mention: %v", m)
	}
	m = runCLIObject(t, home, "message", "g1", "308", "--data", dataDir, "--full")
	if got := strField(t, m, "text"); got != " \n[回应: OK×1]" {
		t.Fatalf("whitespace message with reaction = %q", got)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--full")
	foundWhitespaceReaction := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 308 && strField(t, row, "text") == " \n[回应: OK×1]" {
			foundWhitespaceReaction = true
		}
	}
	if !foundWhitespaceReaction {
		t.Fatalf("messages --full lost whitespace around reaction: %v", m)
	}

	m = runCLIObject(t, home, "message", "g1", "302", "--data", dataDir, "--fields", "quote", "--full")
	quote := mapField(t, m, "quote")
	if strField(t, quote, "text") != quoteText {
		t.Fatalf("full quote metadata truncated: %v", m)
	}
	if hasKey(m, "help") {
		if h := strings.Join(helpList(t, m), " "); strings.Contains(h, "--full") {
			t.Fatalf("full quote help still suggests --full: %v", h)
		}
	}
	m = runCLIObject(t, home, "message", "g1", "302", "--data", dataDir, "--fields", "quote")
	quote = mapField(t, m, "quote")
	if !strings.HasSuffix(strField(t, quote, "text"), "... (已截断，共 1300 字)") {
		t.Fatalf("quote truncation marker missing: %v", quote)
	}
	assertHelpContains(t, m, "message g1 302 --fields quote --full")

	m = runCLIObject(t, home, "message", "g1", "303", "--data", dataDir, "--fields", "attachments", "--full")
	atts := asObjects(t, fieldOf(t, m, "attachments"))
	if len(atts) != 1 || strField(t, atts[0], "markdown") != attachText || strField(t, atts[0], "description") != descText {
		t.Fatalf("full attachment metadata truncated: %v", atts)
	}
	if hasKey(m, "help") {
		if h := strings.Join(helpList(t, m), " "); strings.Contains(h, "--full") {
			t.Fatalf("full attachment help still suggests --full: %v", h)
		}
	}
	m = runCLIObject(t, home, "message", "g1", "303", "--data", dataDir, "--fields", "attachments")
	atts = asObjects(t, fieldOf(t, m, "attachments"))
	if !strings.HasSuffix(strField(t, atts[0], "markdown"), "... (已截断，共 1300 字)") || !strings.HasSuffix(strField(t, atts[0], "description"), "... (已截断，共 1300 字)") {
		t.Fatalf("attachment truncation marker missing: %v", atts)
	}
	assertHelpContains(t, m, "message g1 303 --fields attachments --full")

	m = runCLIObject(t, home, "messages", "--sender", "张三", "--data", dataDir)
	foundTruncated := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if strings.HasSuffix(strField(t, row, "text"), "... (已截断，共 1300 字)") {
			foundTruncated = true
		}
	}
	if !foundTruncated {
		t.Fatalf("long list message not truncated: %v", m)
	}
	h := strings.Join(helpList(t, m), " ")
	if !strings.Contains(h, "--sender") || !strings.Contains(h, "--full") || !strings.Contains(h, "--limit 50") || !strings.Contains(h, "--offset 0") {
		t.Fatalf("messages full help lost filters/paging: %v", h)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--full")
	foundFullQuote := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 302 && strings.Contains(strField(t, row, "text"), quoteText) {
			foundFullQuote = true
		}
	}
	if !foundFullQuote {
		t.Fatalf("messages --full lost full quote: %v", m)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--fields", "quote", "--full", "--limit", "1")
	h = strings.Join(helpList(t, m), " ")
	if !strings.Contains(h, "--fields quote") || !strings.Contains(h, "--full") || !strings.Contains(h, "--offset 1") {
		t.Fatalf("messages full continuation lost fields/full: %v", h)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--fields", "text", "--limit", "1")
	h = strings.Join(helpList(t, m), " ")
	if !strings.Contains(h, "--fields text") || !strings.Contains(h, "--offset 1") {
		t.Fatalf("messages continuation lost fields: %v", h)
	}
	m = runCLIObject(t, home, "search", "部署", "失败", "--data", dataDir, "--fields", "text")
	h = strings.Join(helpList(t, m), " ")
	if !strings.Contains(h, "search 部署 失败 --fields text --full --limit 50 --offset 0") {
		t.Fatalf("search help lost terms/fields/full: %v", h)
	}
	m, _ = runCLIError(t, home, 2, "messages", "g1", "--data", dataDir, "--limit", "张三")
	if errText := strField(t, m, "error"); errText != "参数值无效: --limit" {
		t.Fatalf("invalid numeric error leaked value: %v", m)
	}
	m, _ = runCLIError(t, home, 2, "search", "x", "--data", dataDir, "--from", "联系人张三")
	if errText := strField(t, m, "error"); !strings.Contains(errText, "无效的时间") || strings.Contains(errText, "联系人张三") {
		t.Fatalf("invalid time error leaked value: %v", m)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"messages", "--张三"}, "未知参数: --张三"},
		{[]string{"messages", "-张"}, "未知参数: -张"},
		{[]string{"messages", "--data"}, "参数缺少值: --data"},
	} {
		m, _ = runCLIError(t, home, 2, tc.args...)
		if errText := strField(t, m, "error"); errText != tc.want {
			t.Fatalf("parse error for %v = %q want %q", tc.args, errText, tc.want)
		}
	}

	m = runCLIObject(t, home, "conversations", "--type", "group", "--limit", "1", "--data", dataDir)
	assertHelpContains(t, m, "--type group --limit 1 --offset 1")

	m = runCLIObject(t, home, "messages", "g1", "--offset", "100", "--data", dataDir)
	rows, ok := m["messages"]
	if !strings.HasPrefix(strField(t, m, "count"), "0 of ") || !ok {
		t.Fatalf("messages empty page = %v", m)
	}
	if arr, ok := rows.([]any); !ok || len(arr) != 0 {
		t.Fatalf("messages empty page should be empty array: %v", m)
	}

	badData := filepath.Join(t.TempDir(), "bad")
	runCLIObject(t, home, "sync", "--data", badData)
	if err := os.WriteFile(filepath.Join(badData, "decrypted", "current"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	errOut, _ := runCLIError(t, home, 1, "--data", badData)
	assertError(t, errOut, "RUNTIME_ERROR", "")
}

func TestCLIAwaitingFilters(t *testing.T) {
	home, dataDir := setupFeature(t)
	base := time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 10, 0, 0, 0, time.Local)
	ms := func(seconds int64) int64 { return base.UnixMilli() + seconds*1000 }
	at := `{"` + testUID + `":"我"}`
	mutateSource(t, home, dataDir, func(db *sql.DB) {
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
	})

	list := func(args ...string) (int64, map[string]map[string]any) {
		t.Helper()
		m := runCLIObject(t, home, append([]string{"conversations", "--data", dataDir}, args...)...)
		byCID := map[string]map[string]any{}
		for _, row := range asObjects(t, fieldOf(t, m, "conversations")) {
			byCID[strField(t, row, "cid")] = row
		}
		return numField(t, m, "count"), byCID
	}

	total, byCID := list("--awaiting-reply")
	if total != 3 {
		t.Fatalf("default awaiting total=%d convs=%v", total, byCID)
	}
	if _, ok := byCID["g2"]; !ok || strField(t, byCID["g2"], "awaiting_sender") != "王五" {
		t.Fatalf("g2 awaiting missing: %v", byCID)
	}
	if _, ok := byCID["g4"]; ok {
		t.Fatalf("archived awaiting leaked: %v", byCID)
	}
	if _, ok := byCID[testUID+":88888888"]; ok {
		t.Fatalf("bot awaiting leaked: %v", byCID)
	}
	for _, cid := range []string{"g5", "g6", "g7"} {
		if _, ok := byCID[cid]; ok {
			t.Fatalf("filtered awaiting leaked %s: %v", cid, byCID)
		}
	}
	total, byCID = list("--awaiting-reply", "--include-archived")
	if total != 4 {
		t.Fatalf("awaiting include-archived total=%d convs=%v", total, byCID)
	}
	if _, ok := byCID["g4"]; !ok {
		t.Fatalf("archived awaiting missing: %v", byCID)
	}
	total, byCID = list("--awaiting-reply", "--no-bots")
	if total != 3 {
		t.Fatalf("awaiting no-bots total=%d convs=%v", total, byCID)
	}
	if _, ok := byCID[testUID+":88888888"]; ok {
		t.Fatalf("bot awaiting leaked with no-bots: %v", byCID)
	}
	total, byCID = list("--awaiting-reply", "--include-archived", "--no-bots")
	if total != 4 {
		t.Fatalf("awaiting combined total=%d convs=%v", total, byCID)
	}
	if _, ok := byCID["g4"]; !ok {
		t.Fatalf("archived awaiting missing combined: %v", byCID)
	}
	total, byCID = list("--awaiting-reply", "--awaiting-since", "all")
	if total != 4 {
		t.Fatalf("awaiting-since all total=%d convs=%v", total, byCID)
	}
	if _, ok := byCID["g5"]; !ok {
		t.Fatalf("awaiting-since all missing old mention: %v", byCID)
	}
	for _, cid := range []string{"g6", "g7"} {
		if _, ok := byCID[cid]; ok {
			t.Fatalf("awaiting-since all leaked noise %s: %v", cid, byCID)
		}
	}
	for _, since := range []string{"2020-01-01", "-30"} {
		total, byCID = list("--awaiting-reply", "--awaiting-since", since)
		if total != 4 {
			t.Fatalf("awaiting-since %s total=%d convs=%v", since, total, byCID)
		}
		if _, ok := byCID["g5"]; !ok {
			t.Fatalf("awaiting-since %s missing old mention: %v", since, byCID)
		}
	}
}

func TestCLIAwaitingSinceValidationBeforeSnapshot(t *testing.T) {
	home := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")
	for _, args := range [][]string{
		{"conversations", "--data", dataDir, "--awaiting-since", "nonsense"},
		{"conversations", "--data", dataDir, "--awaiting-since", ""},
		{"conversations", "--data", dataDir, "--active-since", "nonsense"},
		{"messages", "g1", "--data", dataDir, "--date", "nonsense"},
		{"messages", "g1", "--data", dataDir, "--from", "nonsense"},
		{"search", "x", "--data", dataDir, "--from", "nonsense"},
		{"messages", "--data", dataDir, "--around", "1"},
		{"conversations", "--data", dataDir, "--fields", "bogus"},
		{"conversations", "--data", dataDir, "--unknown"},
	} {
		m, _ := runCLIError(t, home, 2, args...)
		assertError(t, m, "VALIDATION_ERROR", "")
	}
	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatalf("validation created data dir: %v", err)
	}
}

func TestCLIRecalledFlag(t *testing.T) {
	home := t.TempDir()
	createV3(t, home)
	dataDir := filepath.Join(t.TempDir(), "data")
	runCLIObject(t, home, "sync", "--data", dataDir)
	m := runCLIObject(t, home, "messages", "g1", "--data", dataDir)
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 4 {
			t.Fatalf("default messages exposed recalled: %v", row)
		}
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--include-recalled", "--fields", "flags")
	found := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 4 {
			found = strings.Contains(strField(t, row, "flags"), "已撤回") && strField(t, row, "text") == "这条已撤回"
		}
	}
	if !found {
		t.Fatalf("include-recalled missing recalled row: %v", m)
	}
	m = runCLIObject(t, home, "search", "这条已撤回", "--data", dataDir)
	if numField(t, m, "count") != 0 {
		t.Fatalf("default search leaked recalled: %v", m)
	}
	m = runCLIObject(t, home, "search", "这条已撤回", "--data", dataDir, "--include-recalled")
	if numField(t, m, "count") != 1 {
		t.Fatalf("include-recalled search = %v", m)
	}
	m, _ = runCLIError(t, home, 1, "messages", "g1", "--data", dataDir, "--around", "4", "--context", "1")
	assertError(t, m, "NOT_FOUND", "未找到")
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--around", "4", "--context", "1", "--include-recalled")
	if !strings.Contains(strField(t, asObjects(t, fieldOf(t, m, "messages"))[1], "text"), "这条已撤回") {
		t.Fatalf("include-recalled around = %v", m)
	}
}

func TestCLIRichTextQuoteFullOriginal(t *testing.T) {
	home, dataDir := setupFeature(t)
	orig := "要上线的数据集：\nVarisk：/mnt/genos100-new/integrated_expansion_20261109_v1/dataset.parquet"
	now := time.Now().UnixMilli()
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			40, "g1", "77777777", now, `{"text":`+strconv.Quote(orig)+`}`)
		md := "> ###### 张三\n> 要上线的数据集：\n> Varisk：...\n\n---------------\n#### 请核对列表"
		ext := `{"markdown":` + strconv.Quote(md) + `,"md_original_mid":"40","md_original_cid":"g1"}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
			41, "g1", "77777777", now+1000, `{"attachments":[{"type":1200,"extension":`+strconv.Quote(ext)+`}]}`)
	})
	m := runCLIObject(t, home, "messages", "g1", "--data", dataDir)
	want := "> 要上线的数据集：\n> Varisk：/mnt/genos100-new/integrated_expansion_20261109_v1/dataset.parquet\n\n#### 请核对列表"
	found := false
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == 41 {
			found = strField(t, row, "text") == want
		}
	}
	if !found {
		t.Fatalf("rich text quote full original missing: %v", asObjects(t, fieldOf(t, m, "messages")))
	}
	m = runCLIObject(t, home, "search", "integrated_expansion_20261109_v1", "--data", dataDir)
	if numField(t, m, "count") != 2 {
		t.Fatalf("search full rich quote = %v", m)
	}
}

func TestCLIQueryAutoSync(t *testing.T) {
	home := t.TempDir()
	acct := filepath.Join(t.TempDir(), testUID+"_v2")
	plain := filepath.Join(t.TempDir(), "plain.db")
	rawDB, _, _ := buildPlain(t, plain, false, testUID)
	mustWrite(t, filepath.Join(acct, "DBFiles", "dingtalk.db"), encryptPages([]byte(testV2Key), rawDB))
	dataDir := filepath.Join(t.TempDir(), "data")
	out, stderr, code := runCLI(t, home, "sync", "--data", dataDir, "--dingtalk-dir", acct)
	if code != 0 || stderr != "" {
		t.Fatalf("sync exit=%d stderr=%s out=%s", code, stderr, out)
	}
	syncOut := decodeTOON(t, out)
	if help := helpList(t, syncOut); len(help) == 0 || !strings.Contains(strings.Join(help, " "), "--dingtalk-dir") {
		t.Fatalf("sync help did not pass through explicit --dingtalk-dir: %v", help)
	}
	m := runCLIObject(t, home, "conversations", "--data", dataDir)
	if hasKey(m, "stale") {
		t.Fatalf("fresh conversations has stale: %v", m)
	}
	source := filepath.Join(acct, "DBFiles", "dingtalk.db")
	beforeSnap := snapshotPath(t, dataDir)
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(source, future, future); err != nil {
		t.Fatal(err)
	}
	out, stderr, code = runCLI(t, home, "conversations", "--data", dataDir)
	if code != 0 || stderr != "" {
		t.Fatalf("auto-sync conversations exit=%d stderr=%s out=%s", code, stderr, out)
	}
	if strings.Contains(out, acct) {
		t.Fatalf("auto-sync conversations leaked recorded source path: %s", out)
	}
	m = decodeTOON(t, out)
	if hasKey(m, "stale") {
		t.Fatalf("auto-synced conversations has stale: %v", m)
	}
	if afterSnap := snapshotPath(t, dataDir); afterSnap == beforeSnap {
		t.Fatalf("source mtime change did not rebuild snapshot: %s", afterSnap)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	m = runCLIObject(t, home, "conversations", "--data", dataDir)
	if hasKey(m, "stale") || numField(t, m, "count") == 0 {
		t.Fatalf("offline fallback conversations = %v", m)
	}
	m = runCLIObject(t, home, "status", "--data", dataDir)
	if hasKey(m, "stale") || hasKey(m, "help") {
		t.Fatalf("status = %v", m)
	}
}

func TestCLINoSyncSkipsAutoSync(t *testing.T) {
	home, dataDir := setupFeature(t)
	source := filepath.Join(home, ".config", "DingTalk", testUID+"_v2", "DBFiles", "dingtalk.db")
	beforeSnap := snapshotPath(t, dataDir)
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(source, future, future); err != nil {
		t.Fatal(err)
	}
	m := runCLIObject(t, home, "conversations", "--data", dataDir, "--no-sync")
	if hasKey(m, "stale") {
		t.Fatalf("no-sync conversations has stale: %v", m)
	}
	if afterSnap := snapshotPath(t, dataDir); afterSnap != beforeSnap {
		t.Fatalf("--no-sync rebuilt snapshot: %s -> %s", beforeSnap, afterSnap)
	}
}

func TestCLIHelpAndValidationExtra(t *testing.T) {
	home, dataDir := setupFeature(t)
	m := runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--fields", "all", "--limit", "2")
	row := asObjects(t, fieldOf(t, m, "messages"))[0]
	for _, key := range []string{"mid", "at", "sender", "text", "sender_id", "content_type", "created_at", "quote", "card", "attachments", "images", "reactions", "at_ids", "flags"} {
		if !hasKey(row, key) {
			t.Fatalf("--fields all missing %s: %v", key, row)
		}
	}
	m = runCLIObject(t, home, "unread", "--data", dataDir, "--full")
	if _, ok := m["conversations"].([]any); !ok {
		t.Fatalf("unread --full = %v", m)
	}
}

func todayArg() string {
	return time.Now().Format("2006-01-02")
}

func TestCLIBatchAndCompatibility(t *testing.T) {
	home, dataDir := setupFeature(t)
	now := time.Now().UnixMilli()
	longBody := "第一行\n" + strings.Repeat("长", 420)
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		insert := func(cid string, mid int64, text string) {
			execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
				mid, cid, "77777777", now+mid*1000, `{"text":`+strconv.Quote(text)+`}`)
		}
		insert("g1", 601, longBody)
		insert("g1", 602, "唯一mid正文")
		insert("g2", 602, "重复mid正文")
		insert("g1", 603, "批量g1消息")
		insert("g2", 604, "批量g2消息")
	})

	m := runCLIObject(t, home, "conversations", "项目群", "--data", dataDir)
	if numField(t, m, "count") != 1 || strField(t, asObjects(t, fieldOf(t, m, "conversations"))[0], "cid") != "g1" {
		t.Fatalf("conversations query positional = %v", m)
	}
	byFlag := runCLIObject(t, home, "conversations", "--keyword", "项目群", "--data", dataDir)
	if numField(t, byFlag, "count") != numField(t, m, "count") {
		t.Fatalf("conversations --keyword = %v", byFlag)
	}
	if m, _ := runCLIError(t, home, 2, "conversations", "项目群", "--keyword", "老张", "--data", dataDir); strField(t, m, "code") != "VALIDATION_ERROR" {
		t.Fatalf("conversations conflict = %v", m)
	}
	if m, _ := runCLIError(t, home, 2, "conversations", "a", "b", "--data", dataDir); strField(t, m, "code") != "VALIDATION_ERROR" {
		t.Fatalf("conversations extra positional = %v", m)
	}

	batch := runCLIObject(t, home, "messages", "g1,g2", "--data", dataDir, "--limit", "100")
	rows := asObjects(t, fieldOf(t, batch, "messages"))
	if len(rows) == 0 {
		t.Fatalf("batch messages empty = %v", batch)
	}
	seenBatch := map[int64]string{}
	for _, row := range rows {
		if !hasKey(row, "cid") || !hasKey(row, "conv") {
			t.Fatalf("batch row missing cid/conv: %v", row)
		}
		cid := strField(t, row, "cid")
		if cid != "g1" && cid != "g2" {
			t.Fatalf("batch included cid %s: %v", cid, row)
		}
		seenBatch[numField(t, row, "mid")] = cid
	}
	if seenBatch[603] != "g1" || seenBatch[604] != "g2" {
		t.Fatalf("batch missing inserted mids: %v", seenBatch)
	}
	batchFlag := runCLIObject(t, home, "messages", "--cid", "g1,g2", "--data", dataDir, "--limit", "100")
	if numField(t, batchFlag, "count") != numField(t, batch, "count") {
		t.Fatalf("batch --cid count = %v vs %v", batchFlag["count"], batch["count"])
	}
	m = runCLIObject(t, home, "messages", "g1", "--cid", "g1", "--data", dataDir, "--limit", "100")
	if numField(t, m, "count") < 1 {
		t.Fatalf("messages positional and --cid equal = %v", m)
	}
	if m, _ := runCLIError(t, home, 2, "messages", "g1", "--cid", "g2", "--data", dataDir); strField(t, m, "code") != "VALIDATION_ERROR" {
		t.Fatalf("messages cid conflict = %v", m)
	}
	if m, _ := runCLIError(t, home, 2, "messages", "g1", "g2", "--data", dataDir); strField(t, m, "code") != "VALIDATION_ERROR" {
		t.Fatalf("messages extra positional = %v", m)
	}
	if m, _ := runCLIError(t, home, 2, "messages", "g1,g2", "--around", "603", "--data", dataDir); strField(t, m, "code") != "VALIDATION_ERROR" {
		t.Fatalf("messages multi cid around = %v", m)
	}

	m = runCLIObject(t, home, "message", "603", "--data", dataDir)
	if numField(t, m, "mid") != 603 || strField(t, m, "cid") != "g1" || strField(t, m, "text") != "批量g1消息" {
		t.Fatalf("single-arg unique message = %v", m)
	}
	m = runCLIObject(t, home, "message", "602", "--data", dataDir)
	if numField(t, m, "count") != 2 || len(asObjects(t, fieldOf(t, m, "candidates"))) != 2 {
		t.Fatalf("single-arg duplicate message = %v", m)
	}
	assertHelpContains(t, m, "message <cid> 602")
	m = runCLIObject(t, home, "message", "g1", "601", "--data", dataDir)
	if strField(t, m, "text") != longBody {
		t.Fatalf("multiline detail text = %q", strField(t, m, "text"))
	}
	assertHelpContains(t, m, "message g1 601 --body-only")
	out, stderr, code := runCLI(t, home, "message", "g1", "601", "--data", dataDir, "--body-only")
	if code != 0 || stderr != "" || out != longBody+"\n" {
		t.Fatalf("body-only exit=%d stderr=%s out=%q", code, stderr, out)
	}
	if m, _ := runCLIError(t, home, 2, "message", "g1", "601", "--body-only", "--full", "--data", dataDir); strField(t, m, "code") != "VALIDATION_ERROR" {
		t.Fatalf("body-only with full = %v", m)
	}
	m = runCLIObject(t, home, "message", "603", "--data", dataDir, "--fields", "sender_id,content_type")
	if !hasKey(m, "sender_id") || !hasKey(m, "content_type") {
		t.Fatalf("single-arg message fields = %v", m)
	}
	if m, _ := runCLIError(t, home, 2, "message", "603", "--data", dataDir, "--fields", "bogus"); strField(t, m, "code") != "VALIDATION_ERROR" {
		t.Fatalf("message invalid fields = %v", m)
	}

	m = runCLIObject(t, home, "contacts", "张三", "王五", "--data", dataDir, "--fields", "alias")
	if numField(t, m, "count") != 2 {
		t.Fatalf("contacts multi query = %v", m)
	}
	m = runCLIObject(t, home, "contacts", "老张", "不存在的人", "--data", dataDir)
	if numField(t, m, "count") != 1 {
		t.Fatalf("contacts multi query partial = %v", m)
	}
}

func TestCLISQLGuidance(t *testing.T) {
	home, dataDir := setupPhase2(t)
	m, _ := runCLIError(t, home, 2, "sql", "PRAGMA table_info(messages)", "--data", dataDir)
	assertError(t, m, "VALIDATION_ERROR", "")
	assertHelpContains(t, m, "schema <table>")
	for _, col := range []string{"at", "sender", "content"} {
		m, _ = runCLIError(t, home, 2, "sql", "SELECT "+col+" FROM messages LIMIT 1", "--data", dataDir)
		assertError(t, m, "VALIDATION_ERROR", "")
		h := strings.Join(helpList(t, m), " ")
		if !strings.Contains(h, "schema messages") || !strings.Contains(h, col+"→") {
			t.Fatalf("sql %s guidance = %v", col, m)
		}
	}
}
