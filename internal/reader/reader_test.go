package reader

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

type fixture struct {
	path  string
	cids  map[string]string
	base  time.Time
	myUID string
}

func insert(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func buildFixture(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "snapshot.db")
	db, err := sqlitex.Open(path, "mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE tbconversation (cid TEXT, type INTEGER, title TEXT, memberCount INTEGER, createAt INTEGER,
			lastModify INTEGER, unreadCount INTEGER, top INTEGER, ownerId INTEGER, isNotification INTEGER,
			extension TEXT, status INTEGER)`,
		`CREATE TABLE tbuser_profile_v2 (uid INTEGER, nick TEXT, realName TEXT, userType INTEGER)`,
		`CREATE TABLE tbuser_group_nick (cid TEXT, uid INTEGER, groupNick TEXT)`,
		`CREATE TABLE tbmsg_000 (mid INTEGER, cid TEXT, senderId INTEGER, createdAt INTEGER, contentType INTEGER,
			content TEXT, recallStatus INTEGER, atIds TEXT, attachments TEXT, creatorType INTEGER)`,
		`CREATE TABLE tbmsg_001 (mid INTEGER, cid TEXT, senderId INTEGER, createdAt INTEGER, contentType INTEGER,
			content TEXT, recallStatus INTEGER, atIds TEXT, attachments TEXT, creatorType INTEGER)`,
		`CREATE TABLE im_image_info (primary_key INTEGER, cid TEXT, mid INTEGER, url TEXT, local_path TEXT, image_type INTEGER)`,
	} {
		insert(t, db, q)
	}

	myUID := "42424242"
	peer := "77777777"
	bot := "88888888"
	other := "99999999"
	single := myUID + ":" + peer
	botSingle := myUID + ":" + bot
	group := "g1"
	plain := "g2"
	base := time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 10, 0, 0, 0, time.Local)
	ms := func(offset int64) int64 { return base.UnixMilli() + offset*1000 }

	for _, u := range []struct {
		uid        string
		nick, real string
		userType   int
	}{
		{myUID, "我", "我本人", 0},
		{peer, "张三", "张三", 0},
		{bot, "机器人", "机器人", 2},
		{other, "李四", "李四", 0},
	} {
		insert(t, db, `INSERT INTO tbuser_profile_v2 VALUES (?, ?, ?, ?)`, u.uid, u.nick, u.real, u.userType)
	}
	insert(t, db, `INSERT INTO tbuser_group_nick VALUES (?, ?, ?)`, group, peer, "张三（项目）")

	conv := func(cid string, typ int, title string, members, last, unread, top int64, ext string, status int) {
		insert(t, db, `INSERT INTO tbconversation VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)`,
			cid, typ, title, members, ms(0), last, unread, top, ext, status)
	}
	conv(group, 2, "项目群", 5, ms(5000), 0, 1, `{"sceneGroupCode":"project"}`, 1)
	conv(single, 1, "", 2, ms(4000), 2, 0, "", 1)
	conv(botSingle, 1, "", 2, ms(3000), 0, 0, "", 1)
	conv(plain, 2, "普通群", 3, ms(2000), 0, 0, "", 1)
	conv("archived", 2, "已归档", 2, ms(1000), 0, 0, "", 0)

	msg := func(table string, mid, cid, sender string, created int64, ct int, content, at, atts string, recall, creator int) {
		insert(t, db, `INSERT INTO "`+table+`" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			mid, cid, sender, created, ct, content, recall, at, atts, creator)
	}

	original := filepath.Join(dir, "original.png")
	thumb := filepath.Join(dir, "thumb.png")
	cached := filepath.Join(dir, "报告.pdf")
	for p, size := range map[string]int{original: 2048, thumb: 1024, cached: 4096} {
		if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	msg("tbmsg_000", "1", single, peer, ms(0), 1, `{"text":"你好，世界"}`, "", "", 0, 0)
	msg("tbmsg_000", "2", single, myUID, ms(1000), 1, `{"text":"测试收到"}`, "", "", 0, 0)
	msg("tbmsg_000", "3", single, peer, ms(2000), 1, `{"text":"这条已撤回"}`, "", "", 1, 0)
	msg("tbmsg_000", "4", single, peer, ms(3000), 1, `{"text":"@42424242 测试请看一下"}`, `{"42424242":"我"}`, "", 0, 0)
	msg("tbmsg_000", "5", single, peer, ms(4000), 1, `{"text":"大家注意 @所有人"}`, "", "", 0, 0)

	msg("tbmsg_001", "6", group, peer, ms(5000), 2, `{"text":""}`, "", "", 0, 0)
	insert(t, db, `INSERT INTO im_image_info VALUES (1, ?, 6, ?, ?, 2)`, group, "https://example.com/a.png", original)
	insert(t, db, `INSERT INTO im_image_info VALUES (2, ?, 6, ?, ?, 1)`, group, "https://example.com/a.png_720x720q90.jpg_.webp", thumb)
	msg("tbmsg_001", "7", group, peer, ms(6000), 300,
		`{"attachments":[{"type":300,"extension":{"h_tl":"日志","b_tl":"张三的日报","b_content":"今天完成了编码","b_form":"[{\"k\":\"今日完成\",\"v\":\"编码\"}]","author":"张三","b_file_count":"2"}}]}`,
		"", "", 0, 0)
	msg("tbmsg_001", "8", group, peer, ms(7000), 501,
		`{"attachments":[{"type":501,"extension":{"f_name":"报告.pdf","f_size":20,"f_type":"pdf","path":"`+cached+`"}}]}`,
		"", `[{"type":501,"url":"https://example.com/f","size":20,"extension":{"f_name":"报告.pdf","f_size":20,"f_type":"pdf","path":"`+cached+`"}}]`, 0, 0)
	msg("tbmsg_001", "9", group, myUID, ms(8000), 1200,
		`{"attachments":[{"type":1200,"extension":{"markdown":"> ###### 标题\n正文内容\n---\n结束"}}]}`, "", "", 0, 0)
	msg("tbmsg_001", "10", group, peer, ms(9000), 3100,
		`{"attachments":[{"type":3100,"extension":{"desc":"被引用的话"}}]}`, "", "", 0, 0)
	msg("tbmsg_001", "11", group, peer, ms(10000), 1400,
		`{"attachments":[{"type":1400,"extension":{"markdown":"# 审批内容"}}]}`, "", "", 0, 0)
	msg("tbmsg_001", "12", plain, other, ms(11000), 1, `{"text":"普通群消息"}`, "", "", 0, 2)
	msg("tbmsg_001", "13", plain, other, ms(12000), 102, `{"text":"系统提示"}`, "", "", 0, 0)
	msg("tbmsg_001", "14", plain, other, ms(13000), 2900,
		`{"attachments":[{"type":2900,"extension":{"searchDesc":"卡片摘要"}}]}`, "", "", 0, 0)
	msg("tbmsg_001", "15", plain, other, ms(14000), 9999, `{"text":"未知类型"}`, "", "", 0, 0)
	msg("tbmsg_001", "16", plain, other, ms(15000), 1,
		`{"text":"附件回退","attachments":[{"type":501,"extension":{"markdown":"附件说明","desc":"附件描述"}}]}`, "", "", 0, 0)
	msg("tbmsg_001", "17", group, peer, ms(16000), 2, `{"text":""}`, "", "", 0, 0)
	insert(t, db, `INSERT INTO im_image_info VALUES (3, ?, 17, ?, ?, 1)`, group, "https://example.com/b.png_360x360q90.jpg_.webp", thumb)
	msg("tbmsg_001", "18", plain, other, ms(17000), 1, `{"text":"进度 100%完成"}`, "", "", 0, 0)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return fixture{path: path, cids: map[string]string{"single": single, "bot": botSingle, "group": group, "plain": plain}, base: base, myUID: myUID}
}

