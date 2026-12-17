package reader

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
		uid, nick, real, pinyin, alias, mobile, email string
		userType                                      int
	}{
		{myUID, "我", "我本人", "wobenren", "", "", "", 0},
		{peer, "张三", "张三", "zhangsan", "阿三", "13800000001", "zs@example.com", 0},
		{bot, "机器人", "机器人", "jiqiren", "", "", "", 2},
		{other, "李四", "李四", "lisi", "", "", "", 0},
	} {
		insert(t, db, `INSERT INTO tbuser_profile_v2 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			u.uid, u.nick, u.real, u.pinyin, u.alias, u.mobile, u.email, u.userType)
	}
	insert(t, db, `INSERT INTO tbuser_alias_name VALUES (?, ?)`, peer, "老张")
	insert(t, db, `INSERT INTO tbuser_group_nick VALUES (?, ?, ?, ?)`, group, peer, "张三（项目）", `{"role":"负责人"}`)

	conv := func(cid string, typ int, title string, members, last, unread, top int64, ext string, status int) {
		insert(t, db, `INSERT INTO tbconversation VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)`,
			cid, typ, title, members, ms(0), last, unread, top, ext, status)
	}
	conv(group, 2, "项目群", 5, ms(500), 0, 1, `{"sceneGroupCode":"project"}`, 1)
	insert(t, db, `UPDATE tbconversation SET ownerId = ? WHERE cid = ?`, peer, group)
	conv(single, 1, "", 2, ms(4000), 2, 0, "", 1)
	conv(botSingle, 1, "", 2, ms(3000), 0, 0, "", 1)
	conv(plain, 2, "普通群", 3, ms(2000), 0, 0, "", 1)
	conv("archived", 2, "已归档", 2, ms(1000), 0, 0, "", 0)

	msg := func(table string, mid, cid, sender string, created int64, ct int, content, at, atts, ext string, recall, creator int) {
		insert(t, db, `INSERT INTO "`+table+`" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			mid, cid, sender, created, ct, content, recall, at, atts, creator, ext)
	}

	original := filepath.Join(dir, "original.png")
	thumb := filepath.Join(dir, "thumb.png")
	cached := filepath.Join(dir, "报告.pdf")
	for p, size := range map[string]int{original: 2048, thumb: 1024, cached: 4096} {
		if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	msg("tbmsg_000", "1", single, peer, ms(0), 1, `{"text":"你好，世界"}`, "", "", "", 0, 0)
	msg("tbmsg_000", "2", single, myUID, ms(1000), 1, `{"text":"测试收到"}`, "", "", "", 0, 0)
	msg("tbmsg_000", "3", single, peer, ms(2000), 1, `{"text":"这条已撤回"}`, "", "", "", 1, 0)
	msg("tbmsg_000", "4", single, peer, ms(3000), 1, `{"text":"@42424242 测试请看一下"}`, `{"42424242":"我"}`, "", "", 0, 0)
	msg("tbmsg_000", "5", single, peer, ms(4000), 1, `{"text":"大家注意 @所有人"}`, "", "", "", 0, 0)

	msg("tbmsg_001", "6", group, peer, ms(5000), 2, `{"text":""}`, "", "", "", 0, 0)
	insert(t, db, `INSERT INTO im_image_info VALUES (1, ?, 6, ?, ?, 2)`, group, "https://example.com/a.png", original)
	insert(t, db, `INSERT INTO im_image_info VALUES (2, ?, 6, ?, ?, 1)`, group, "https://example.com/a.png_720x720q90.jpg_.webp", thumb)
	msg("tbmsg_001", "7", group, peer, ms(6000), 300,
		`{"attachments":[{"type":300,"extension":{"h_tl":"日志","b_tl":"张三的日报","b_content":"今天完成了编码","b_form":"[{\"k\":\"今日完成\",\"v\":\"编码\"}]","author":"张三","b_file_count":"2"}}]}`,
		"", "", "", 0, 0)
	msg("tbmsg_001", "8", group, peer, ms(7000), 501,
		`{"attachments":[{"type":501,"extension":{"f_name":"报告.pdf","f_size":20,"f_type":"pdf","path":"`+cached+`"}}]}`,
		"", `[{"type":501,"url":"https://example.com/f","size":20,"extension":{"f_name":"报告.pdf","f_size":20,"f_type":"pdf","path":"`+cached+`"}}]`, "", 0, 0)
	msg("tbmsg_001", "9", group, myUID, ms(8000), 1200,
		`{"attachments":[{"type":1200,"extension":{"markdown":"> ###### 标题\n正文内容\n---\n结束"}}]}`, "", "", "", 0, 0)
	msg("tbmsg_001", "10", group, peer, ms(9000), 3100,
		`{"attachments":[{"type":3100,"extension":{"desc":"被引用的话"}}]}`, "", "", "", 0, 0)
	msg("tbmsg_001", "11", group, peer, ms(10000), 1400,
		`{"attachments":[{"type":1400,"extension":{"markdown":"# 审批内容"}}]}`, "", "", "", 0, 0)
	msg("tbmsg_001", "12", plain, other, ms(11000), 1, `{"text":"普通群消息"}`, "", "", "", 0, 2)
	msg("tbmsg_001", "13", plain, other, ms(12000), 102, `{"text":"系统提示"}`, "", "", "", 0, 0)
	msg("tbmsg_001", "14", plain, other, ms(13000), 2900,
		`{"attachments":[{"type":2900,"extension":{"searchDesc":"卡片摘要"}}]}`, "", "", "", 0, 0)
	msg("tbmsg_001", "15", plain, other, ms(14000), 9999, `{"text":"未知类型"}`, "", "", "", 0, 0)
	msg("tbmsg_001", "16", plain, other, ms(15000), 1,
		`{"text":"附件回退","attachments":[{"type":501,"extension":{"markdown":"附件说明","desc":"附件描述"}}]}`, "", "", "", 0, 0)
	msg("tbmsg_001", "17", group, peer, ms(16000), 2, `{"text":""}`, "", "", "", 0, 0)
	insert(t, db, `INSERT INTO im_image_info VALUES (3, ?, 17, ?, ?, 1)`, group, "https://example.com/b.png_360x360q90.jpg_.webp", thumb)
	msg("tbmsg_001", "18", plain, other, ms(17000), 1, `{"text":"进度 100%完成"}`, "", "", "", 0, 0)

	msg("tbmsg_001", "19", group, peer, ms(18000), 2950,
		`{"attachments":[{"type":2950,"extension":{"LastMessageI18n":{"zh_CN":"卡片最新消息"},"searchDesc":"搜索描述"}}]}`,
		"", `[{"type":2950,"extension":{"LastMessageI18n":{"zh_CN":"卡片最新消息"},"searchDesc":"搜索描述"}}]`,
		`{"biz_custom_title":"周报卡片","biz_custom_desc":"本周进度","biz_custom_action_url":"https://example.com/card"}`, 0, 0)

	richPayload := `{"contents":[{"type":"markdown","text":{"items":[` +
		`{"type":"text","data":{"text":"一行文字"}},` +
		`{"type":"newLine","data":{}},` +
		`{"type":"image","data":{"url":"media1"}},` +
		`{"type":"newLine","data":{}},` +
		`{"type":"text","data":{"text":"第二行"}}]}}]}`
	msg("tbmsg_001", "20", group, peer, ms(19000), 3100,
		`{"attachments":[{"type":3100,"extension":{"payloadV2":`+strconv.Quote(richPayload)+`}}]}`,
		"", "", `{"topicSourceMsgId":"5","topicSourceCid":"`+single+`"}`, 0, 0)

	msg("tbmsg_001", "21", group, peer, ms(20000), 1, `{"text":"点赞这条"}`, "", "",
		`{"interaction":{"emotionCount":2,"sampleEmotions":[{"name":"OK","count":1},{"name":"感谢","count":1}]}}`, 0, 0)
	msg("tbmsg_001", "22", group, peer, ms(21000), 1500,
		`{"attachments":[{"type":1500,"extension":{"title":"群聊的聊天记录","summary":"张三: 第一条\n张三: 第二条"}}]}`, "", "", "", 0, 0)
	msg("tbmsg_001", "23", group, peer, ms(22000), 1600,
		`{"attachments":[{"type":1600,"extension":{"dingContent":"提醒内容","dingBizType":"1"}}]}`, "", "", "", 0, 0)
	msg("tbmsg_001", "24", group, peer, ms(23000), 503,
		`{"attachments":[{"type":503,"extension":{"f_name":"方案.txt","f_size":"1024","type":"file","path":"/nowhere/方案.txt"},"filepath":"`+cached+`"}]}`,
		"", `[{"type":503,"size":0,"extension":{"f_name":"方案.txt","f_size":"1024","type":"file","path":"/nowhere/方案.txt"}}]`, "", 0, 0)
	msg("tbmsg_001", "25", group, peer, ms(24000), 500,
		`{"attachments":[{"type":500,"extension":{}}]}`, "",
		`[{"type":500,"url":"cloud","size":0,"extension":{}}]`,
		`{"sp_fName":"云盘报告.pdf","sp_fSize":"2048"}`, 0, 0)
	msg("tbmsg_001", "26", group, peer, ms(25000), 202,
		`{"attachments":[{"type":202,"url":"media://clip","size":3302630,"extension":{"fileType":"mp4","duration":"11"}}]}`,
		"", `[{"type":202,"url":"media://clip","size":3302630,"extension":{"fileType":"mp4","duration":"11"}}]`, "", 0, 0)
	msg("tbmsg_001", "27", group, peer, ms(26000), 600,
		`{"attachments":[{"type":600,"extension":{"name":"王五","phone":"13800000000","uid":"555"}}]}`, "", "", "", 0, 0)
	msg("tbmsg_001", "28", group, peer, ms(27000), 3100,
		`{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":"没有原文"}}]}}]}}}]}`,
		"", "", `{"topicSourceMsgId":"999999","topicSourceCid":"g1"}`, 0, 0)
	legacyPayload := `{"items":[{"type":"rt","value":{"textRuns":[{"text":"旧版正文"}]}},{"type":"img","value":{}}]}`
	msg("tbmsg_001", "29", group, peer, ms(28000), 3100,
		`{"attachments":[{"type":3100,"extension":{"desc":"回退描述","payload":`+strconv.Quote(legacyPayload)+`}}]}`,
		"", "", "", 0, 0)
	quotePayload := func(text string) string {
		return `{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":"` + text + `"}}]}}]}}}]}`
	}
	msg("tbmsg_001", "30", group, peer, ms(29000), 3100, quotePayload("回复撤回消息"), "", "",
		`{"topicSourceMsgId":"3","topicSourceCid":"`+single+`"}`, 0, 0)
	msg("tbmsg_001", "31", group, peer, ms(30000), 3100, quotePayload("错误会话引用"), "", "",
		`{"topicSourceMsgId":"9","topicSourceCid":"missing"}`, 0, 0)
	msg("tbmsg_001", "32", group, peer, ms(31000), 3100, quotePayload("正确会话引用"), "", "",
		`{"topicSourceMsgId":"9","topicSourceCid":"`+group+`"}`, 0, 0)
	msg("tbmsg_001", "33", group, peer, ms(32000), 1, `{"text":"带图正文 [图片]"}`, "", "", "", 0, 0)
	insert(t, db, `INSERT INTO im_image_info VALUES (4, ?, 33, ?, ?, 2)`, group, "https://example.com/c.png", original)
	msg("tbmsg_001", "34", group, peer, ms(33000), 202, `{"text":"会议链接 https://example.com"}`, "", "", "", 0, 0)
	msg("tbmsg_001", "35", group, peer, ms(34000), 500, `{"text":"位置：杭州"}`, "", "", "", 0, 0)
	msg("tbmsg_001", "36", group, peer, ms(35000), 1, `{"text":"两张 [图片] [图片]"}`, "", "", "", 0, 0)
	insert(t, db, `INSERT INTO im_image_info VALUES (5, ?, 36, ?, ?, 2)`, group, "https://example.com/missing.png", filepath.Join(dir, "missing.png"))
	insert(t, db, `INSERT INTO im_image_info VALUES (6, ?, 36, ?, ?, 2)`, group, "https://example.com/cached.png", cached)
	msg("tbmsg_001", "40", botSingle, bot, ms(37000), 1, `{"text":"机器人播报"}`, "", "", "", 0, 0)
	msg("tbmsg_001", "37", group, peer, ms(36000), 202,
		`{"text":"链接附件 https://example.com/link","attachments":[{"type":202,"url":"https://example.com/link"}]}`, "", "", "", 0, 0)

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
		insert(t, db, `INSERT INTO tbmsg_000 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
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
	if total != 26 || len(msgs) != 26 {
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

	interactive := msgs[7]
	if interactive.Card == nil || interactive.Card.Kind != "小程序卡片" || interactive.Card.Title != "周报卡片" || interactive.Card.Body != "本周进度" {
		t.Fatalf("interactive card = %+v", interactive.Card)
	}
	if interactive.Card.URL != "https://example.com/card" || interactive.Text != "【小程序卡片】周报卡片\n本周进度" {
		t.Fatalf("interactive card text = %q url=%q", interactive.Text, interactive.Card.URL)
	}

	quoted := msgs[8]
	if quoted.Quote == nil || quoted.Quote.Mid != 5 || quoted.Quote.CID != f.cids["single"] || quoted.Quote.SenderID != 77777777 {
		t.Fatalf("quote = %+v", quoted.Quote)
	}
	if quoted.Quote.SenderName != "张三" || quoted.Quote.Text != "大家注意 @所有人" || quoted.Quote.CreatedAtStr != formatMS(f.base.UnixMilli()+4000*1000) {
		t.Fatalf("quote fields = %+v", quoted.Quote)
	}
	if quoted.Text != "[引用 张三: 大家注意 @所有人]\n一行文字\n[图片]\n第二行" {
		t.Fatalf("quote payload text = %q", quoted.Text)
	}
	if quoted.MentionsAll {
		t.Fatalf("quote leaked mention: %+v", quoted)
	}

	reacted := msgs[9]
	if reacted.Reactions == nil || reacted.Reactions.EmotionCount != 2 || len(reacted.Reactions.SampleEmotions) != 2 {
		t.Fatalf("reactions = %+v", reacted.Reactions)
	}
	if reacted.Text != "点赞这条\n[回应: OK×1, 感谢×1]" {
		t.Fatalf("reaction text = %q", reacted.Text)
	}

	if msgs[10].Text != "群聊的聊天记录\n张三: 第一条\n张三: 第二条" {
		t.Fatalf("forward text = %q", msgs[10].Text)
	}
	if msgs[10].ContentTypeName != "合并转发" {
		t.Fatalf("forward type name = %q", msgs[10].ContentTypeName)
	}
	if msgs[11].Ding == nil || msgs[11].Ding.Content != "提醒内容" || msgs[11].Ding.BizType != "1" || msgs[11].Text != "提醒内容" {
		t.Fatalf("ding = %+v text=%q", msgs[11].Ding, msgs[11].Text)
	}

	localFile := msgs[12].Attachments
	if len(localFile) != 1 || localFile[0].Filename != "方案.txt" || localFile[0].FileSize != 1024 || localFile[0].FileType != "file" {
		t.Fatalf("503 attachment = %+v", localFile)
	}
	if localFile[0].LocalAvailable == nil || !*localFile[0].LocalAvailable || !strings.HasSuffix(localFile[0].LocalPath, "报告.pdf") {
		t.Fatalf("503 local path = %+v", localFile[0])
	}

	cloudFile := msgs[13].Attachments
	if len(cloudFile) != 1 || cloudFile[0].Filename != "云盘报告.pdf" || cloudFile[0].FileSize != 2048 {
		t.Fatalf("500 attachment = %+v", cloudFile)
	}
	if cloudFile[0].LocalAvailable == nil || *cloudFile[0].LocalAvailable {
		t.Fatalf("500 local availability = %+v", cloudFile[0])
	}

	media := msgs[14].Media
	if media == nil || media.URL != "media://clip" || media.Duration != 11 || media.FileType != "mp4" || media.Size != 3302630 {
		t.Fatalf("media = %+v", media)
	}
	if msgs[14].Text != "[媒体: mp4 11s]" {
		t.Fatalf("media text = %q", msgs[14].Text)
	}

	contact := msgs[15].Contact
	if contact == nil || contact.Name != "王五" || contact.Phone != "13800000000" || contact.UID != "555" {
		t.Fatalf("contact = %+v", contact)
	}
	if msgs[15].Text != "[名片: 王五 13800000000]" {
		t.Fatalf("contact text = %q", msgs[15].Text)
	}

	if msgs[16].Quote != nil || msgs[16].Text != "没有原文" {
		t.Fatalf("unresolved quote = %+v text=%q", msgs[16].Quote, msgs[16].Text)
	}

	if msgs[17].Text != "旧版正文[图片]" {
		t.Fatalf("v1 payload text = %q", msgs[17].Text)
	}

	if msgs[18].Quote != nil || msgs[18].Text != "回复撤回消息" {
		t.Fatalf("recalled quote = %+v text=%q", msgs[18].Quote, msgs[18].Text)
	}
	if msgs[19].Quote != nil {
		t.Fatalf("wrong conversation quote = %+v", msgs[19].Quote)
	}
	if msgs[20].Quote == nil || msgs[20].Quote.Mid != 9 || msgs[20].Quote.Text != "正文内容\n结束" {
		t.Fatalf("quote after cache miss = %+v", msgs[20].Quote)
	}
	if msgs[21].ImageInfo == nil || !msgs[21].ImageInfo.Cached || msgs[21].ImageInfo.LocalPath == "" {
		t.Fatalf("embedded image = %+v", msgs[21].ImageInfo)
	}
	if msgs[22].Text != "会议链接 https://example.com" || msgs[22].ContentTypeName != "链接" {
		t.Fatalf("link media text = %q label = %q", msgs[22].Text, msgs[22].ContentTypeName)
	}
	if msgs[23].Text != "位置：杭州" || msgs[23].ContentTypeName != "位置" {
		t.Fatalf("cloud file text = %q label = %q", msgs[23].Text, msgs[23].ContentTypeName)
	}
	two := msgs[24]
	if two.ImageInfo == nil || len(two.ImageInfo.Images) != 2 {
		t.Fatalf("multi image info = %+v", two.ImageInfo)
	}
	if two.ImageInfo.Images[0].Cached || !two.ImageInfo.Images[1].Cached || two.ImageInfo.Cached {
		t.Fatalf("multi image cache alignment = %+v", two.ImageInfo)
	}
	if msgs[25].Text != "链接附件 https://example.com/link" || msgs[25].ContentTypeName != "链接" {
		t.Fatalf("url-only attachment text = %q label = %q", msgs[25].Text, msgs[25].ContentTypeName)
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
	if plain[2].Text != "【互动卡片】卡片摘要" {
		t.Fatalf("card text = %+v", plain[2])
	}
	if plain[3].ContentTypeName != "未知(9999)" {
		t.Fatalf("unknown type = %+v", plain[3])
	}
	if len(plain[4].Attachments) != 1 || plain[4].Attachments[0].Markdown != "附件说明" || plain[4].Attachments[0].Description != "附件描述" {
		t.Fatalf("attachment fallback = %+v", plain[4].Attachments)
	}
}

func TestInteractiveActionLinks(t *testing.T) {
	cases := []struct {
		name    string
		content map[string]any
		wantURL string
	}{
		{
			name: "single_url",
			content: map[string]any{
				"attachments": []any{map[string]any{
					"type": 1201,
					"extension": map[string]any{
						"markdown":   "## 待办\n处理审批",
						"single_url": "https://example.com/single",
					},
				}},
			},
			wantURL: "https://example.com/single",
		},
		{
			name: "btn_json action_url",
			content: map[string]any{
				"attachments": []any{map[string]any{
					"type": 1201,
					"extension": map[string]any{
						"markdown": "按钮操作",
						"btn_json": `{"action_url":"https://example.com/button"}`,
					},
				}},
			},
			wantURL: "https://example.com/button",
		},
		{
			name: "extension as JSON string",
			content: map[string]any{
				"attachments": []any{map[string]any{
					"type":      1201,
					"extension": `{"markdown":"字符串扩展","single_url":"https://example.com/nested"}`,
				}},
			},
			wantURL: "https://example.com/nested",
		},
		{
			name: "no action link",
			content: map[string]any{
				"attachments": []any{map[string]any{
					"type":      1201,
					"extension": map[string]any{"markdown": "纯正文"},
				}},
			},
			wantURL: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, card := contentText(1201, tc.content, map[string]any{}, "")
			if card != nil {
				t.Fatalf("card=%+v want nil", card)
			}
			if tc.wantURL == "" {
				if text != "纯正文" {
					t.Fatalf("text=%q", text)
				}
				return
			}
			if got := interactiveActionURL(tc.content); got != tc.wantURL {
				t.Fatalf("url=%q want %q", got, tc.wantURL)
			}
			if strings.Contains(text, tc.wantURL) {
				t.Fatalf("text=%q should not contain url=%q", text, tc.wantURL)
			}
		})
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
	if err != nil || total != 3 || msgs[0].CID != f.cids["group"] {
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

	for _, term := range []string{"周报卡片", "本周进度", "一行文字", "云盘报告.pdf", "方案.txt", "提醒内容", "群聊的聊天记录", "点赞这条", "王五", "旧版正文"} {
		total, msgs, err := r.Search(term, Query{Limit: 50})
		if err != nil || total != 1 || len(msgs) != 1 {
			t.Fatalf("search %q total=%d msgs=%+v err=%v", term, total, msgs, err)
		}
	}

	total, msgs, err = r.Search("大家注意", Query{Limit: 50})
	if err != nil || total != 2 || msgs[0].ID != 20 || msgs[1].ID != 5 {
		t.Fatalf("quote search total=%d msgs=%+v err=%v", total, msgs, err)
	}

	total, _, err = r.Search("这条已撤回", Query{Limit: 50})
	if err != nil || total != 0 {
		t.Fatalf("recalled quote search total=%d err=%v", total, err)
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
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		100, f.cids["group"], "77777777", f.base.UnixMilli()+100000, 1200,
		`{"attachments":[{"type":1200,"extension":{"markdown":"正文片段A","title":"隐藏标题B"}}]}`, 0, "", "", 0, "")
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		101, f.cids["group"], "77777777", f.base.UnixMilli()+101000, 501, `{"text":""}`, 0, "",
		`[{"type":501,"extension":{"f_name":"隐藏文件名C","markdown":"原始附件说明D","desc":"原始附件描述E"}}]`, 0, "")
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		102, f.cids["group"], "77777777", f.base.UnixMilli()+102000, 300,
		`{"attachments":[{"type":300,"extension":{"h_tl":"应用F","b_tl":"卡片标题G","b_content":"卡片正文H","author":"隐藏作者I","b_form":"[{\"k\":\"字段J\",\"v\":\"字段值K\"}]"}}]}`, 0, "", "", 0, "")
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		103, f.cids["group"], "77777777", f.base.UnixMilli()+103000, 3100,
		`{"attachments":[{"type":3100,"extension":{"desc":"引用描述M","title":"隐藏引用标题L"}}]}`, 0, "", "", 0, "")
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

func TestParseTimeFormats(t *testing.T) {
	day, isDay, err := parseTime("2026-12-11")
	if err != nil || !isDay || day.Hour() != 0 || day.Day() != 11 {
		t.Fatalf("date = %v day=%v err=%v", day, isDay, err)
	}
	instant, isDay, err := parseTime("2026-12-11 14:30")
	if err != nil || isDay || instant.Hour() != 14 || instant.Minute() != 30 {
		t.Fatalf("datetime = %v day=%v err=%v", instant, isDay, err)
	}
	rfc, isDay, err := parseTime("2026-12-11T14:30:00+08:00")
	wantRFC := time.Date(2026, 12, 11, 14, 30, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	if err != nil || isDay || !rfc.Equal(wantRFC) {
		t.Fatalf("rfc3339 = %v day=%v err=%v", rfc, isDay, err)
	}
	now := time.Now()
	for _, c := range []struct {
		spec string
		dur  time.Duration
	}{
		{"-2h", 2 * time.Hour},
		{"-30m", 30 * time.Minute},
	} {
		got, isDay, err := parseTime(c.spec)
		if err != nil {
			t.Fatalf("%s: %v", c.spec, err)
		}
		if isDay || got.After(now.Add(-c.dur).Add(time.Minute)) || got.Before(now.Add(-c.dur).Add(-time.Minute)) {
			t.Fatalf("%s = %v day=%v", c.spec, got, isDay)
		}
	}
	if _, _, err := parseTime("2026-12-11T14:30"); err == nil {
		t.Fatal("timezone-less T separator accepted")
	}
	if _, _, err := parseTime("2026-12-11 14:30:05"); err == nil {
		t.Fatal("second precision accepted")
	}
	if _, _, err := parseTime("-2d"); err == nil {
		t.Fatal("day-unit relative offset accepted")
	}
	if _, _, err := parseTime("nonsense"); err == nil {
		t.Fatal("invalid time accepted")
	}
	if _, err := parseDay("2026-12-11 14:30"); err == nil {
		t.Fatal("datetime accepted by parseDay")
	}
	from, to, hasFrom, hasTo, err := parseRange(Query{From: "2026-12-11 14:30", To: "2026-12-11 15:00"})
	wantFrom := time.Date(2026, 12, 11, 14, 30, 0, 0, time.Local).UnixMilli()
	wantTo := time.Date(2026, 12, 11, 15, 0, 0, 0, time.Local).UnixMilli()
	if err != nil || !hasFrom || !hasTo || from != wantFrom || to != wantTo {
		t.Fatalf("range = %d,%d,%v,%v,%v", from, to, hasFrom, hasTo, err)
	}
	_, to, _, _, err = parseRange(Query{To: "2026-12-11"})
	if err != nil || to != time.Date(2026, 12, 12, 0, 0, 0, 0, time.Local).UnixMilli() {
		t.Fatalf("day upper bound = %d err=%v", to, err)
	}
	if _, _, _, _, err := parseRange(Query{From: "nonsense"}); err == nil {
		t.Fatal("invalid from accepted")
	}
}

func TestConversationsExtended(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)

	for _, kw := range []string{"老张", "zhangsan", "阿三"} {
		total, convs, err := r.Conversations(ConvQuery{Keyword: kw, Limit: 50})
		if err != nil || total != 1 || convs[0].CID != f.cids["single"] {
			t.Fatalf("keyword %q total=%d convs=%+v err=%v", kw, total, convs, err)
		}
	}

	total, convs, err := r.Conversations(ConvQuery{NoTop: true, Limit: 50})
	if err != nil || total != 4 || convs[0].CID != f.cids["single"] {
		t.Fatalf("no-top total=%d convs=%+v err=%v", total, convs, err)
	}

	total, _, err = r.Conversations(ConvQuery{NoBots: true, Limit: 50})
	if err != nil || total != 3 {
		t.Fatalf("no-bots total=%d err=%v", total, err)
	}

	total, convs, err = r.Conversations(ConvQuery{ProjectOnly: true, Limit: 50})
	if err != nil || total != 1 || convs[0].CID != f.cids["group"] {
		t.Fatalf("project-only total=%d convs=%+v err=%v", total, convs, err)
	}

	total, convs, err = r.Conversations(ConvQuery{IncludeArchived: true, Limit: 50})
	if err != nil || total != 5 || !convs[4].IsArchived || convs[4].Title != "已归档" {
		t.Fatalf("include-archived total=%d convs=%+v err=%v", total, convs, err)
	}

	since := f.base.Add(2500 * time.Second).Format("2006-01-02 15:04")
	total, convs, err = r.Conversations(ConvQuery{ActiveSince: since, Limit: 50})
	if err != nil || total != 2 || convs[0].CID != f.cids["single"] || convs[1].CID != f.cids["bot"] {
		t.Fatalf("active-since total=%d convs=%+v err=%v", total, convs, err)
	}

	if _, _, err := r.Conversations(ConvQuery{ActiveSince: "nonsense"}); err == nil {
		t.Fatal("invalid active-since accepted")
	}
}

func TestMessagesCrossConversation(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)

	total, msgs, err := r.Messages("", Query{Limit: 2})
	if err != nil || total != 37 || len(msgs) != 2 || msgs[0].ID != 40 || msgs[1].ID != 37 {
		t.Fatalf("cross feed total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Messages("", Query{Limit: 2, Offset: 1})
	if err != nil || total != 37 || len(msgs) != 2 || msgs[0].ID != 37 || msgs[1].ID != 36 {
		t.Fatalf("cross offset total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Messages("", Query{Limit: 0})
	if err != nil || total != 37 || len(msgs) != 37 {
		t.Fatalf("cross unlimited total=%d len=%d err=%v", total, len(msgs), err)
	}
	total, msgs, err = r.Messages("", Query{Sender: "张三", Limit: 50})
	if err != nil || total == 0 {
		t.Fatalf("sender total=%d err=%v", total, err)
	}
	for _, m := range msgs {
		if m.SenderID != 77777777 {
			t.Fatalf("sender filter leaked %+v", m)
		}
	}
	total, msgs, err = r.Messages("", Query{MentionsMe: true, Limit: 50})
	if err != nil || total != 1 || msgs[0].ID != 4 {
		t.Fatalf("mentions-me total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Messages("", Query{MentionsAll: true, Limit: 50})
	if err != nil || total != 1 || msgs[0].ID != 5 {
		t.Fatalf("mentions-all total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Messages("", Query{NoBots: true, Limit: 50})
	if err != nil || total != 36 {
		t.Fatalf("no-bots total=%d err=%v", total, err)
	}
	for _, m := range msgs {
		if m.CID == f.cids["bot"] || m.SenderID == 88888888 {
			t.Fatalf("no-bots leaked %+v", m)
		}
	}
	total, msgs, err = r.Messages(f.cids["bot"], Query{NoBots: true, Limit: 50})
	if err != nil || total != 0 || len(msgs) != 0 {
		t.Fatalf("bot conversation total=%d err=%v", total, err)
	}
	total, msgs, err = r.Messages("", Query{Sender: "不存在的人", Limit: 50})
	if err != nil || total != 0 {
		t.Fatalf("unknown sender total=%d err=%v", total, err)
	}
}

func TestMessagesAround(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)

	total, msgs, err := r.Around(f.cids["group"], 10, 2, false)
	if err != nil || total != 5 || len(msgs) != 5 {
		t.Fatalf("around total=%d len=%d err=%v", total, len(msgs), err)
	}
	for i, want := range []int64{8, 9, 10, 11, 17} {
		if msgs[i].ID != want {
			t.Fatalf("around[%d] = %d, want %d", i, msgs[i].ID, want)
		}
	}
	total, msgs, err = r.Around(f.cids["group"], 10, 0, false)
	if err != nil || total != 1 || msgs[0].ID != 10 {
		t.Fatalf("around zero total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if _, _, err := r.Around(f.cids["group"], 3, 2, false); err == nil {
		t.Fatal("recalled mid accepted")
	}
	if _, _, err := r.Around("missing", 10, 2, false); err == nil {
		t.Fatal("unknown cid accepted")
	}
	r.Close()

	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		43, f.cids["group"], "88888888", f.base.UnixMilli()+43000*1000, `{"text":"机器人上下文"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r = openFixture(t, f)
	total, msgs, err = r.Around(f.cids["group"], 43, 1, true)
	if err != nil || total != 0 || len(msgs) != 0 {
		t.Fatalf("around bot excluded total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Around(f.cids["group"], 43, 1, false)
	if err != nil || total != 2 || msgs[1].ID != 43 {
		t.Fatalf("around bot included total=%d msgs=%+v err=%v", total, msgs, err)
	}
}

func TestSearchExtended(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)

	check := func(name, term string, q Query, want int, ids ...int64) {
		t.Helper()
		total, msgs, err := r.Search(term, q)
		if err != nil || total != want || len(msgs) != wantedLen(want, len(ids)) {
			t.Fatalf("%s total=%d len=%d err=%v", name, total, len(msgs), err)
		}
		for i, id := range ids {
			if msgs[i].ID != id {
				t.Fatalf("%s msgs[%d]=%d want=%d", name, i, msgs[i].ID, id)
			}
		}
	}

	check("and", "张三 编码", Query{Limit: 50}, 1, 7)
	check("phrase", `"完成了编码"`, Query{Limit: 50}, 1, 7)
	check("quoted miss", `"测试 请"`, Query{Limit: 50}, 0)
	check("sender", "测试", Query{Sender: "张三", Limit: 50}, 1, 4)
	check("alias sender", "测试", Query{Sender: "老张", Limit: 50}, 1, 4)
	check("group type", "普通群消息", Query{Type: "group", Limit: 50}, 1, 12)
	check("single type", "普通群消息", Query{Type: "single", Limit: 50}, 0)
	check("mentions me", "测试", Query{MentionsMe: true, Limit: 50}, 1, 4)
	check("no bots", "机器人播报", Query{NoBots: true, Limit: 50}, 0)
	check("with bots", "机器人播报", Query{Limit: 50}, 1, 40)
	check("cid bot excluded", "机器人播报", Query{CID: f.cids["bot"], NoBots: true, Limit: 50}, 0)

	total, msgs, err := r.Search("未知类型", Query{Limit: 50})
	if err != nil || total != 1 || msgs[0].ID != 15 {
		t.Fatalf("plain search total=%d err=%v", total, err)
	}
	terms := parseSearchTerms(`  部署  "上线 失败"  `)
	if len(terms) != 2 || terms[0] != "部署" || terms[1] != "上线 失败" {
		t.Fatalf("terms = %v", terms)
	}
	terms = parseSearchTerms(`a b`)
	if len(terms) != 2 || terms[0] != "a" || terms[1] != "b" {
		t.Fatalf("terms = %v", terms)
	}
}

func wantedLen(want, ids int) int {
	if ids > 0 {
		return ids
	}
	return 0
}

func TestUnreadConversations(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `UPDATE tbconversation SET unreadCount = 1 WHERE cid IN (?, ?)`, f.cids["plain"], f.cids["bot"])
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)

	list, err := r.Unread(5, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].CID != f.cids["single"] {
		t.Fatalf("unread = %+v", list)
	}
	if list[0].Unread != 2 || len(list[0].Messages) != 2 || !list[0].MentionsMe || !list[0].MentionsAll {
		t.Fatalf("single unread = %+v", list[0])
	}
	if list[0].Messages[0].ID != 4 || list[0].Messages[1].ID != 5 {
		t.Fatalf("single unread messages = %+v", list[0].Messages)
	}
	if list[1].CID != f.cids["plain"] || list[1].IsBot || list[2].CID != f.cids["bot"] || !list[2].IsBot {
		t.Fatalf("unread order = %+v", list)
	}

	list, err = r.Unread(1, false)
	if err != nil || len(list[0].Messages) != 1 || list[0].Messages[0].ID != 5 || !list[0].MentionsMe {
		t.Fatalf("unread max=1 = %+v err=%v", list, err)
	}

	list, err = r.Unread(5, true)
	if err != nil || len(list) != 2 {
		t.Fatalf("unread no-bots = %+v err=%v", list, err)
	}
}

func TestUnreadUsesUnreadBoundaryAndKeepsMissingMessages(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `UPDATE tbconversation SET unreadCount = 1 WHERE cid IN (?, ?)`, f.cids["single"], f.cids["plain"])
	insert(t, db, `INSERT INTO tbmsg_000 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		60, f.cids["single"], f.myUID, f.base.UnixMilli()+60000*1000,
		`{"text":"我自己提到自己"}`, `{"`+f.myUID+`":"我"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 2, '')`,
		61, f.cids["plain"], "99999999", f.base.UnixMilli()+61000*1000,
		`{"text":"系统消息"}`, `{"`+f.myUID+`":"我"}`)
	insert(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 2, 0, 0, 0, '', 1)`,
		"empty-unread", "空未读群", f.base.UnixMilli()-1000, f.base.UnixMilli()+500)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	list, err := r.Unread(5, false)
	if err != nil {
		t.Fatal(err)
	}
	byCID := map[string]UnreadConversation{}
	for _, u := range list {
		byCID[u.CID] = u
	}
	if u, ok := byCID[f.cids["single"]]; !ok || u.MentionsMe || len(u.Messages) != 0 {
		t.Fatalf("self mention ranked as unread mention: %+v", byCID[f.cids["single"]])
	}
	if u, ok := byCID[f.cids["plain"]]; !ok || u.MentionsMe || len(u.Messages) != 0 {
		t.Fatalf("system mention ranked as unread mention: %+v", byCID[f.cids["plain"]])
	}
	if u, ok := byCID["empty-unread"]; !ok || u.Unread != 2 || len(u.Messages) != 0 {
		t.Fatalf("unread conversation without local messages = %+v", byCID["empty-unread"])
	}
}

