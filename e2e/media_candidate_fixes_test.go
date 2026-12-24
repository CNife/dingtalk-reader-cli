package e2e_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCLIAttachmentCandidateAvoidsMispairedContent(t *testing.T) {
	home, dataDir := setupFeature(t)
	mediaDir := t.TempDir()
	onlyB := filepath.Join(mediaDir, "only-b.pdf")
	rightDup := filepath.Join(mediaDir, "right-dup.pdf")
	wrongDup := filepath.Join(mediaDir, "wrong-dup.pdf")
	now := time.Now().UnixMilli() + 1000000
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		contentB := `{"attachments":[{"type":501,"url":"https://example.com/b.pdf","extension":{"f_name":"B.pdf","f_size":2048,"f_type":"pdf","path":` +
			quoteJSON(onlyB) + `}}]}`
		rawAB := `[{"type":501,"url":"https://example.com/a.pdf","extension":{"f_name":"A.pdf","f_size":1024,"f_type":"pdf"}},` +
			`{"type":501,"url":"https://example.com/b.pdf","extension":{"f_name":"B.pdf","f_size":2048,"f_type":"pdf"}}]`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 501, ?, 0, '', ?, 0, '')`,
			423, "g1", "77777777", now+423000, contentB, rawAB)
		contentDup := `{"attachments":[{"type":501,"url":"https://example.com/other.pdf","extension":{"f_name":"同名.pdf","f_size":1024,"f_type":"pdf","path":` +
			quoteJSON(wrongDup) + `}},{"type":501,"url":"https://example.com/target.pdf","extension":{"f_name":"同名.pdf","f_size":1024,"f_type":"pdf","path":` +
			quoteJSON(rightDup) + `}}]}`
		rawDup := `[{"type":501,"url":"https://example.com/target.pdf","extension":{"f_name":"同名.pdf","f_size":1024,"f_type":"pdf"}}]`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 501, ?, 0, '', ?, 0, '')`,
			424, "g1", "77777777", now+424000, contentDup, rawDup)
	})
	for _, p := range []string{onlyB, rightDup} {
		if err := os.WriteFile(p, []byte(strings.Repeat("x", 1024)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	attachments := func(mid int64) []map[string]any {
		t.Helper()
		m := runCLIObject(t, home, "message", "g1", strconv.FormatInt(mid, 10), "--data", dataDir, "--fields", "attachments")
		return asObjects(t, fieldOf(t, m, "attachments"))
	}
	findAttachment := func(rows []map[string]any, name string) map[string]any {
		t.Helper()
		for _, row := range rows {
			if strField(t, row, "filename") == name {
				return row
			}
		}
		t.Fatalf("attachment %q missing: %v", name, rows)
		return nil
	}

	rows := attachments(423)
	if len(rows) != 2 {
		t.Fatalf("message 423 attachments = %v", rows)
	}
	a := findAttachment(rows, "A.pdf")
	b := findAttachment(rows, "B.pdf")
	if p, _ := a["local_path"].(string); boolField(t, a, "local_available") || p == onlyB {
		t.Fatalf("A.pdf got B.pdf candidates: %v", a)
	}
	if !boolField(t, b, "local_available") || strField(t, b, "local_path") != onlyB {
		t.Fatalf("B.pdf candidates = %v, want %s", b, onlyB)
	}

	rows = attachments(424)
	if len(rows) != 1 {
		t.Fatalf("message 424 attachments = %v", rows)
	}
	dup := rows[0]
	if !boolField(t, dup, "local_available") || strField(t, dup, "local_path") != rightDup {
		t.Fatalf("same-name attachment candidates = %v, want %s not %s", dup, rightDup, wrongDup)
	}
}

func TestCLIImageCandidateKeepsAllMatches(t *testing.T) {
	home, dataDir := setupFeature(t)
	mediaDir := t.TempDir()
	origEarly := filepath.Join(mediaDir, "orig-early.png")
	origLate := filepath.Join(mediaDir, "orig-late.png")
	thumbEarly := filepath.Join(mediaDir, "thumb-early.png")
	thumbLate := filepath.Join(mediaDir, "thumb-late.png")
	now := time.Now().UnixMilli() + 1000000
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			425, "g1", "77777777", now+425000, `{"text":"多候选图关键词 [图片]"}`)
		execSQL(t, db, `INSERT INTO im_image_info VALUES (?, 'g1', 425, ?, ?, 2)`,
			101, "https://example.com/multi.png", origEarly)
		execSQL(t, db, `INSERT INTO im_image_info VALUES (?, 'g1', 425, ?, ?, 2)`,
			102, "https://example.com/multi.png", origLate)
		execSQL(t, db, `INSERT INTO im_image_info VALUES (?, 'g1', 425, ?, ?, 1)`,
			103, "https://example.com/multi.png_360x360q90.jpg_.webp", thumbEarly)
		execSQL(t, db, `INSERT INTO im_image_info VALUES (?, 'g1', 425, ?, ?, 1)`,
			104, "https://example.com/multi.png_720x720q90.jpg_.webp", thumbLate)
	})
	if err := os.WriteFile(thumbEarly, []byte(strings.Repeat("t", 1024)), 0o644); err != nil {
		t.Fatal(err)
	}

	assertImage := func(wantPath string, wantOrig bool) {
		t.Helper()
		m := runCLIObject(t, home, "message", "g1", "425", "--data", dataDir, "--fields", "images")
		img := asObjects(t, fieldOf(t, m, "images"))[0]
		if strField(t, img, "local_path") != wantPath || boolField(t, img, "is_original") != wantOrig || !boolField(t, img, "cached") {
			t.Fatalf("image candidate = %v, want path %s orig=%v", img, wantPath, wantOrig)
		}
		label := "缩略图"
		if wantOrig {
			label = "原图"
		}
		if !strings.Contains(strField(t, m, "text"), "[图片("+label+"): "+wantPath+"]") {
			t.Fatalf("image text = %q", strField(t, m, "text"))
		}
	}

	assertImage(thumbEarly, false)
	if err := os.WriteFile(origEarly, []byte(strings.Repeat("o", 2048)), 0o644); err != nil {
		t.Fatal(err)
	}
	assertImage(origEarly, true)
	if err := os.Remove(origEarly); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(thumbEarly); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumbLate, []byte(strings.Repeat("l", 1024)), 0o644); err != nil {
		t.Fatal(err)
	}
	assertImage(thumbLate, false)
	if err := os.Remove(thumbLate); err != nil {
		t.Fatal(err)
	}
	m := runCLIObject(t, home, "message", "g1", "425", "--data", dataDir)
	if !strings.Contains(strField(t, m, "text"), "[图片(未缓存)]") {
		t.Fatalf("cleared image text = %q", strField(t, m, "text"))
	}
}
