package e2e_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

func TestCLIWriterLeaseBusyAndCrashRelease(t *testing.T) {
	home, dataDir := setupFeature(t)
	lockPath := filepath.Join(dataDir, "writer.lock.sqlite")
	db, err := sqlitex.Open(lockPath, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"PRAGMA busy_timeout=0", "PRAGMA journal_mode=MEMORY", "BEGIN IMMEDIATE"} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	start := time.Now()
	m, _ := runCLIError(t, home, 1, "sync", "--force", "--data", dataDir)
	elapsed := time.Since(start)
	assertError(t, m, "SYNC_BUSY", "另一个同步")
	if elapsed < 2500*time.Millisecond {
		t.Fatalf("sync busy returned too early: %v", elapsed)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	m = runCLIObject(t, home, "sync", "--force", "--data", dataDir)
	if strField(t, m, "status") != "synced" {
		t.Fatalf("sync after lock release = %v", m)
	}
}

func TestCLITimeRangeValidation(t *testing.T) {
	home, dataDir := setupFeature(t)
	for _, args := range [][]string{
		{"messages", "--from", "2026-12-17", "--to", "2026-12-16", "--data", dataDir},
		{"search", "部署", "--from", "2026-12-17", "--to", "2026-12-16", "--data", dataDir},
	} {
		m, _ := runCLIError(t, home, 2, args...)
		assertError(t, m, "VALIDATION_ERROR", "不能晚于")
	}
}

func TestCLISearchSnippetCentering(t *testing.T) {
	home, dataDir := setupFeature(t)
	center := strings.Repeat("甲", 200) + "中心关键词" + strings.Repeat("乙", 200)
	tail := strings.Repeat("丙", 400) + "尾部关键词"
	now := time.Now().UnixMilli()
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			210, "g1", "77777777", now+210000, `{"text":`+quoteJSON(center)+`}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			211, "g1", "77777777", now+211000, `{"text":`+quoteJSON(tail)+`}`)
	})
	findSearchRow := func(m map[string]any, mid int64) map[string]any {
		t.Helper()
		for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
			if numField(t, row, "mid") == mid {
				return row
			}
		}
		t.Fatalf("search row %d missing: %v", mid, m)
		return nil
	}
	m := runCLIObject(t, home, "search", "中心关键词", "--data", dataDir)
	row := findSearchRow(m, 210)
	text := strField(t, row, "text")
	if !strings.Contains(text, "中心关键词") || !strings.HasPrefix(text, "...") || !strings.HasSuffix(text, "... (已截断，共 405 字)") {
		t.Fatalf("centered snippet = %q", text)
	}
	core := strings.TrimSuffix(strings.TrimPrefix(text, "..."), "... (已截断，共 405 字)")
	if len([]rune(core)) != 300 {
		t.Fatalf("centered snippet core runes = %d, text=%q", len([]rune(core)), text)
	}

	m = runCLIObject(t, home, "search", "中心关键词", "--data", dataDir, "--snippet-chars", "50")
	row = findSearchRow(m, 210)
	text = strField(t, row, "text")
	if !strings.Contains(text, "中心关键词") || !strings.HasPrefix(text, "...") || !strings.HasSuffix(text, "... (已截断，共 405 字)") {
		t.Fatalf("custom snippet = %q", text)
	}
	core = strings.TrimSuffix(strings.TrimPrefix(text, "..."), "... (已截断，共 405 字)")
	if len([]rune(core)) != 50 {
		t.Fatalf("custom snippet core runes = %d, text=%q", len([]rune(core)), text)
	}

	m = runCLIObject(t, home, "search", "尾部关键词", "--data", dataDir)
	row = findSearchRow(m, 211)
	text = strField(t, row, "text")
	if !strings.Contains(text, "尾部关键词") || !strings.HasPrefix(text, "...") || !strings.HasSuffix(text, " (已截断，共 405 字)") {
		t.Fatalf("tail snippet = %q", text)
	}

	for _, n := range []string{"0", "2001", "-1"} {
		m, _ := runCLIError(t, home, 2, "search", "中心关键词", "--data", dataDir, "--snippet-chars", n)
		assertError(t, m, "VALIDATION_ERROR", "--snippet-chars")
	}

	m = runCLIObject(t, home, "search", "中心关键词", "--data", dataDir, "--full")
	if got := strField(t, findSearchRow(m, 210), "text"); got != center {
		t.Fatalf("snippet --full text = %q", got)
	}
}

func TestCLIAroundAnchorRetentionWithNoBots(t *testing.T) {
	home, dataDir := setupFeature(t)
	now := time.Now().UnixMilli() + 600000
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		insert := func(mid int64, sender string, offset int64, recall int) {
			execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, ?, '', '', 0, '')`,
				mid, "g1", sender, now+offset, `{"text":"上下文"}`, recall)
		}
		insert(900, "77777777", 0, 0)
		insert(901, "88888888", 1000, 0)
		insert(902, "88888888", 2000, 0)
		insert(903, "77777777", 3000, 0)
		insert(904, "77777777", 4000, 1)
	})
	m := runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--around", "901", "--context", "1", "--no-bots")
	rows := asObjects(t, fieldOf(t, m, "messages"))
	if numField(t, m, "count") != 3 || len(rows) != 3 || numField(t, rows[0], "mid") != 900 || numField(t, rows[1], "mid") != 901 || numField(t, rows[2], "mid") != 903 {
		t.Fatalf("around anchor with no-bots = %v", m)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--around", "901", "--context", "1")
	rows = asObjects(t, fieldOf(t, m, "messages"))
	if numField(t, m, "count") != 3 || numField(t, rows[1], "mid") != 901 || numField(t, rows[2], "mid") != 902 {
		t.Fatalf("around anchor without no-bots = %v", m)
	}
	m, _ = runCLIError(t, home, 1, "messages", "g1", "--data", dataDir, "--around", "904", "--context", "1")
	assertError(t, m, "NOT_FOUND", "未找到")
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--around", "904", "--context", "1", "--include-recalled", "--no-bots")
	rows = asObjects(t, fieldOf(t, m, "messages"))
	if numField(t, m, "count") != 2 || numField(t, rows[0], "mid") != 903 || numField(t, rows[1], "mid") != 904 {
		t.Fatalf("around recalled anchor = %v", m)
	}
}