func TestAwaitingIncludesArchivedAndBots(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		80, "archived", "77777777", f.base.UnixMilli()+80000*1000,
		`{"text":"@`+f.myUID+` 归档群里请回复"}`, `{"`+f.myUID+`":"我"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	foundArchived := false
	for _, a := range list {
		if a.CID == "archived" {
			foundArchived = true
		}
	}
	if !foundArchived {
		t.Fatalf("archived awaiting missing: %+v", list)
	}
	total, convs, err := r.Conversations(ConvQuery{AwaitingReply: true, IncludeArchived: true, Limit: 50})
	if err != nil || total != 2 {
		t.Fatalf("awaiting include-archived total=%d convs=%+v err=%v", total, convs, err)
	}
	total, convs, err = r.Conversations(ConvQuery{AwaitingReply: true, IncludeArchived: true, NoBots: true, Limit: 50})
	if err != nil || total != 2 {
		t.Fatalf("awaiting include-archived no-bots total=%d convs=%+v err=%v", total, convs, err)
	}
	for _, c := range convs {
		if c.CID == f.cids["bot"] {
			t.Fatalf("bot awaiting leaked by default: %+v", convs)
		}
	}
}

func TestAwaitingReplies(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].CID != f.cids["single"] {
		t.Fatalf("awaiting = %+v", list)
	}
	byCID := map[string]Awaiting{}
	for _, a := range list {
		byCID[a.CID] = a
	}
	if a := byCID[f.cids["single"]]; a.LastMID != 5 || a.Reason != "单聊未回复" {
		t.Fatalf("single awaiting = %+v", list)
	}
	if _, ok := byCID[f.cids["bot"]]; ok {
		t.Fatalf("bot awaiting leaked: %+v", list)
	}
	total, convs, err := r.Conversations(ConvQuery{AwaitingReply: true, Limit: 50})
	if err != nil || total != 1 {
		t.Fatalf("awaiting conversations total=%d convs=%+v err=%v", total, convs, err)
	}
	foundSingle := false
	for _, c := range convs {
		if c.CID == f.cids["single"] && c.Awaiting != nil {
			foundSingle = true
		}
	}
	if !foundSingle {
		t.Fatalf("awaiting single conversation missing: %+v", convs)
	}
	total, _, err = r.Conversations(ConvQuery{AwaitingReply: true, NoBots: true, Limit: 50})
	if err != nil || total != 1 {
		t.Fatalf("awaiting no-bots total=%d err=%v", total, err)
	}
	r.Close()

	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		41, f.cids["group"], "77777777", f.base.UnixMilli()+38000*1000,
		`{"text":"@42424242 请回复"}`, `{"42424242":"我"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r, err = Open(f.path, f.myUID)
	if err != nil {
		t.Fatal(err)
	}
	list, err = r.AwaitingReplies()
	if err != nil || len(list) != 2 {
		t.Fatalf("group awaiting = %+v err=%v", list, err)
	}
	foundGroup := false
	for _, a := range list {
		if a.CID == f.cids["group"] {
			foundGroup = a.LastMID == 41 && a.Reason == "群里@我未回复"
		}
	}
	if !foundGroup {
		t.Fatalf("group awaiting missing: %+v", list)
	}
	r.Close()

	db, err = sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		42, f.cids["group"], f.myUID, f.base.UnixMilli()+39000*1000, `{"text":"已回复"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r, err = Open(f.path, f.myUID)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	list, err = r.AwaitingReplies()
	if err != nil || len(list) != 1 {
		t.Fatalf("after reply awaiting = %+v err=%v", list, err)
	}
	foundSingle = false
	for _, a := range list {
		if a.CID == f.cids["single"] {
			foundSingle = true
		}
	}
	if !foundSingle {
		t.Fatalf("after reply single awaiting missing: %+v", list)
	}
}

func TestMentionFiltersUseAtIDsSemantics(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		50, f.cids["group"], "77777777", f.base.UnixMilli()+50000*1000, `{"text":"值里只是名字"}`, `{"123":"42424242"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		51, f.cids["group"], "77777777", f.base.UnixMilli()+51000*1000, `{"text":"所有人标记"}`, `{"-2":"all"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	total, msgs, err := r.Search("值里只是名字", Query{MentionsMe: true, Limit: 50})
	if err != nil || total != 0 || len(msgs) != 0 {
		t.Fatalf("mention key filter total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Search("所有人标记", Query{MentionsAll: true, Limit: 50})
	if err != nil || total != 1 || len(msgs) != 1 || msgs[0].ID != 51 {
		t.Fatalf("mention all filter total=%d msgs=%+v err=%v", total, msgs, err)
	}
}

func TestGroupAwaitingIgnoresMentionsAll(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		52, f.cids["group"], "77777777", f.base.UnixMilli()+52000*1000,
		`{"text":"@所有人 也@你"}`, `{"42424242":"我","-1":"所有人"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.CID == f.cids["group"] {
			t.Fatalf("mentions-all treated as direct mention: %+v", a)
		}
	}
}

func TestMentionFiltersMatchParsedSemantics(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
		70, f.cids["group"], "77777777", f.base.UnixMilli()+70000*1000,
		`{"attachments":[{"type":1200,"extension":{"markdown":"全员通知 @所有人"}}]}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 2, '')`,
		71, f.cids["group"], "77777777", f.base.UnixMilli()+71000*1000,
		`{"text":"系统消息提到我"}`, `{"`+f.myUID+`":"我"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	total, msgs, err := r.Messages("", Query{MentionsAll: true, Limit: 50})
	if err != nil || total != 2 {
		t.Fatalf("mentions-all total=%d msgs=%+v err=%v", total, msgs, err)
	}
	foundRich := false
	for _, m := range msgs {
		if m.ID == 70 {
			foundRich = true
		}
	}
	if !foundRich {
		t.Fatalf("rich text @所有人 missed: %+v", msgs)
	}
	total, msgs, err = r.Messages("", Query{MentionsMe: true, Limit: 50})
	if err != nil || total != 1 || msgs[0].ID != 4 {
		t.Fatalf("mentions-me total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Search("全员通知", Query{MentionsAll: true, Limit: 50})
	if err != nil || total != 1 || msgs[0].ID != 70 {
		t.Fatalf("search mentions-all total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Search("系统消息提到我", Query{MentionsMe: true, Limit: 50})
	if err != nil || total != 0 || len(msgs) != 0 {
		t.Fatalf("search mentions-me leaked system message total=%d msgs=%+v err=%v", total, msgs, err)
	}
}

func TestAliasOnlyContactUID(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbuser_alias_name VALUES (?, ?)`, "55555555", "小王")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	_, list := r.Contacts("小王", false, 0, 0)
	if len(list) != 1 || list[0].UID != 55555555 || list[0].Name != "小王" {
		t.Fatalf("alias-only contact = %+v", list)
	}
}

func TestContactsAndMembers(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)

	total, all := r.Contacts("", false, 0, 0)
	if total != 3 {
		t.Fatalf("contacts total = %d", total)
	}
	if len(all) != 3 || all[0].UID != 77777777 {
		t.Fatalf("contacts = %+v", all)
	}
	peer := all[0]
	if peer.Name != "张三" || peer.Alias != "阿三" || len(peer.Aliases) != 1 || peer.Aliases[0] != "老张" {
		t.Fatalf("peer contact = %+v", peer)
	}
	if peer.SingleCID != f.cids["single"] || len(peer.Groups) != 1 || peer.Groups[0].CID != f.cids["group"] {
		t.Fatalf("peer relations = %+v", peer)
	}

	for _, q := range []string{"老张", "zhang", "阿三", "77777777"} {
		_, list := r.Contacts(q, false, 0, 0)
		if len(list) != 1 || list[0].UID != 77777777 {
			t.Fatalf("contacts %q = %+v", q, list)
		}
	}
	if total, list := r.Contacts("", true, 0, 0); total != 2 || len(list) != 2 {
		t.Fatalf("contacts no-bots = %+v", list)
	}
	if total, list := r.Contacts("李", false, 1, 0); total != 1 || len(list) != 1 || list[0].Name != "李四" {
		t.Fatalf("contacts limit = %+v", list)
	}
	if total, list := r.Contacts("", false, 1, 1); total != 3 || len(list) != 1 || list[0].UID != all[1].UID {
		t.Fatalf("contacts offset = %d %+v", total, list)
	}
	if total, list := r.Contacts("", false, 1, 9); total != 3 || len(list) != 0 {
		t.Fatalf("contacts offset past end = %d %+v", total, list)
	}

	total, members, err := r.Members(f.cids["group"], "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(members) != 2 || !members[0].IsOwner || members[0].UID != 77777777 {
		t.Fatalf("members = %+v", members)
	}
	owner := members[0]
	if owner.GroupNick != "张三（项目）" || owner.Role != "负责人" || owner.Messages != 25 {
		t.Fatalf("owner member = %+v", owner)
	}
	if members[1].UID != 42424242 || members[1].Messages != 1 {
		t.Fatalf("my member = %+v", members[1])
	}
	total, members, err = r.Members(f.cids["group"], "张三", 0, 0)
	if err != nil || total != 1 || len(members) != 1 || members[0].UID != 77777777 {
		t.Fatalf("members keyword = %+v err=%v", members, err)
	}
	total, members, err = r.Members(f.cids["group"], "", 1, 0)
	if err != nil || total != 2 || len(members) != 1 {
		t.Fatalf("members limit = %+v err=%v", members, err)
	}
	total, members, err = r.Members(f.cids["group"], "", 1, 1)
	if err != nil || total != 2 || len(members) != 1 || members[0].UID == 77777777 {
		t.Fatalf("members offset = %+v err=%v", members, err)
	}
	if total, list, err := r.Members(f.cids["group"], "", 1, 9); err != nil || total != 2 || len(list) != 0 {
		t.Fatalf("members offset past end = %+v err=%v", list, err)
	}
	if _, _, err := r.Members(f.cids["single"], "", 0, 0); err == nil {
		t.Fatal("members accepted a single chat")
	}
	if total, list, err := r.Members("missing", "", 0, 0); err != nil || total != 0 || len(list) != 0 {
		t.Fatalf("members missing = %+v err=%v", list, err)
	}
}

