package e2e_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

func TestCLIStateSaveFailureKeepsCurrentSnapshot(t *testing.T) {
	for _, mode := range []string{"write", "rename"} {
		t.Run(mode, func(t *testing.T) {
			home, dataDir := setupFeature(t)
			oldSnap := snapshotPath(t, dataDir)
			oldSnapBase := filepath.Base(oldSnap)
			oldSnapData, err := os.ReadFile(oldSnap)
			if err != nil {
				t.Fatal(err)
			}
			currentPath := filepath.Join(dataDir, "decrypted", "current")
			oldCurrent, err := os.ReadFile(currentPath)
			if err != nil {
				t.Fatal(err)
			}
			statePath := filepath.Join(dataDir, "sync_state.json")
			oldState, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "write" {
				if err := os.Mkdir(statePath+".tmp", 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(statePath+".tmp", nil, 0o600); err != nil {
					t.Fatal(err)
				}
				stop := make(chan struct{})
				go func() {
					defer close(stop)
					deadline := time.Now().Add(5 * time.Second)
					for time.Now().Before(deadline) {
						entries, err := os.ReadDir(filepath.Join(dataDir, "decrypted"))
						if err == nil {
							for _, e := range entries {
								name := e.Name()
								if name != oldSnapBase && strings.HasPrefix(name, "dingtalk_") && strings.HasSuffix(name, ".db") {
									if os.Chmod(dataDir, 0o555) == nil {
										return
									}
								}
							}
						}
						time.Sleep(50 * time.Microsecond)
					}
				}()
				t.Cleanup(func() {
					<-stop
					_ = os.Chmod(dataDir, 0o755)
				})
			}

			m, _ := runCLIError(t, home, 1, "sync", "--force", "--data", dataDir)
			assertError(t, m, "RUNTIME_ERROR", "")

			if mode == "rename" {
				tmpState, err := os.ReadFile(statePath + ".tmp")
				if err != nil {
					t.Fatalf("state temp missing after rename failure: %v", err)
				}
				var pending struct {
					Snapshot string `json:"snapshot"`
				}
				if err := json.Unmarshal(tmpState, &pending); err != nil {
					t.Fatalf("state temp not valid JSON: %v", err)
				}
				if pending.Snapshot == "" || pending.Snapshot == oldSnapBase {
					t.Fatalf("state temp snapshot = %q, want freshly built snapshot (old %s)", pending.Snapshot, oldSnapBase)
				}
			}

			gotCurrent, err := os.ReadFile(currentPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotCurrent) != string(oldCurrent) {
				t.Fatalf("current changed after state failure: %s -> %s", oldCurrent, gotCurrent)
			}
			gotSnapData, err := os.ReadFile(oldSnap)
			if err != nil {
				t.Fatalf("old snapshot removed after state failure: %v", err)
			}
			if string(gotSnapData) != string(oldSnapData) {
				t.Fatalf("old snapshot modified after state failure")
			}
			snaps, err := filepath.Glob(filepath.Join(dataDir, "decrypted", "dingtalk_*.db"))
			if err != nil {
				t.Fatal(err)
			}
			if len(snaps) != 1 || snaps[0] != oldSnap {
				t.Fatalf("snapshots after state failure = %v, want [%s]", snaps, oldSnap)
			}
			gotState, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotState) != string(oldState) {
				t.Fatalf("state changed after state save failure")
			}
		})
	}
}

