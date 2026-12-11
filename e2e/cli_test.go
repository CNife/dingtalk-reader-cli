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
	"sort"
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
	cmd := exec.Command(binPath, args...)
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
			ID           int64  `json:"id"`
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
			ID                int64  `json:"id"`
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
	if code != 2 || !strings.Contains(stderr, "日期") {
		t.Fatalf("bad date exit=%d stderr=%s", code, stderr)
	}

	_, stderr, code = runCLI(t, home, "search", "WAL", "--data", dataDir, "--from", "开")
	if code != 2 || !strings.Contains(stderr, "日期") {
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

	for _, args := range [][]string{
		{"conversations", "--data", dataDir, "--version"},
		{"sync", "--data", dataDir, "--version"},
		{"messages", "g1", "--data", dataDir, "--version"},
		{"search", "q", "--data", dataDir, "--version"},
	} {
		stdout, stderr, code := runCLI(t, home, args...)
		if code != 0 || strings.TrimSpace(stdout) != "0.1.0" {
			t.Fatalf("%v exit=%d out=%q stderr=%s", args, code, stdout, stderr)
		}
	}

	_, stderr, code := runCLI(t, home, "messages", "g1", "--data", dataDir, "--uid", "11111111")
	if code != 1 || !strings.Contains(stderr, "UID") {
		t.Fatalf("mismatched uid exit=%d stderr=%s", code, stderr)
	}
}

func TestCLIUsage(t *testing.T) {
	home := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")

	_, stderr, code := runCLI(t, home, "messages", "--data", dataDir)
	if code != 2 || !strings.Contains(stderr, "cid") {
		t.Fatalf("missing cid exit=%d stderr=%s", code, stderr)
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