func TestMembersExcludeSystemMessages(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		72, f.cids["group"], "99999999", f.base.UnixMilli()+72000*1000, `{"text":"真实发言"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 2, '')`,
		73, f.cids["group"], "99999999", f.base.UnixMilli()+73000*1000, `{"text":"系统提示"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 2, '')`,
		74, f.cids["group"], "12121212", f.base.UnixMilli()+74000*1000, `{"text":"仅系统记录"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 104, ?, 0, '', '', 0, '')`,
		75, f.cids["group"], "13131313", f.base.UnixMilli()+75000*1000, `{"text":"系统通知"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1202, ?, 0, '', '', 0, '')`,
		76, f.cids["group"], "14141414", f.base.UnixMilli()+76000*1000, `{"text":"系统提示"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	_, members, err := r.Members(f.cids["group"], "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	byUID := map[int64]Member{}
	for _, m := range members {
		byUID[m.UID] = m
	}
	if m, ok := byUID[99999999]; !ok || m.Messages != 1 {
		t.Fatalf("system message counted as speech: %+v", byUID[99999999])
	}
	if _, ok := byUID[12121212]; ok {
		t.Fatalf("system-only sender listed as member: %+v", members)
	}
	if _, ok := byUID[13131313]; ok {
		t.Fatalf("system notification sender listed as member: %+v", members)
	}
	if _, ok := byUID[14141414]; ok {
		t.Fatalf("system prompt sender listed as member: %+v", members)
	}
}

func TestUnknownSingleContactNotBot(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	unknown := f.myUID + ":12345678"
	insert(t, db, `INSERT INTO tbconversation VALUES (?, 1, '', 2, ?, ?, 0, 0, 0, 0, '', 1)`,
		unknown, f.base.UnixMilli()-2000, f.base.UnixMilli())
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	total, convs, err := r.Conversations(ConvQuery{NoBots: true, Limit: 50})
	if err != nil || total != 4 {
		t.Fatalf("no-bots total=%d convs=%+v err=%v", total, convs, err)
	}
	found := false
	for _, c := range convs {
		if c.CID == unknown {
			found = !c.IsBot
		}
	}
	if !found {
		t.Fatalf("unknown contact treated as bot: %+v", convs)
	}
}

func TestStats(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)
	st := r.Stats()
	if st.Conversations != 4 || st.Users != 4 || st.Messages != 37 {
		t.Fatalf("stats = %+v", st)
	}
	if st.LatestMessageTime != f.base.UnixMilli()+37000*1000 || st.LatestMessageAt == "" {
		t.Fatalf("stats latest = %+v", st)
	}
	if r.MyUID() != f.myUID || r.Path() == "" {
		t.Fatalf("reader identity uid=%q path=%q", r.MyUID(), r.Path())
	}
}

func TestContactsOutputFields(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)
	_, list := r.Contacts("老张", false, 0, 0)
	if len(list) != 1 {
		t.Fatalf("contacts = %+v", list)
	}
	b, err := json.Marshal(list[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"uid": true, "name": true, "alias": true, "aliases": true, "single_cid": true, "groups": true}
	for name := range fields {
		if !allowed[name] {
			t.Fatalf("contact JSON has unexpected field %q: %s", name, b)
		}
	}
	for _, name := range []string{"nick", "pinyin", "is_bot", "mobile", "email"} {
		if _, ok := fields[name]; ok {
			t.Fatalf("contact JSON has %q: %s", name, b)
		}
	}
}

func TestMentionFilterPagesWhileStreaming(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, mid := range []int{90, 91, 92, 93} {
		text := `{"text":"请回复"}`
		if mid == 91 {
			text = `{"text":"请回复 [图片]"}`
		}
		insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
			mid, f.cids["group"], "77777777", f.base.UnixMilli()+(40000+int64(mid))*1000,
			text, `{"`+f.myUID+`":"我"}`)
	}
	imgPath := filepath.Join(filepath.Dir(f.path), "mention.png")
	if err := os.WriteFile(imgPath, []byte(strings.Repeat("x", 1024)), 0o644); err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO im_image_info VALUES (9, ?, 91, ?, ?, 2)`,
		f.cids["group"], "https://example.com/mention.png", imgPath)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)

	total, msgs, err := r.Messages("", Query{MentionsMe: true, Limit: 1})
	if err != nil || total != 5 || len(msgs) != 1 || msgs[0].ID != 93 {
		t.Fatalf("cross mentions page total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Messages("", Query{MentionsMe: true, Limit: 1, Offset: 1})
	if err != nil || total != 5 || len(msgs) != 1 || msgs[0].ID != 92 {
		t.Fatalf("cross mentions offset total=%d msgs=%+v err=%v", total, msgs, err)
	}
	total, msgs, err = r.Messages(f.cids["group"], Query{MentionsMe: true, Limit: 2, Offset: 1})
	if err != nil || total != 4 || len(msgs) != 2 || msgs[0].ID != 91 || msgs[1].ID != 92 {
		t.Fatalf("single mentions page total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if len(msgs) > 0 && (msgs[0].ImageInfo == nil || !msgs[0].ImageInfo.Cached) {
		t.Fatalf("returned mention missing image info: %+v", msgs[0].ImageInfo)
	}
	total, msgs, err = r.Messages(f.cids["group"], Query{MentionsMe: true, Limit: 0, Offset: 1})
	if err != nil || total != 4 || len(msgs) != 3 || msgs[0].ID != 90 || msgs[2].ID != 92 {
		t.Fatalf("single mentions unlimited total=%d msgs=%+v err=%v", total, msgs, err)
	}
}

func TestMentionScanDoesNotCacheScannedQuotes(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	at := f.base.UnixMilli() + 60000*1000
	for i := 0; i < 40; i++ {
		src := 1000 + i
		insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
			src, f.cids["group"], "77777777", at+int64(i)*2000, `{"text":"原始消息"}`)
		insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 3100, ?, 0, '', '', 0, ?)`,
			2000+i, f.cids["group"], "77777777", at+int64(i)*2000+1000, `{"text":"回复"}`,
			`{"topicSourceMsgId":"`+strconv.Itoa(src)+`","topicSourceCid":"`+f.cids["group"]+`"}`)
	}
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		5000, f.cids["group"], "77777777", at+100000, `{"text":"被引用正文"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 3100, ?, 0, ?, '', 0, ?)`,
		5001, f.cids["group"], "77777777", at+101000, `{"text":"回复引用"}`, `{"`+f.myUID+`":"我"}`,
		`{"topicSourceMsgId":"5000","topicSourceCid":"`+f.cids["group"]+`"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	cross := openFixture(t, f)
	total, msgs, err := cross.Messages("", Query{MentionsMe: true, Limit: 1})
	if err != nil || total != 2 || len(msgs) != 1 || msgs[0].ID != 5001 {
		t.Fatalf("cross mentions page total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if msgs[0].Quote == nil || msgs[0].Quote.Text != "被引用正文" {
		t.Fatalf("returned quote = %+v", msgs[0].Quote)
	}
	if got := len(cross.quoteCache); got > len(msgs) {
		t.Fatalf("quote cache grew with scanned rows: %d entries", got)
	}
	if got := cross.quoteLookups; got != len(msgs) {
		t.Fatalf("quote lookups = %d, want only returned %d", got, len(msgs))
	}

	single := openFixture(t, f)
	total, msgs, err = single.Messages(f.cids["group"], Query{MentionsMe: true, Limit: 1})
	if err != nil || total != 1 || len(msgs) != 1 || msgs[0].ID != 5001 {
		t.Fatalf("single mentions page total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if msgs[0].Quote == nil || msgs[0].Quote.Text != "被引用正文" {
		t.Fatalf("returned quote = %+v", msgs[0].Quote)
	}
	if got := len(single.quoteCache); got > len(msgs) {
		t.Fatalf("quote cache grew with scanned rows: %d entries", got)
	}
	if got := single.quoteLookups; got != len(msgs) {
		t.Fatalf("quote lookups = %d, want only returned %d", got, len(msgs))
	}
}

func TestAwaitingIgnoresSystemMessageAsReply(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
		"g9", "新群", f.base.UnixMilli(), f.base.UnixMilli()+92000*1000)
	mentionAt := f.base.UnixMilli() + 90000*1000
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		90, "g9", "77777777", mentionAt, `{"text":"@我 请回复"}`, `{"`+f.myUID+`":"我"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 102, ?, 0, '', '', 2, '')`,
		91, "g9", f.myUID, mentionAt+1000, `{"text":"系统记录"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	if r.HasSpoken("g9") {
		t.Fatal("system record counted as speech")
	}
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range list {
		if a.CID == "g9" && a.LastMID == 90 {
			found = true
		}
	}
	if !found {
		t.Fatalf("system message treated as my reply: %+v", list)
	}
}

func TestAwaitingOrdersSameTimestampByMID(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	at := f.base.UnixMilli() + 91000*1000
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		95, f.cids["group"], f.myUID, at, `{"text":"我先发言"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		96, f.cids["group"], "77777777", at, `{"text":"@我 后提及"}`, `{"`+f.myUID+`":"我"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range list {
		if a.CID == f.cids["group"] && a.LastMID == 96 {
			found = true
		}
	}
	if !found {
		t.Fatalf("same-timestamp later mention missed: %+v", list)
	}
}

func TestSearchAndAwaitingRetainQuoteCache(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	insert(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
		"g8", "引用群", f.base.UnixMilli(), f.base.UnixMilli()+98000*1000)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		6000, "g8", "77777777", f.base.UnixMilli()+96000*1000, `{"text":"缓存原文"}`)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 3100, ?, 0, ?, '', 0, ?)`,
		6001, "g8", "77777777", f.base.UnixMilli()+97000*1000, `{"text":"回复引用"}`, `{"`+f.myUID+`":"我"}`,
		`{"topicSourceMsgId":"6000","topicSourceCid":"g8"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	search := openFixture(t, f)
	total, msgs, err := search.Search("缓存原文", Query{Limit: 50})
	if err != nil || total != 2 || len(msgs) != 2 || msgs[0].ID != 6001 || msgs[1].ID != 6000 {
		t.Fatalf("search quote total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if search.quoteLookups == 0 || len(search.quoteCache) == 0 {
		t.Fatalf("search lost quote cache: lookups=%d cache=%d", search.quoteLookups, len(search.quoteCache))
	}

	awaiting := openFixture(t, f)
	list, err := awaiting.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range list {
		if a.CID == "g8" && a.LastMID == 6001 && strings.Contains(a.LastText, "缓存原文") {
			found = true
		}
	}
	if !found {
		t.Fatalf("awaiting quote missing: %+v", list)
	}
	if awaiting.quoteLookups == 0 || len(awaiting.quoteCache) == 0 {
		t.Fatalf("awaiting lost quote cache: lookups=%d cache=%d", awaiting.quoteLookups, len(awaiting.quoteCache))
	}
}

func TestSameTimestampOrdersByMidAcrossPages(t *testing.T) {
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
		`CREATE TABLE tbmsg_000 (mid INTEGER, cid TEXT, senderId INTEGER, createdAt INTEGER, contentType INTEGER,
			content TEXT, recallStatus INTEGER, atIds TEXT, attachments TEXT, creatorType INTEGER, extension TEXT)`,
		`INSERT INTO tbconversation VALUES ('c1', 1, '单聊', 2, 0, 5000, 0, 0, 0, 0, '', 1)`,
		`INSERT INTO tbconversation VALUES ('c2', 2, '群聊', 2, 0, 5000, 0, 0, 0, 0, '', 1)`,
	} {
		insert(t, db, q)
	}
	at := `{"42424242":"我"}`
	for _, m := range []struct {
		mid          int
		cid          string
		content, ats string
	}{
		{1, "c1", `{"text":"一"}`, at},
		{2, "c1", `{"text":"二"}`, ""},
		{3, "c1", `{"text":"三"}`, at},
		{4, "c2", `{"text":"四"}`, ""},
		{5, "c2", `{"text":"五"}`, ""},
	} {
		insert(t, db, `INSERT INTO tbmsg_000 VALUES (?, ?, 1, 5000, 1, ?, 0, ?, '', 0, '')`, m.mid, m.cid, m.content, m.ats)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, fixture{path: path, myUID: "42424242"})

	if total, msgs, err := r.Messages("c1", Query{Limit: 2}); err != nil || total != 3 || len(msgs) != 2 || msgs[0].ID != 2 || msgs[1].ID != 3 {
		t.Fatalf("single newest page total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if total, msgs, err := r.Messages("c1", Query{Limit: 2, Offset: 2}); err != nil || total != 3 || len(msgs) != 1 || msgs[0].ID != 1 {
		t.Fatalf("single older page total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if total, msgs, err := r.Messages("", Query{Limit: 3}); err != nil || total != 5 || len(msgs) != 3 || msgs[0].ID != 5 || msgs[1].ID != 4 || msgs[2].ID != 3 {
		t.Fatalf("cross page total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if total, msgs, err := r.Messages("c1", Query{MentionsMe: true, Limit: 1}); err != nil || total != 2 || len(msgs) != 1 || msgs[0].ID != 3 {
		t.Fatalf("single mention newest total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if total, msgs, err := r.Messages("c1", Query{MentionsMe: true, Limit: 1, Offset: 1}); err != nil || total != 2 || len(msgs) != 1 || msgs[0].ID != 1 {
		t.Fatalf("single mention older total=%d msgs=%+v err=%v", total, msgs, err)
	}
	if total, msgs, err := r.Messages("", Query{MentionsMe: true, Limit: 1}); err != nil || total != 2 || len(msgs) != 1 || msgs[0].ID != 3 {
		t.Fatalf("cross mention total=%d msgs=%+v err=%v", total, msgs, err)
	}
}

func TestRichTextQuoteResolvesFullOriginal(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	orig := "要上线的数据集：\nAlphaGenomeAtlas：/mnt/download/AlphaGenomeAtlas\nVarisk：/mnt/genos100-new/integrated_expansion_20261109_v1/dataset.parquet"
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		110, f.cids["group"], "77777777", f.base.UnixMilli()+110000,
		`{"text":`+strconv.Quote(orig)+`}`)
	md := "> ###### 张三\n> 要上线的数据集：\n> AlphaGenomeAtlas：/mnt/download/AlphaGenomeAtlas\n> Varisk：...\n\n---------------\n#### 请核对列表"
	ext := `{"markdown":` + strconv.Quote(md) + `,"md_original_mid":"110","md_original_cid":"` + f.cids["group"] + `"}`
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
		111, f.cids["group"], "77777777", f.base.UnixMilli()+111000,
		`{"attachments":[{"type":1200,"extension":`+strconv.Quote(ext)+`}]}`)
	missing := `{"markdown":"> ###### 张三\n> 回退片段\n\n---------------\n#### 回退","md_original_mid":"999999","md_original_cid":"` + f.cids["group"] + `"}`
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
		112, f.cids["group"], "77777777", f.base.UnixMilli()+112000,
		`{"attachments":[{"type":1200,"extension":`+strconv.Quote(missing)+`}]}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	defer r.Close()
	_, msgs, err := r.Messages(f.cids["group"], Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]Message{}
	for _, m := range msgs {
		byID[m.ID] = m
	}
	wantFull := "> 要上线的数据集：\n> AlphaGenomeAtlas：/mnt/download/AlphaGenomeAtlas\n> Varisk：/mnt/genos100-new/integrated_expansion_20261109_v1/dataset.parquet\n\n#### 请核对列表"
	if got := byID[111].Text; got != wantFull {
		t.Fatalf("rich text quote = %q, want %q", got, wantFull)
	}
	if got, want := byID[112].Text, "> 回退片段\n\n#### 回退"; got != want {
		t.Fatalf("missing original fallback = %q, want %q", got, want)
	}
	total, hits, err := r.Search("integrated_expansion_20261109_v1", Query{Limit: 50})
	if err != nil || total != 2 || len(hits) != 2 {
		t.Fatalf("search full rich quote total=%d hits=%+v err=%v", total, hits, err)
	}
	total, hits, err = r.Search("Varisk：...", Query{Limit: 50})
	if err != nil || total != 0 || len(hits) != 0 {
		t.Fatalf("search stale rich quote snippet total=%d hits=%+v err=%v", total, hits, err)
	}
}

func TestAwaitingReplyFiltersNoise(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	conv := func(cid, title string, last int64) {
		insert(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
			cid, title, f.base.UnixMilli(), last)
	}
	ms := func(offset int64) int64 { return f.base.UnixMilli() + offset*1000 }
	at := `{"42424242":"我"}`
	conv("reacted-me", "我回应过", ms(120000))
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, ?)`,
		201, "reacted-me", "77777777", ms(120000), `{"text":"@你 请确认"}`, at,
		`{"interaction":{"emotionCount":1,"sampleEmotions":[{"name":"OK","count":1,"uids":[42424242]}]}}`)
	conv("reacted-other", "别人回应过", ms(120000))
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, ?)`,
		202, "reacted-other", "77777777", ms(120000), `{"text":"@你 请确认"}`, at,
		`{"interaction":{"emotionCount":1,"sampleEmotions":[{"name":"OK","count":1,"uids":[99999999]}]}}`)
	conv("card-mention", "卡片提醒", ms(120000))
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2950, ?, 0, ?, '', 0, ?)`,
		203, "card-mention", "77777777", ms(120000),
		`{"attachments":[{"type":2950,"extension":{"LastMessageI18n":{"zh_CN":"日程提醒"}}}]}`, at,
		`{"biz_custom_title":"日程提醒"}`)
	conv("bot-sender", "机器人@我", ms(120000))
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		204, "bot-sender", "88888888", ms(120000), `{"text":"@你 自动通知"}`, at)
	old := f.base.UnixMilli() - 8*24*3600*1000
	conv("old-mention", "旧@我", old)
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, ?, '', 0, '')`,
		205, "old-mention", "77777777", old, `{"text":"@你 旧消息"}`, at)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	defer r.Close()
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	byCID := map[string]Awaiting{}
	for _, a := range list {
		byCID[a.CID] = a
	}
	if _, ok := byCID["reacted-other"]; !ok {
		t.Fatalf("awaiting filtered by another user's reaction: %+v", list)
	}
	for _, cid := range []string{"reacted-me", "card-mention", "bot-sender", "old-mention"} {
		if _, ok := byCID[cid]; ok {
			t.Fatalf("awaiting leaked %s: %+v", cid, list)
		}
	}
	total, convs, err := r.Conversations(ConvQuery{AwaitingReply: true, AwaitingSince: "all", IncludeArchived: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	foundOld := false
	for _, c := range convs {
		if c.CID == "old-mention" {
			foundOld = true
		}
		if c.CID == "reacted-me" || c.CID == "card-mention" || c.CID == "bot-sender" {
			t.Fatalf("awaiting all leaked noise %s: %+v", c.CID, convs)
		}
	}
	if !foundOld || total == 0 {
		t.Fatalf("awaiting all missing old mention total=%d convs=%+v", total, convs)
	}
	if _, _, err := r.Conversations(ConvQuery{AwaitingReply: true, AwaitingSince: "nonsense"}); err == nil {
		t.Fatal("invalid awaiting-since accepted")
	}
}

func TestIncludeRecalledMessagesSearchAndAround(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)
	defer r.Close()
	_, msgs, err := r.Messages(f.cids["single"], Query{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.ID == 3 || m.RecallStatus != 0 {
			t.Fatalf("default messages exposed recalled: %+v", msgs)
		}
	}
	_, msgs, err = r.Messages(f.cids["single"], Query{Limit: 50, IncludeRecalled: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range msgs {
		if m.ID == 3 {
			found = m.RecallStatus == 1 && m.Text == "这条已撤回"
		}
	}
	if !found {
		t.Fatalf("include-recalled messages missing recalled row: %+v", msgs)
	}
	if total, hits, err := r.Search("这条已撤回", Query{Limit: 50}); err != nil || total != 0 || len(hits) != 0 {
		t.Fatalf("default search exposed recalled total=%d hits=%+v err=%v", total, hits, err)
	}
	if total, hits, err := r.Search("这条已撤回", Query{Limit: 50, IncludeRecalled: true}); err != nil || total != 1 || len(hits) != 1 || hits[0].ID != 3 {
		t.Fatalf("include-recalled search total=%d hits=%+v err=%v", total, hits, err)
	}
	if _, _, err := r.Around(f.cids["single"], 3, 1, false); err == nil {
		t.Fatal("default around exposed recalled message")
	}
	total, around, err := r.AroundRecalled(f.cids["single"], 3, 1, false, true)
	if err != nil || len(around) != 3 {
		t.Fatalf("include-recalled around total=%d msgs=%+v err=%v", total, around, err)
	}
	found = false
	for _, m := range around {
		if m.ID == 3 && m.RecallStatus == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("include-recalled around missing recalled anchor: %+v", around)
	}
}

func TestRichTextNestedQuoteAndMentionExpansion(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	base := f.base.UnixMilli() + 130000
	tail := "尾部标记NESTED"
	orig := "完整原文：" + strings.Repeat("甲", 110) + tail
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		120, f.cids["group"], "77777777", base, `{"text":`+strconv.Quote(orig)+`}`)
	mdB := "> ###### 张三\n> 完整原文：甲甲\n\n---------------\n#### B正文"
	extB := `{"markdown":` + strconv.Quote(mdB) + `,"md_original_mid":"120","md_original_cid":"` + f.cids["group"] + `"}`
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, ?, '', 0, '')`,
		121, f.cids["group"], "77777777", base+1000,
		`{"attachments":[{"type":1200,"extension":`+strconv.Quote(extB)+`}]}`, `{"`+f.myUID+`":"我"}`)
	mdC := "> ###### 张三\n> 完整原文：甲甲\n\n---------------\n#### C正文"
	extC := `{"markdown":` + strconv.Quote(mdC) + `,"md_original_mid":"121","md_original_cid":"` + f.cids["group"] + `"}`
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
		122, f.cids["group"], "77777777", base+2000,
		`{"attachments":[{"type":1200,"extension":`+strconv.Quote(extC)+`}]}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	defer r.Close()
	_, msgs, err := r.Messages(f.cids["group"], Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]Message{}
	for _, m := range msgs {
		byID[m.ID] = m
	}
	if !strings.Contains(byID[122].Text, tail) || !strings.Contains(byID[122].Text, "#### B正文") || !strings.Contains(byID[122].Text, "#### C正文") {
		t.Fatalf("nested rich quote text = %q", byID[122].Text)
	}
	if total, hits, err := r.Search(tail, Query{Limit: 50}); err != nil || total != 3 || len(hits) != 3 {
		t.Fatalf("nested rich quote search total=%d hits=%+v err=%v", total, hits, err)
	}
	mentionReader := openFixture(t, f)
	defer mentionReader.Close()
	_, mentions, err := mentionReader.Messages("", Query{MentionsMe: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	foundMention := false
	for _, m := range mentions {
		if m.ID == 121 && strings.Contains(m.Text, tail) {
			foundMention = true
		}
	}
	if !foundMention {
		t.Fatalf("mentions rich quote = %+v", mentions)
	}
}

func TestAwaitingSkipsCardsAndKeepsVoice(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	at := `{"` + f.myUID + `":"我"}`
	now := f.base.UnixMilli() + 140000
	add := func(cid, title string, offset int64, mid int, ct int64, content, ext string) {
		insert(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
			cid, title, now, now+offset)
		insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, 0, ?, '', 0, '')`,
			mid, cid, "77777777", now+offset, ct, content, at, ext)
	}
	add("card1201", "交互卡片", 1000, 300, 1201,
		`{"attachments":[{"type":1201,"extension":{"markdown":"按钮操作"}}]}`, "")
	add("workcard", "工作通知", 2000, 301, CTWorkCard,
		`{"attachments":[{"type":300,"extension":{"h_tl":"日志","b_tl":"张三的日报"}}]}`, "")
	add("voice", "语音消息", 3000, 302, CTWorkCard,
		`{"attachments":[{"type":300,"extension":{}}]}`, "")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	defer r.Close()
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	byCID := map[string]Awaiting{}
	for _, a := range list {
		byCID[a.CID] = a
	}
	if _, ok := byCID["card1201"]; ok {
		t.Fatalf("awaiting leaked card1201: %+v", list)
	}
	if _, ok := byCID["workcard"]; ok {
		t.Fatalf("awaiting leaked workcard: %+v", list)
	}
	if _, ok := byCID["voice"]; !ok {
		t.Fatalf("awaiting dropped voice: %+v", list)
	}
	if _, _, err := r.Conversations(ConvQuery{AwaitingSince: "nonsense", Limit: 50}); err == nil {
		t.Fatal("invalid awaiting-since accepted without awaiting-reply")
	}
	if _, _, err := r.Conversations(ConvQuery{AwaitingSince: "all", Limit: 50}); err != nil {
		t.Fatalf("awaiting-since all rejected without awaiting-reply: %v", err)
	}
}

func TestRichTextQuoteDoesNotLeakMentions(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	const cid = "g-quote-mention"
	now := f.base.UnixMilli() + 60000*1000
	insert(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
		cid, "引用提及群", now, now)
	originalKeyword := "QUOTE_ORIG_ONLY_9527"
	ownTail := "OWN_TAIL_888"
	orig := "引用原文" + originalKeyword + strings.Repeat("甲", 120) + " @所有人"
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		145, cid, "77777777", now-2000, `{"text":`+strconv.Quote(orig)+`}`)
	md := "> ###### 张三\n> 引用原文\n\n---------------\n#### " + ownTail
	ext := `{"markdown":` + strconv.Quote(md) + `,"md_original_mid":"145","md_original_cid":"` + cid + `"}`
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, ?, '', 0, '')`,
		146, cid, "77777777", now-1000,
		`{"attachments":[{"type":1200,"extension":`+strconv.Quote(ext)+`}]}`,
		`{"`+f.myUID+`":"我"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	_, msgs, err := r.Messages(cid, Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var target *Message
	for i := range msgs {
		if msgs[i].ID == 146 {
			target = &msgs[i]
		}
	}
	if target == nil {
		t.Fatalf("missing rich quote message: %+v", msgs)
	}
	if !target.MentionsMe || target.MentionsAll {
		t.Fatalf("rich quote mentions = me:%v all:%v text:%q", target.MentionsMe, target.MentionsAll, target.Text)
	}
	if !strings.Contains(target.Text, originalKeyword) || !strings.Contains(target.Text, ownTail) {
		t.Fatalf("rich quote text not expanded: %q", target.Text)
	}
	_, allMentions, err := r.Messages("", Query{MentionsAll: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range allMentions {
		if m.ID == 146 {
			t.Fatalf("rich quote leaked mentions-all: %+v", m)
		}
	}
	_, meMentions, err := r.Messages("", Query{MentionsMe: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	foundMe := false
	for _, m := range meMentions {
		if m.ID == 146 {
			foundMe = strings.Contains(m.Text, originalKeyword) && strings.Contains(m.Text, ownTail)
		}
	}
	if !foundMe {
		t.Fatalf("mentions-me rich quote missing or unexpanded: %+v", meMentions)
	}
	total, hits, err := r.Search(originalKeyword, Query{MentionsMe: true, Limit: 50})
	if err != nil || total != 1 || len(hits) != 1 || hits[0].ID != 146 {
		t.Fatalf("search mentions-me rich quote total=%d hits=%+v err=%v", total, hits, err)
	}
	total, hits, err = r.Search(ownTail, Query{MentionsAll: true, Limit: 50})
	if err != nil || total != 0 || len(hits) != 0 {
		t.Fatalf("search mentions-all leaked rich quote total=%d hits=%+v err=%v", total, hits, err)
	}
	total, hits, err = r.Search(ownTail, Query{MentionsMe: true, Limit: 50})
	if err != nil || total != 1 || len(hits) != 1 || hits[0].ID != 146 {
		t.Fatalf("search mentions-me own tail total=%d hits=%+v err=%v", total, hits, err)
	}
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	foundAwaiting := false
	for _, a := range list {
		if a.CID == cid && a.LastMID == 146 {
			foundAwaiting = true
		}
	}
	if !foundAwaiting {
		t.Fatalf("awaiting dropped rich quote mention: %+v", list)
	}
}

func TestRichTextQuoteMentionDetectionExcludesQuotedSnippet(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	const cid = "g-quote-snippet"
	now := f.base.UnixMilli() + 150000
	insert(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
		cid, "引用片段群", now, now)
	md := "> ###### 张三\n> 大家注意 @所有人\n\n---------------\n#### 请确认"
	ext := `{"markdown":` + strconv.Quote(md) + `,"md_original_mid":"999999","md_original_cid":"` + cid + `"}`
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, ?, '', 0, '')`,
		600, cid, "77777777", now,
		`{"attachments":[{"type":1200,"extension":`+strconv.Quote(ext)+`}]}`,
		`{"`+f.myUID+`":"我"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	defer r.Close()
	_, msgs, err := r.Messages(cid, Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("messages = %+v", msgs)
	}
	m := msgs[0]
	if !m.MentionsMe || m.MentionsAll {
		t.Fatalf("quoted snippet mention leaked: me:%v all:%v text:%q", m.MentionsMe, m.MentionsAll, m.Text)
	}
	if !strings.Contains(m.Text, "@所有人") || !strings.Contains(m.Text, "请确认") {
		t.Fatalf("rich text body = %q", m.Text)
	}
	if _, all, err := r.Messages("", Query{MentionsAll: true, Limit: 100}); err != nil {
		t.Fatal(err)
	} else {
		for _, item := range all {
			if item.ID == 600 {
				t.Fatalf("mentions-all leaked quoted snippet: %+v", all)
			}
		}
	}
	if total, hits, err := r.Search("请确认", Query{MentionsAll: true, Limit: 50}); err != nil || total != 0 || len(hits) != 0 {
		t.Fatalf("search mentions-all leaked quoted snippet total=%d hits=%+v err=%v", total, hits, err)
	}
	if total, hits, err := r.Search("请确认", Query{MentionsMe: true, Limit: 50}); err != nil || total != 1 || len(hits) != 1 || hits[0].ID != 600 {
		t.Fatalf("search mentions-me rich quote total=%d hits=%+v err=%v", total, hits, err)
	}
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range list {
		if a.CID == cid && a.LastMID == 600 {
			found = true
		}
	}
	if !found {
		t.Fatalf("awaiting missing quoted-snippet mention: %+v", list)
	}
}

func TestAwaitingSkipsNoiseAndKeepsOlderCandidate(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	at := `{"` + f.myUID + `":"我"}`
	now := f.base.UnixMilli() + 160000
	reaction := `{"interaction":{"emotionCount":1,"sampleEmotions":[{"name":"OK","count":1,"uids":[` + f.myUID + `]}]}}`
	cardContent := `{"attachments":[{"type":2950,"extension":{"LastMessageI18n":{"zh_CN":"日程提醒"}}}]}`
	conv := func(cid string, typ int, last int64) {
		insert(t, db, `INSERT INTO tbconversation VALUES (?, ?, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
			cid, typ, "", now-10000, last)
	}
	msg := func(mid int, cid, sender string, created int64, ct int, content, ats, ext string) {
		insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, 0, ?, '', 0, ?)`,
			mid, cid, sender, created, ct, content, ats, ext)
	}
	conv("g-mask", 2, now-500)
	msg(610, "g-mask", "77777777", now-3000, 1, `{"text":"@你 旧问题请回复"}`, at, "")
	msg(611, "g-mask", "77777777", now-2000, 2950, cardContent, at, `{"biz_custom_title":"日程提醒"}`)
	msg(612, "g-mask", "88888888", now-1000, 1, `{"text":"@你 机器人通知"}`, at, "")
	msg(613, "g-mask", "77777777", now-500, 1, `{"text":"@你 已看"}`, at, reaction)
	conv("g-only-noise", 2, now-500)
	msg(620, "g-only-noise", "77777777", now-500, 2950, cardContent, at, `{"biz_custom_title":"日程提醒"}`)
	singleMask := f.myUID + ":99999999"
	conv(singleMask, 1, now-500)
	msg(630, singleMask, "99999999", now-3000, 1, `{"text":"旧单聊请回复"}`, "", "")
	msg(631, singleMask, "99999999", now-2000, 2950, cardContent, "", "")
	msg(632, singleMask, "88888888", now-1000, 1, `{"text":"机器人插话"}`, "", "")
	msg(633, singleMask, "99999999", now-500, 1, `{"text":"已看"}`, "", reaction)
	singleMine := f.myUID + ":55555555"
	conv(singleMine, 1, now-500)
	msg(640, singleMine, "55555555", now-2000, 1, `{"text":"需要处理"}`, "", "")
	msg(641, singleMine, f.myUID, now-1000, 1201, `{"attachments":[{"type":1201,"extension":{"markdown":"已处理"}}]}`, "", "")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	defer r.Close()
	list, err := r.AwaitingReplies()
	if err != nil {
		t.Fatal(err)
	}
	byCID := map[string]Awaiting{}
	for _, a := range list {
		byCID[a.CID] = a
	}
	if a, ok := byCID["g-mask"]; !ok || a.LastMID != 610 || a.Reason != "群里@我未回复" {
		t.Fatalf("group awaiting noise masking: %+v", list)
	}
	if a, ok := byCID[singleMask]; !ok || a.LastMID != 630 || a.Reason != "单聊未回复" {
		t.Fatalf("single awaiting noise masking: %+v", list)
	}
	for _, cid := range []string{"g-only-noise", singleMine} {
		if _, ok := byCID[cid]; ok {
			t.Fatalf("awaiting leaked %s: %+v", cid, list)
		}
	}
}

func TestNestedNormalQuoteExpandsThroughRichText(t *testing.T) {
	f := buildFixture(t)
	db, err := sqlitex.Open(f.path, "")
	if err != nil {
		t.Fatal(err)
	}
	const cid = "g-nested-normal"
	now := f.base.UnixMilli() + 170000
	insert(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 2, ?, ?, 0, 0, 0, 0, '', 1)`,
		cid, "嵌套普通引用群", now, now)
	const tail = "NESTED_TAIL_999"
	orig := "NORMAL_NESTED_A_777 完整原文" + strings.Repeat("甲", 120) + " " + tail
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, '')`,
		700, cid, "77777777", now-2000, `{"text":`+strconv.Quote(orig)+`}`)
	quotePayload := `{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":"B引用回复"}}]}}]}}}]}`
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 3100, ?, 0, '', '', 0, ?)`,
		701, cid, "77777777", now-1000, quotePayload,
		`{"topicSourceMsgId":"700","topicSourceCid":"`+cid+`"}`)
	md := "> ###### 张三\n> 旧片段\n\n---------------\n#### C引用回复"
	extC := `{"markdown":` + strconv.Quote(md) + `,"md_original_mid":"701","md_original_cid":"` + cid + `"}`
	insert(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
		702, cid, "77777777", now,
		`{"attachments":[{"type":1200,"extension":`+strconv.Quote(extC)+`}]}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := openFixture(t, f)
	defer r.Close()
	_, msgs, err := r.Messages(cid, Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var target, normal *Message
	for i := range msgs {
		switch msgs[i].ID {
		case 702:
			target = &msgs[i]
		case 701:
			normal = &msgs[i]
		}
	}
	if target == nil || normal == nil {
		t.Fatalf("missing nested quote messages: %+v", msgs)
	}
	for _, want := range []string{"NORMAL_NESTED_A_777", tail, "B引用回复", "C引用回复"} {
		if !strings.Contains(target.Text, want) {
			t.Fatalf("nested normal quote missing %q: %q", want, target.Text)
		}
	}
	if normal.Quote == nil || normal.Quote.Text != orig || !strings.Contains(normal.Text, tail) {
		t.Fatalf("normal quote should keep full text: %+v text=%q", normal.Quote, normal.Text)
	}
	total, hits, err := r.Search(tail, Query{Limit: 50})
	if err != nil || total != 3 || len(hits) != 3 {
		t.Fatalf("nested normal quote search total=%d hits=%+v err=%v", total, hits, err)
	}
	seen := map[int64]bool{}
	for _, h := range hits {
		seen[h.ID] = true
	}
	for _, id := range []int64{700, 701, 702} {
		if !seen[id] {
			t.Fatalf("nested normal quote search missing %d: %+v", id, hits)
		}
	}
}