func TestCLICandidateSelectionRefreshesAtRead(t *testing.T) {
	home, dataDir := setupFeature(t)
	mediaDir := t.TempDir()
	orig := filepath.Join(mediaDir, "original.png")
	thumb := filepath.Join(mediaDir, "thumb.png")
	primary := filepath.Join(mediaDir, "primary.pdf")
	fallback := filepath.Join(mediaDir, "fallback.pdf")
	if err := os.WriteFile(thumb, []byte(strings.Repeat("t", 1024)), 0o644); err != nil {
		t.Fatal(err)
	}
	now := fixtureMS(1000000)
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			420, "g1", "77777777", now+420000, `{"text":"候选图关键词 [图片]"}`)
		execSQL(t, db, `INSERT INTO im_image_info VALUES (?, 'g1', 420, ?, ?, 2)`,
			421, "https://example.com/orig.png", orig)
		execSQL(t, db, `INSERT INTO im_image_info VALUES (?, 'g1', 420, ?, ?, 1)`,
			422, "https://example.com/orig.png_360x360q90.jpg_.webp", thumb)
		content := `{"attachments":[{"type":501,"extension":{"f_name":"候选附件.pdf","f_size":4096,"f_type":"pdf","path":` +
			quoteJSON(primary) + `},"filepath":` + quoteJSON(fallback) + `}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 501, ?, 0, '', '', 0, '')`,
			421, "g1", "77777777", now+421000, content)
	})

	messageImages := func() map[string]any {
		t.Helper()
		m := runCLIObject(t, home, "message", "g1", "420", "--data", dataDir, "--fields", "images")
		images := asObjects(t, fieldOf(t, m, "images"))
		if len(images) != 1 {
			t.Fatalf("message 420 images = %v", images)
		}
		return m
	}
	messagesText := func(mid int64) string {
		t.Helper()
		m := runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--limit", "100", "--fields", "text")
		return strField(t, findMessageRow(t, m, mid), "text")
	}
	searchRow := func(term string, fields string) map[string]any {
		t.Helper()
		m := runCLIObject(t, home, "search", term, "--data", dataDir, "--fields", fields)
		rows := asObjects(t, fieldOf(t, m, "messages"))
		if len(rows) != 1 {
			t.Fatalf("search %q rows = %v", term, rows)
		}
		return rows[0]
	}
	unreadText := func(mid int64) string {
		t.Helper()
		m := runCLIObject(t, home, "unread", "--data", dataDir, "--max-messages", "10")
		for _, row := range asObjects(t, fieldOf(t, m, "conversations")) {
			if strField(t, row, "cid") != "g1" {
				continue
			}
			for _, msg := range asObjects(t, fieldOf(t, row, "messages")) {
				if numField(t, msg, "mid") == mid {
					return strField(t, msg, "text")
				}
			}
		}
		t.Fatalf("unread missing message %d: %v", mid, m)
		return ""
	}

	m := messageImages()
	img := asObjects(t, fieldOf(t, m, "images"))[0]
	if strField(t, m, "text") != "候选图关键词 [图片(缩略图): "+thumb+"]" ||
		strField(t, img, "local_path") != thumb || boolField(t, img, "is_original") || !boolField(t, img, "cached") {
		t.Fatalf("initial image candidate = text:%q images:%v", strField(t, m, "text"), m["images"])
	}
	m = runCLIObject(t, home, "message", "g1", "421", "--data", dataDir)
	if !strings.Contains(strField(t, m, "text"), "(未下载)") {
		t.Fatalf("initial attachment text = %q", strField(t, m, "text"))
	}

	if err := os.WriteFile(orig, []byte(strings.Repeat("o", 2048)), 0o644); err != nil {
		t.Fatal(err)
	}
	m = messageImages()
	img = asObjects(t, fieldOf(t, m, "images"))[0]
	if strField(t, m, "text") != "候选图关键词 [图片(原图): "+orig+"]" ||
		strField(t, img, "local_path") != orig || !boolField(t, img, "is_original") || !boolField(t, img, "cached") {
		t.Fatalf("original image candidate = text:%q images:%v", strField(t, m, "text"), m["images"])
	}
	if got := messagesText(420); !strings.Contains(got, orig) {
		t.Fatalf("messages image candidate = %q", got)
	}
	if row := searchRow("候选图关键词", "text,images"); !strings.Contains(strField(t, row, "text"), orig) || !strings.Contains(strField(t, row, "images"), orig) {
		t.Fatalf("search image candidate = %v", row)
	}
	if got := unreadText(420); !strings.Contains(got, orig) {
		t.Fatalf("unread image candidate = %q", got)
	}

	if err := os.WriteFile(fallback, []byte(strings.Repeat("f", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	m = runCLIObject(t, home, "message", "g1", "421", "--data", dataDir, "--fields", "attachments")
	atts := asObjects(t, fieldOf(t, m, "attachments"))
	if strField(t, m, "text") != "[文件: 候选附件.pdf (4KB) "+fallback+"]" ||
		strField(t, atts[0], "local_path") != fallback || !boolField(t, atts[0], "local_available") {
		t.Fatalf("fallback attachment candidate = text:%q att:%v", strField(t, m, "text"), atts[0])
	}
	if got := messagesText(421); !strings.Contains(got, fallback) {
		t.Fatalf("messages attachment candidate = %q", got)
	}
	if row := searchRow("候选附件", "attachments"); !strings.Contains(strField(t, row, "attachments"), fallback) {
		t.Fatalf("search attachment candidate = %v", row)
	}
	if got := unreadText(421); !strings.Contains(got, fallback) {
		t.Fatalf("unread attachment candidate = %q", got)
	}

	if err := os.WriteFile(primary, []byte(strings.Repeat("p", 120)), 0o644); err != nil {
		t.Fatal(err)
	}
	m = runCLIObject(t, home, "message", "g1", "421", "--data", dataDir)
	if !strings.Contains(strField(t, m, "text"), primary) || strings.Contains(strField(t, m, "text"), fallback) {
		t.Fatalf("primary attachment candidate = %q", strField(t, m, "text"))
	}

	if err := os.Remove(orig); err != nil {
		t.Fatal(err)
	}
	m = messageImages()
	if got := strField(t, m, "text"); !strings.Contains(got, "[图片(缩略图): "+thumb+"]") || strings.Contains(got, orig) {
		t.Fatalf("fallback to thumbnail = %q", got)
	}
	if err := os.Remove(thumb); err != nil {
		t.Fatal(err)
	}
	m = messageImages()
	if got := strField(t, m, "text"); !strings.Contains(got, "[图片(未缓存)]") || strings.Contains(got, thumb) {
		t.Fatalf("cleared image candidates = %q", got)
	}
	for _, p := range []string{primary, fallback} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	m = runCLIObject(t, home, "message", "g1", "421", "--data", dataDir, "--fields", "attachments")
	atts = asObjects(t, fieldOf(t, m, "attachments"))
	if !strings.Contains(strField(t, m, "text"), "(未下载)") || boolField(t, atts[0], "local_available") {
		t.Fatalf("cleared attachment candidates = text:%q att:%v", strField(t, m, "text"), atts[0])
	}
}

func TestCLIAttachmentCandidateMergesColumnAndContent(t *testing.T) {
	home, dataDir := setupFeature(t)
	mediaDir := t.TempDir()
	local := filepath.Join(mediaDir, "dual.pdf")
	now := fixtureMS(1000000)
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		content := `{"attachments":[{"type":501,"url":"https://example.com/dual.pdf","extension":{"f_name":"双表示.pdf","f_size":2048,"f_type":"pdf","path":` +
			quoteJSON(local) + `}}]}`
		raw := `[{"type":501,"url":"https://example.com/dual.pdf","size":2048,"extension":{"f_name":"双表示.pdf","f_size":2048,"f_type":"pdf","markdown":"双表示附件关键词"}}]`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 501, ?, 0, '', ?, 0, '')`,
			422, "g1", "77777777", now+422000, content, raw)
	})

	messageText := func() string {
		t.Helper()
		m := runCLIObject(t, home, "message", "g1", "422", "--data", dataDir)
		return strField(t, m, "text")
	}
	messagesText := func() string {
		t.Helper()
		m := runCLIObject(t, home, "messages", "g1", "--data", dataDir, "--limit", "100", "--fields", "text")
		return strField(t, findMessageRow(t, m, 422), "text")
	}
	searchAttachment := func() string {
		t.Helper()
		m := runCLIObject(t, home, "search", "双表示附件关键词", "--data", dataDir, "--fields", "attachments")
		rows := asObjects(t, fieldOf(t, m, "messages"))
		if len(rows) != 1 {
			t.Fatalf("search rows = %v", rows)
		}
		return strField(t, rows[0], "attachments")
	}
	unreadText := func() string {
		t.Helper()
		m := runCLIObject(t, home, "unread", "--data", dataDir, "--max-messages", "10")
		for _, row := range asObjects(t, fieldOf(t, m, "conversations")) {
			if strField(t, row, "cid") != "g1" {
				continue
			}
			for _, msg := range asObjects(t, fieldOf(t, row, "messages")) {
				if numField(t, msg, "mid") == 422 {
					return strField(t, msg, "text")
				}
			}
		}
		t.Fatalf("unread missing message 422: %v", m)
		return ""
	}

	if got := messageText(); !strings.Contains(got, "(未下载)") || strings.Contains(got, local) {
		t.Fatalf("initial dual attachment text = %q", got)
	}
	if err := os.WriteFile(local, []byte(strings.Repeat("d", 64)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := messageText(); !strings.Contains(got, local) {
		t.Fatalf("message dual attachment text = %q", got)
	}
	if got := messagesText(); !strings.Contains(got, local) {
		t.Fatalf("messages dual attachment text = %q", got)
	}
	if got := searchAttachment(); !strings.Contains(got, local) {
		t.Fatalf("search dual attachment = %q", got)
	}
	if got := unreadText(); !strings.Contains(got, local) {
		t.Fatalf("unread dual attachment text = %q", got)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if got := messageText(); !strings.Contains(got, "(未下载)") || strings.Contains(got, local) {
		t.Fatalf("cleared dual attachment text = %q", got)
	}
}

func TestCLIContactsExcludeHistoricalSenders(t *testing.T) {
	home, dataDir := setupFeature(t)
	m := runCLIObject(t, home, "contacts", "王五", "--data", dataDir, "--fields", "groups")
	rows := asObjects(t, fieldOf(t, m, "contacts"))
	if len(rows) != 1 {
		t.Fatalf("contacts 王五 = %v", m)
	}
	row := rows[0]
	if numField(t, row, "groups_count") != 2 {
		t.Fatalf("historical group counted in contacts: %v", row)
	}
	groups := strField(t, row, "groups")
	if !strings.Contains(groups, "项目群(g1)") || !strings.Contains(groups, "项目二(g2)") || strings.Contains(groups, "普通群(g3)") {
		t.Fatalf("contact groups = %q", groups)
	}
	m = runCLIObject(t, home, "members", "g3", "--data", dataDir)
	members := asObjects(t, fieldOf(t, m, "members"))
	if numField(t, m, "count") != 1 || len(members) != 1 || numField(t, members[0], "uid") != 66666666 || numField(t, members[0], "messages") != 1 {
		t.Fatalf("historical speaker members = %v", m)
	}
}

func TestCLILatestMessageExcludesRecalled(t *testing.T) {
	home, dataDir := setupFeature(t)
	visibleAt := time.Now().UnixMilli() + 24*3600*1000
	recalledAt := visibleAt + 3600*1000
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			499, "g1", "77777777", visibleAt, `{"text":"最新可见消息"}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 1, '', '', 0, '')`,
			500, "g1", "77777777", recalledAt, `{"text":"最新但已撤回"}`)
	})
	wantMS := visibleAt
	wantAt := time.UnixMilli(visibleAt).Format("2006-01-02 15:04:05")
	status := runCLIObject(t, home, "status", "--data", dataDir, "--fields", "latest_message_time,latest_message_at")
	if numField(t, status, "latest_message_time") != wantMS || strField(t, status, "latest_message_at") != wantAt {
		t.Fatalf("status latest = %v, want %d/%q", status, wantMS, wantAt)
	}

	snap := snapshotPath(t, dataDir)
	db, err := sqlitex.Open(snap, "mode=ro&immutable=1")
	if err != nil {
		t.Fatal(err)
	}
	var metaLatest string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'latest_message_ms'`).Scan(&metaLatest); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	if metaLatest != strconv.FormatInt(wantMS, 10) {
		t.Fatalf("meta.latest_message_ms = %q, want %d", metaLatest, wantMS)
	}

	unchanged := runCLIObject(t, home, "sync", "--data", dataDir)
	if strField(t, unchanged, "status") != "unchanged" || strField(t, unchanged, "latest_message_at") != wantAt {
		t.Fatalf("unchanged sync latest = %v, want %q", unchanged, wantAt)
	}
	freshDir := filepath.Join(t.TempDir(), "fresh")
	synced := runCLIObject(t, home, "sync", "--data", freshDir)
	if strField(t, synced, "latest_message_at") != wantAt {
		t.Fatalf("fresh sync latest = %v, want %q", synced, wantAt)
	}
}