func TestCLILegacySnapshotPrompt(t *testing.T) {
	home := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")
	dec := filepath.Join(dataDir, "decrypted")
	if err := os.MkdirAll(dec, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitex.Open(filepath.Join(dec, "dingtalk_1.db"), "mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, db, `CREATE TABLE tbconversation (cid TEXT)`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dec, "current"), []byte(`{"snapshot":"dingtalk_1.db","uid":"`+testUID+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _ := runCLIError(t, home, 1, "status", "--data", dataDir)
	assertError(t, m, "RUNTIME_ERROR", "旧格式快照")
	if !strings.Contains(strField(t, m, "error"), "sync") {
		t.Fatalf("legacy prompt does not require sync: %v", m)
	}
}

func TestCLINormalizedSnapshotSchema(t *testing.T) {
	_, dataDir := setupFeature(t)
	path := snapshotPath(t, dataDir)
	db, err := sqlitex.Open(path, "mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	wantTables := []string{"conversations", "group_members", "message_links", "message_mentions", "messages", "meta", "users"}
	if strings.Join(tables, ",") != strings.Join(wantTables, ",") {
		t.Fatalf("snapshot tables = %v, want %v", tables, wantTables)
	}
	rows, err = db.Query(`SELECT name FROM sqlite_master WHERE type='index' AND name LIKE 'idx_%'`)
	if err != nil {
		t.Fatal(err)
	}
	var indexes []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		indexes = append(indexes, name)
	}
	rows.Close()
	sort.Strings(indexes)
	wantIndexes := []string{"idx_gm_uid", "idx_msg_conv_time", "idx_msg_quote", "idx_msg_time"}
	if strings.Join(indexes, ",") != strings.Join(wantIndexes, ",") {
		t.Fatalf("snapshot indexes = %v, want %v", indexes, wantIndexes)
	}
	meta := map[string]string{}
	rows, err = db.Query(`SELECT key, value FROM meta`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		meta[k] = v
	}
	rows.Close()
	for _, key := range []string{"schema_version", "uid", "source_fingerprint", "source_dir", "synced_at_ms", "latest_message_ms"} {
		if meta[key] == "" {
			t.Fatalf("meta.%s missing: %v", key, meta)
		}
	}
	if meta["schema_version"] != "1" || meta["uid"] != testUID {
		t.Fatalf("meta = %v", meta)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM messages`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("messages count = %d err=%v", n, err)
	}
}

func quoteJSON(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`), "\n", `\n`) + `"`
}

func TestCLISnippetFallbackAndMarkerBoundaries(t *testing.T) {
	home, dataDir := setupFeature(t)
	now := time.Now().UnixMilli() + 900000
	body := strings.Repeat("甲", 200)
	desc := "附件命中词"
	longKeyword := "超长关键词测试"
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		content := `{"text":` + quoteJSON(body) + `,"attachments":[{"type":501,"extension":{"f_name":"a.pdf","desc":` + quoteJSON(desc) + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			400, "g1", "77777777", now+400000, content)
		body2 := strings.Repeat("前", 40) + longKeyword + strings.Repeat("后", 40)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			401, "g1", "77777777", now+401000, `{"text":`+quoteJSON(body2)+`}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', ?, 0, '')`,
			402, "g1", "77777777", now+402000, `{"text":`+quoteJSON("[文件]"+strings.Repeat("长", 20))+`}`,
			`[{"type":501,"extension":{"f_name":"f.pdf"}}]`)
		boundary := strings.Repeat("x", 299) + "[文件]" + strings.Repeat("y", 20)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', ?, 0, '')`,
			403, "g1", "77777777", now+403000, `{"text":`+quoteJSON(boundary)+`}`,
			`[{"type":501,"extension":{"f_name":"g.pdf"}}]`)
	})
	findRow := func(m map[string]any, mid int64) map[string]any {
		t.Helper()
		for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
			if numField(t, row, "mid") == mid {
				return row
			}
		}
		t.Fatalf("message %d missing: %v", mid, m)
		return nil
	}
	m := runCLIObject(t, home, "search", desc, "--data", dataDir, "--snippet-chars", "12")
	if got := strField(t, findRow(m, 400), "text"); !strings.Contains(got, desc) {
		t.Fatalf("attachment hit snippet = %q", got)
	}
	m = runCLIObject(t, home, "search", longKeyword, "--data", dataDir, "--snippet-chars", "10")
	if got := strField(t, findRow(m, 401), "text"); !strings.Contains(got, longKeyword) {
		t.Fatalf("long keyword snippet truncated = %q", got)
	}
	m = runCLIObject(t, home, "search", "[", "--data", dataDir, "--snippet-chars", "1", "--fields", "text")
	if row := findRow(m, 402); strField(t, row, "text") == "" {
		t.Fatalf("marker snippet empty: %v", row)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--limit", "100", "--fields", "text")
	row := findRow(m, 403)
	if got := strField(t, row, "text"); !strings.HasPrefix(got, strings.Repeat("x", 299)) {
		t.Fatalf("truncated marker boundary = %q", got)
	}
}