func openFixture(t *testing.T, f fixture) *Reader {
	t.Helper()
	r, err := Open(f.path, f.myUID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestConversations(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)

	total, convs, err := r.Conversations(ConvQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 || len(convs) != 4 {
		t.Fatalf("total=%d len=%d", total, len(convs))
	}
	if convs[0].CID != f.cids["group"] || !convs[0].IsTop || !convs[0].IsProject || convs[0].Title != "项目群" {
		t.Fatalf("first conversation = %+v", convs[0])
	}
	if convs[1].CID != f.cids["single"] || convs[1].Title != "张三" || convs[1].OtherUID != "77777777" || convs[1].UnreadCount != 2 {
		t.Fatalf("single conversation = %+v", convs[1])
	}
	if !convs[2].IsBot {
		t.Fatalf("bot conversation = %+v", convs[2])
	}
	if convs[3].Title != "普通群" || convs[3].MemberCount != 3 {
		t.Fatalf("plain conversation = %+v", convs[3])
	}

	total, convs, err = r.Conversations(ConvQuery{Type: "single", Limit: 50})
	if err != nil || total != 2 || len(convs) != 2 {
		t.Fatalf("type filter total=%d len=%d err=%v", total, len(convs), err)
	}

	total, convs, err = r.Conversations(ConvQuery{Keyword: "项目", Limit: 50})
	if err != nil || total != 1 || convs[0].CID != f.cids["group"] {
		t.Fatalf("keyword filter total=%d err=%v", total, err)
	}

	total, convs, err = r.Conversations(ConvQuery{UnreadOnly: true, Limit: 50})
	if err != nil || total != 1 || convs[0].CID != f.cids["single"] {
		t.Fatalf("unread filter total=%d err=%v", total, err)
	}

	total, convs, err = r.Conversations(ConvQuery{Limit: 1, Offset: 1})
	if err != nil || total != 4 || len(convs) != 1 || convs[0].CID != f.cids["single"] {
		t.Fatalf("paging total=%d convs=%+v err=%v", total, convs, err)
	}

	total, convs, err = r.Conversations(ConvQuery{Limit: 0, Offset: 99})
	if err != nil || total != 4 || len(convs) != 0 {
		t.Fatalf("offset beyond total=%d len=%d err=%v", total, len(convs), err)
	}

	total, convs, err = r.Conversations(ConvQuery{Limit: int(^uint(0) >> 1), Offset: 1})
	if err != nil || total != 4 || len(convs) != 3 {
		t.Fatalf("max limit total=%d len=%d err=%v", total, len(convs), err)
	}
}

func TestMessages(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)

	total, msgs, err := r.Messages(f.cids["single"], Query{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 || len(msgs) != 4 {
		t.Fatalf("total=%d len=%d", total, len(msgs))
	}
	if msgs[0].ID != 1 || msgs[0].Text != "你好，世界" || msgs[0].SenderName != "张三" {
		t.Fatalf("first message = %+v", msgs[0])
	}
	if msgs[1].ID != 2 || !msgs[1].IsMine || msgs[1].SenderName != "我本人" {
		t.Fatalf("second message = %+v", msgs[1])
	}
	if msgs[2].ID != 4 || !msgs[2].MentionsMe || msgs[2].AtIDs["42424242"] != "我" {
		t.Fatalf("mention message = %+v", msgs[2])
	}
	if !msgs[3].MentionsAll {
		t.Fatalf("all mention = %+v", msgs[3])
	}

	day := time.Date(f.base.Year(), f.base.Month(), f.base.Day(), 0, 0, 0, 0, time.Local).Format("2006-01-02")
	total, msgs, err = r.Messages(f.cids["single"], Query{Date: day, Limit: 50})
	if err != nil || total != 4 || len(msgs) != 4 {
		t.Fatalf("date filter total=%d len=%d err=%v", total, len(msgs), err)
	}

	total, msgs, err = r.Messages(f.cids["single"], Query{Date: "2000-01-01", Limit: 50})
	if err != nil || total != 0 || len(msgs) != 0 {
		t.Fatalf("old date total=%d len=%d err=%v", total, len(msgs), err)
	}

	total, msgs, err = r.Messages(f.cids["single"], Query{From: day, To: day, Limit: 50})
	if err != nil || total != 4 || len(msgs) != 4 {
		t.Fatalf("range filter total=%d len=%d err=%v", total, len(msgs), err)
	}

	total, msgs, err = r.Messages(f.cids["single"], Query{Limit: 2})
	if err != nil || total != 4 || len(msgs) != 2 || msgs[0].ID != 4 || msgs[1].ID != 5 {
		t.Fatalf("newest page total=%d msgs=%+v err=%v", total, msgs, err)
	}

	total, msgs, err = r.Messages(f.cids["single"], Query{Limit: 2, Offset: 2})
	if err != nil || total != 4 || len(msgs) != 2 || msgs[0].ID != 1 || msgs[1].ID != 2 {
		t.Fatalf("older page total=%d msgs=%+v err=%v", total, msgs, err)
	}

	total, msgs, err = r.Messages(f.cids["single"], Query{Limit: 10, Offset: 10})
	if err != nil || total != 4 || len(msgs) != 0 {
		t.Fatalf("offset beyond total=%d len=%d err=%v", total, len(msgs), err)
	}

	total, msgs, err = r.Messages("missing", Query{Limit: 50})
	if err != nil || total != 0 || len(msgs) != 0 {
		t.Fatalf("unknown cid total=%d len=%d err=%v", total, len(msgs), err)
	}

	if _, _, err := r.Messages("missing", Query{Date: "nonsense"}); err == nil {
		t.Fatal("unknown cid accepted an invalid date")
	}

	if _, _, err := r.Messages(f.cids["single"], Query{Date: day, From: day}); err == nil {
		t.Fatal("conflicting date flags accepted")
	}
}

func TestNonPositiveDateBounds(t *testing.T) {
	f := buildFixture(t)
	day := time.Date(1969, 12, 31, 0, 0, 0, 0, time.Local)
	if day.UnixMilli() >= 0 {
		t.Fatalf("lower bound %d is not negative", day.UnixMilli())
	}

	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range []struct {
		at   time.Time
		text string
	}{
		{day.Add(-time.Second), "边界消息 之前"},
		{day, "边界消息 起点"},
		{day.Add(23 * time.Hour), "边界消息 上界前"},
		{day.Add(24 * time.Hour), "边界消息 上界"},
		{time.Now(), "边界消息 现代"},
	} {
		insert(t, db, `INSERT INTO tbmsg_000 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0)`,
			1001+i, f.cids["single"], "99999999", m.at.UnixMilli(), `{"text":"`+m.text+`"}`)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)

	want := map[int64]string{1002: "边界消息 起点", 1003: "边界消息 上界前"}
	check := func(name string, total int, msgs []Message, err error) {
		t.Helper()
		if err != nil || total != len(want) || len(msgs) != len(want) {
			t.Fatalf("%s total=%d len=%d err=%v", name, total, len(msgs), err)
		}
		for _, m := range msgs {
			if want[m.ID] != m.Text {
				t.Fatalf("%s returned message %+v", name, m)
			}
		}
	}

	total, msgs, err := r.Messages(f.cids["single"], Query{From: "1969-12-31", To: "1969-12-31", Limit: 50})
	check("messages range", total, msgs, err)
	total, msgs, err = r.Search("边界消息", Query{CID: f.cids["single"], From: "1969-12-31", To: "1969-12-31", Limit: 50})
	check("search range", total, msgs, err)

	for _, q := range []Query{
		{To: "1969-12-29", Limit: 50},
		{Date: "1969-12-29", Limit: 50},
	} {
		if total, msgs, err := r.Messages(f.cids["single"], q); err != nil || total != 0 || len(msgs) != 0 {
			t.Fatalf("messages %+v total=%d len=%d err=%v", q, total, len(msgs), err)
		}
		if total, msgs, err := r.Search("边界消息", Query{CID: f.cids["single"], To: q.To, Date: q.Date, Limit: 50}); err != nil || total != 0 || len(msgs) != 0 {
			t.Fatalf("search %+v total=%d len=%d err=%v", q, total, len(msgs), err)
		}
	}

	from, _, hasFrom, _, err := parseRange(Query{From: "1969-12-31"})
	if err != nil || !hasFrom || from != day.UnixMilli() {
		t.Fatalf("lower bound = %d,%v,%v, want %d", from, hasFrom, err, day.UnixMilli())
	}
	_, to, _, hasTo, err := parseRange(Query{To: "1969-12-31"})
	if err != nil || !hasTo || to != day.AddDate(0, 0, 1).UnixMilli() {
		t.Fatalf("upper bound = %d,%v,%v, want %d", to, hasTo, err, day.AddDate(0, 0, 1).UnixMilli())
	}
}

func TestMessageTypes(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)

	total, msgs, err := r.Messages(f.cids["group"], Query{Limit: 0})
	if err != nil {
		t.Fatal(err)
	}
	if total != 7 || len(msgs) != 7 {
		t.Fatalf("group total=%d len=%d", total, len(msgs))
	}

	image := msgs[0]
	if image.ContentTypeName != "图片" || image.ImageInfo == nil || !image.ImageInfo.Cached || !image.ImageInfo.IsOriginal {
		t.Fatalf("image message = %+v", image)
	}
	if len(image.ImageInfo.Images) != 1 || image.ImageInfo.Images[0].FileSize != 2048 {
		t.Fatalf("image info = %+v", image.ImageInfo)
	}

	card := msgs[1]
	if card.Card == nil || card.Card.App != "日志" || card.Card.Title != "张三的日报" {
		t.Fatalf("work card = %+v", card.Card)
	}
	if len(card.Card.Fields) != 1 || card.Card.Fields[0].Name != "今日完成" || card.Card.Fields[0].Value != "编码" {
		t.Fatalf("work card fields = %+v", card.Card)
	}
	if card.Text != "【日志】张三的日报\n今天完成了编码\n今日完成 编码" {
		t.Fatalf("work card text = %q", card.Text)
	}

	file := msgs[2]
	if !strings.HasPrefix(file.Text, "[文件]") || len(file.Attachments) != 1 {
		t.Fatalf("file message = %+v", file)
	}
	att := file.Attachments[0]
	if att.Filename != "报告.pdf" || att.FileType != "pdf" || att.LocalAvailable == nil || !*att.LocalAvailable {
		t.Fatalf("file attachment = %+v", att)
	}

	if msgs[3].Text != "正文内容\n结束" || msgs[3].ContentTypeName != "富文本" {
		t.Fatalf("rich text = %+v", msgs[3])
	}
	if msgs[4].Text != "被引用的话" {
		t.Fatalf("quote = %+v", msgs[4])
	}
	if msgs[5].Text != "# 审批内容" {
		t.Fatalf("approval = %+v", msgs[5])
	}
	if msgs[6].ImageInfo == nil || msgs[6].ImageInfo.IsOriginal || !msgs[6].ImageInfo.Cached {
		t.Fatalf("thumbnail fallback = %+v", msgs[6].ImageInfo)
	}

	total, plain, err := r.Messages(f.cids["plain"], Query{Limit: 0})
	if err != nil || total != 6 {
		t.Fatalf("plain total=%d err=%v", total, err)
	}
	if !plain[0].IsSystem || plain[0].IsMine || plain[0].SenderName != "李四" {
		t.Fatalf("system message = %+v", plain[0])
	}
	if !plain[1].IsSystem || plain[1].ContentTypeName != "系统消息" {
		t.Fatalf("system content type = %+v", plain[1])
	}
	if plain[2].Text != "卡片摘要" {
		t.Fatalf("card text = %+v", plain[2])
	}
	if plain[3].ContentTypeName != "未知(9999)" {
		t.Fatalf("unknown type = %+v", plain[3])
	}
	if len(plain[4].Attachments) != 1 || plain[4].Attachments[0].Markdown != "附件说明" || plain[4].Attachments[0].Description != "附件描述" {
		t.Fatalf("attachment fallback = %+v", plain[4].Attachments)
	}
}

func TestSearch(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)

	total, msgs, err := r.Search("世界", Query{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(msgs) != 1 || msgs[0].ConversationTitle != "张三" {
		t.Fatalf("search total=%d msgs=%+v err=%v", total, msgs, err)
	}

	total, msgs, err = r.Search("测试", Query{Limit: 50})
	if err != nil || total != 2 || len(msgs) != 2 || msgs[0].ID != 4 || msgs[1].ID != 2 {
		t.Fatalf("order total=%d msgs=%+v err=%v", total, msgs, err)
	}

	total, msgs, err = r.Search("测试", Query{Limit: 1})
	if err != nil || total != 2 || len(msgs) != 1 || msgs[0].ID != 4 {
		t.Fatalf("limit total=%d msgs=%+v err=%v", total, msgs, err)
	}

	total, msgs, err = r.Search("测试", Query{Limit: 1, Offset: 1})
	if err != nil || total != 2 || len(msgs) != 1 || msgs[0].ID != 2 {
		t.Fatalf("offset total=%d msgs=%+v err=%v", total, msgs, err)
	}

	total, msgs, err = r.Search("测试", Query{Limit: 0, Offset: 1})
	if err != nil || total != 2 || len(msgs) != 1 || msgs[0].ID != 2 {
		t.Fatalf("unlimited offset total=%d msgs=%+v err=%v", total, msgs, err)
	}

	day := time.Date(f.base.Year(), f.base.Month(), f.base.Day(), 0, 0, 0, 0, time.Local).Format("2006-01-02")
	total, _, err = r.Search("测试", Query{Date: day, Limit: 50})
	if err != nil || total != 2 {
		t.Fatalf("date total=%d err=%v", total, err)
	}
	total, _, err = r.Search("测试", Query{Date: "2000-01-01", Limit: 50})
	if err != nil || total != 0 {
		t.Fatalf("old date total=%d err=%v", total, err)
	}

	total, msgs, err = r.Search("张三", Query{CID: f.cids["group"], Limit: 50})
	if err != nil || total != 1 || msgs[0].CID != f.cids["group"] {
		t.Fatalf("cid filter total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, _, err = r.Search("张三", Query{CID: f.cids["plain"], Limit: 50})
	if err != nil || total != 0 {
		t.Fatalf("cid no match total=%d err=%v", total, err)
	}

	total, msgs, err = r.Search("100%", Query{Limit: 50})
	if err != nil || total != 1 || msgs[0].ID != 18 {
		t.Fatalf("like escape total=%d msgs=%+v err=%v", total, msgs, err)
	}

	if _, _, err := r.Search("  ", Query{Limit: 50}); err == nil {
		t.Fatal("empty keyword accepted")
	}

	if _, _, err := r.Search("测试", Query{CID: "missing", Date: "nonsense"}); err == nil {
		t.Fatal("unknown cid accepted an invalid date")
	}
}

func TestSearchContentFields(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		100, f.cids["group"], "77777777", f.base.UnixMilli()+100000, 1200,
		`{"attachments":[{"type":1200,"extension":{"markdown":"正文片段A","title":"隐藏标题B"}}]}`, 0, "", "", 0)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		101, f.cids["group"], "77777777", f.base.UnixMilli()+101000, 501, `{"text":""}`, 0, "",
		`[{"type":501,"extension":{"f_name":"隐藏文件名C","markdown":"原始附件说明D","desc":"原始附件描述E"}}]`, 0)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		102, f.cids["group"], "77777777", f.base.UnixMilli()+102000, 300,
		`{"attachments":[{"type":300,"extension":{"h_tl":"应用F","b_tl":"卡片标题G","b_content":"卡片正文H","author":"隐藏作者I","b_form":"[{\"k\":\"字段J\",\"v\":\"字段值K\"}]"}}]}`, 0, "", "", 0)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		103, f.cids["group"], "77777777", f.base.UnixMilli()+103000, 3100,
		`{"attachments":[{"type":3100,"extension":{"desc":"引用描述M","title":"隐藏引用标题L"}}]}`, 0, "", "", 0)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	r := openFixture(t, f)
	cases := []struct {
		term string
		id   int64
	}{
		{"隐藏标题B", 100},
		{"原始附件说明D", 101},
		{"原始附件描述E", 101},
		{"隐藏文件名C", 101},
		{"隐藏作者I", 102},
		{"字段值K", 102},
		{"隐藏引用标题L", 103},
	}
	for _, c := range cases {
		total, msgs, err := r.Search(c.term, Query{Limit: 50})
		if err != nil || total != 1 || len(msgs) != 1 || msgs[0].ID != c.id {
			t.Fatalf("search %q total=%d msgs=%+v err=%v", c.term, total, msgs, err)
		}
	}
}