func TestCLISyncRebuildsSnapshotMissingProjectionVersion(t *testing.T) {
	home, dataDir := setupFeature(t)
	oldSnap := snapshotPath(t, dataDir)
	db, err := sqlitex.Open(oldSnap, "mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, db, `DELETE FROM meta WHERE key = 'projection_version'`)
	execSQL(t, db, `UPDATE meta SET value = '1' WHERE key = 'latest_message_ms'`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	m := runCLIObject(t, home, "sync", "--data", dataDir)
	if strField(t, m, "status") != "synced" || boolField(t, m, "skipped") {
		t.Fatalf("ordinary sync after old projection = %v, want rebuild", m)
	}
	newSnap := snapshotPath(t, dataDir)
	if newSnap == oldSnap {
		t.Fatalf("snapshot path did not change after rebuild: %s", newSnap)
	}
	if _, err := os.Stat(oldSnap); !os.IsNotExist(err) {
		t.Fatalf("old snapshot survived rebuild: %v", err)
	}
	db, err = sqlitex.Open(newSnap, "mode=ro&immutable=1")
	if err != nil {
		t.Fatal(err)
	}
	var projection, latest, maxVisible string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'projection_version'`).Scan(&projection); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'latest_message_ms'`).Scan(&latest); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT CAST(MAX(created_at) AS TEXT) FROM messages WHERE is_recalled = 0`).Scan(&maxVisible); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	if projection != "2" {
		t.Fatalf("meta.projection_version = %q, want 2", projection)
	}
	if latest != maxVisible || latest == "1" {
		t.Fatalf("meta.latest_message_ms = %q, want %s", latest, maxVisible)
	}
	maxMS, err := strconv.ParseInt(maxVisible, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if got := strField(t, m, "latest_message_at"); got != time.UnixMilli(maxMS).Format("2006-01-02 15:04:05") {
		t.Fatalf("sync latest_message_at = %q, want %s", got, maxVisible)
	}
}