func TestCLILocalFileStateRefreshesWithoutResync(t *testing.T) {
	home, dataDir := setupFeature(t)
	mediaDir := t.TempDir()
	laterPDF := filepath.Join(mediaDir, "later.pdf")
	laterImg := filepath.Join(mediaDir, "later.png")
	existingImg := filepath.Join(mediaDir, "existing.png")
	if err := os.WriteFile(existingImg, []byte(strings.Repeat("x", 2048)), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli() + 950000
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		content := `{"attachments":[{"type":501,"extension":{"f_name":"later.pdf","f_size":123,"path":` + quoteJSON(laterPDF) + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 501, ?, 0, '', '', 0, '')`,
			410, "g1", "77777777", now+410000, content)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			411, "g1", "77777777", now+411000, `{"text":""}`)
		execSQL(t, db, `INSERT INTO im_image_info VALUES (?, 'g1', 411, ?, ?, 2)`,
			91, "https://example.com/existing.png", existingImg)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			412, "g1", "77777777", now+412000, `{"text":""}`)
		execSQL(t, db, `INSERT INTO im_image_info VALUES (?, 'g1', 412, ?, ?, 2)`,
			92, "https://example.com/later.png", laterImg)
	})

	m := runCLIObject(t, home, "message", "g1", "410", "--data", dataDir)
	if got := strField(t, m, "text"); !strings.Contains(got, "(未下载)") {
		t.Fatalf("missing attachment text = %q", got)
	}
	if err := os.WriteFile(laterPDF, []byte(strings.Repeat("x", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	m = runCLIObject(t, home, "message", "g1", "410", "--data", dataDir)
	if got := strField(t, m, "text"); !strings.Contains(got, laterPDF) || strings.Contains(got, "(未下载)") {
		t.Fatalf("downloaded attachment text = %q", got)
	}
	if err := os.Remove(laterPDF); err != nil {
		t.Fatal(err)
	}
	m = runCLIObject(t, home, "message", "g1", "410", "--data", dataDir)
	if got := strField(t, m, "text"); !strings.Contains(got, "(未下载)") {
		t.Fatalf("removed attachment text = %q", got)
	}

	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--limit", "100", "--fields", "text")
	if got := strField(t, findMessageRow(t, m, 411), "text"); !strings.Contains(got, existingImg) {
		t.Fatalf("cached image text = %q", got)
	}
	if err := os.Remove(existingImg); err != nil {
		t.Fatal(err)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--limit", "100", "--fields", "text")
	if got := strField(t, findMessageRow(t, m, 411), "text"); !strings.Contains(got, "[图片(未缓存)]") || strings.Contains(got, existingImg) {
		t.Fatalf("removed image text = %q", got)
	}
	if got := strField(t, findMessageRow(t, m, 412), "text"); !strings.Contains(got, "[图片(未缓存)]") {
		t.Fatalf("missing image text = %q", got)
	}
	if err := os.WriteFile(laterImg, []byte(strings.Repeat("x", 2048)), 0o644); err != nil {
		t.Fatal(err)
	}
	m = runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--limit", "100", "--fields", "text")
	if got := strField(t, findMessageRow(t, m, 412), "text"); !strings.Contains(got, laterImg) {
		t.Fatalf("downloaded image text = %q", got)
	}
}

func findMessageRow(t *testing.T, m map[string]any, mid int64) map[string]any {
	t.Helper()
	for _, row := range asObjects(t, fieldOf(t, m, "messages")) {
		if numField(t, row, "mid") == mid {
			return row
		}
	}
	t.Fatalf("message %d missing: %v", mid, m)
	return nil
}
