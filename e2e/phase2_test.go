package e2e_test

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func setupPhase2(t *testing.T) (string, string) {
	t.Helper()
	home, dataDir := setupFeature(t)
	now := time.Now().UnixMilli() + 5_000_000
	mutateSource(t, home, dataDir, func(db *sql.DB) {
		conv := func(cid, title string, at int64) {
			execSQL(t, db, `INSERT INTO tbconversation VALUES (?, 2, ?, 3, ?, ?, 0, 0, 0, 0, '', 1)`,
				cid, title, at, at)
		}
		insert := func(mid int64, cid, sender string, created int64, ct int64, content, ext string) {
			execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, ?, ?, 0, '', '', 0, ?)`,
				mid, cid, sender, created, ct, content, ext)
		}
		text := func(mid int64, cid string, created int64, body string) {
			insert(mid, cid, "77777777", created, 1, `{"text":`+quoteJSON(body)+`}`, "")
		}
		quotePayload := func(body string) string {
			return `{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":` + quoteJSON(body) + `}}]}}]}}}]}`
		}
		quoteExt := func(target int64, cid string) string {
			return `{"topicSourceMsgId":"` + strconv.FormatInt(target, 10) + `","topicSourceCid":"` + cid + `"}`
		}
		card := func(mid int64, cid string, created int64, title, body string) {
			content := `{"attachments":[{"type":2950,"extension":{"LastMessageI18n":{"zh_CN":` + quoteJSON(body) + `}}}]}`
			ext := `{"biz_custom_title":` + quoteJSON(title) + `,"biz_custom_desc":` + quoteJSON(body) + `,"biz_custom_action_url":"https://example.com/card"}`
			insert(mid, cid, "77777777", created, 2950, content, ext)
		}
		rich := func(mid int64, cid string, created int64, body string) {
			content := `{"attachments":[{"type":1200,"extension":{"markdown":` + quoteJSON(body) + `}}]}`
			insert(mid, cid, "77777777", created, 1200, content, "")
		}
		file := func(mid int64, cid string, created int64, name string) {
			content := `{"attachments":[{"type":501,"url":"https://example.com/f","size":10,"extension":{"f_name":` + quoteJSON(name) + `,"f_size":10,"f_type":"pdf"}}]}`
			insert(mid, cid, "77777777", created, 501, content, "")
		}

		conv("gsearch", "搜索语义群", now)
		text(1, "gsearch", now+1000, "CTXKEY 第一段")
		text(2, "gsearch", now+2000, "中间段")
		text(3, "gsearch", now+3000, "CTXKEY 第三段")
		text(4, "gsearch", now+4000, "结尾段")
		text(5, "gsearch", now+5000, "ALPHA_ONLY 部署")
		text(6, "gsearch", now+6000, "BETA_ONLY 回滚")
		text(7, "gsearch", now+7000, "KINDMATCH 文本")
		rich(8, "gsearch", now+8000, "KINDMATCH 富文本")
		file(9, "gsearch", now+9000, "KINDMATCH 报告.pdf")
		card(10, "gsearch", now+10000, "KINDMATCH 卡片标题", "KINDMATCH 卡片")
		insert(11, "gsearch", "77777777", now+11000, 3100, quotePayload("KINDMATCH 引用"), quoteExt(7, "gsearch"))
		insert(12, "gsearch", "77777777", now+12000, 2, `{"text":""}`, "")
		text(9000, "g1", now+13000, strings.Repeat("长", 350))

		conv("glongctx", "长上下文群", now+14000)
		text(1, "glongctx", now+15000, strings.Repeat("长", 350))
		text(2, "glongctx", now+16000, "LONGCTXHIT 命中")
		text(3, "glongctx", now+17000, strings.Repeat("更", 1200))

		conv("gtype", "类型群", now+20_000)
		card(1, "gtype", now+21_000, "类型卡片", "类型卡片正文")
		text(2, "gtype", now+22_000, "普通文本")
		insert(3, "gtype", "77777777", now+23_000, 2, `{"text":""}`, "")
		text(4, "gtype", now+24_000, "锚点后文本")
		file(5, "gtype", now+25_000, "锚点后文件.pdf")
		text(6, "gtype", now+26_000, "尾部文本")

		conv("garound", "环绕群", now+40_000)
		for i := int64(1); i <= 10; i++ {
			text(i, "garound", now+40_000+i*1000, fmt.Sprintf("环绕%d", i))
		}

		conv("gquote", "引用链群", now+60_000)
		text(1, "gquote", now+61_000, "引用层0")
		for i := int64(2); i <= 13; i++ {
			insert(i, "gquote", "77777777", now+60_000+i*1000, 3100,
				quotePayload(fmt.Sprintf("引用回复%d", i)), quoteExt(i-1, "gquote"))
		}
		insert(20, "gquote", "77777777", now+80_000, 3100, quotePayload("环路20"), quoteExt(21, "gquote"))
		insert(21, "gquote", "77777777", now+81_000, 3100, quotePayload("环路21"), quoteExt(20, "gquote"))
		insert(22, "gquote", "77777777", now+82_000, 3100, quotePayload("缺失引用"), quoteExt(99999, "gquote"))
	})
	return home, dataDir
}

func phase2RowsByMID(t *testing.T, rows []map[string]any) map[int64]map[string]any {
	t.Helper()
	out := map[int64]map[string]any{}
	for _, row := range rows {
		out[numField(t, row, "mid")] = row
	}
	return out
}

func phase2MIDs(t *testing.T, rows []map[string]any) []int64 {
	t.Helper()
	out := make([]int64, 0, len(rows))
	for _, row := range rows {
		out = append(out, numField(t, row, "mid"))
	}
	return out
}

func phase2MIDList(t *testing.T, rows []map[string]any) string {
	t.Helper()
	mids := phase2MIDs(t, rows)
	parts := make([]string, 0, len(mids))
	for _, id := range mids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, ",")
}

func TestCLIPhase2SchemaAndSQL(t *testing.T) {
	home, dataDir := setupPhase2(t)

	m := runCLIObject(t, home, "schema", "--data", dataDir)
	tables := asObjects(t, fieldOf(t, m, "tables"))
	wantTables := []string{"meta", "conversations", "users", "group_members", "messages", "message_mentions", "message_links"}
	if len(tables) != len(wantTables) {
		t.Fatalf("schema tables = %v", tables)
	}
	for i, want := range wantTables {
		if strField(t, tables[i], "name") != want {
			t.Fatalf("schema table[%d] = %v want %s", i, tables[i], want)
		}
		if strField(t, tables[i], "purpose") == "" {
			t.Fatalf("schema table %s missing purpose", want)
		}
		if numField(t, tables[i], "rows") < 0 {
			t.Fatalf("schema table %s rows = %v", want, tables[i])
		}
	}
	if numField(t, tables[4], "rows") == 0 {
		t.Fatalf("messages rows = 0")
	}
	if len(helpList(t, m)) == 0 {
		t.Fatalf("schema missing help: %v", m)
	}

	detail := runCLIObject(t, home, "schema", "messages", "--data", dataDir)
	if strField(t, detail, "table") != "messages" || numField(t, detail, "rows") == 0 {
		t.Fatalf("schema messages = %v", detail)
	}
	cols := asObjects(t, fieldOf(t, detail, "columns"))
	if len(cols) < 20 {
		t.Fatalf("messages columns = %v", cols)
	}
	colByName := map[string]map[string]any{}
	for _, c := range cols {
		colByName[strField(t, c, "name")] = c
	}
	for _, name := range []string{"id", "cid", "mid", "content_kind", "text", "quote_cid", "quote_mid"} {
		c, ok := colByName[name]
		if !ok {
			t.Fatalf("messages column %s missing: %v", name, cols)
		}
		if strField(t, c, "type") == "" {
			t.Fatalf("column %s missing type: %v", name, c)
		}
	}
	if !boolField(t, colByName["id"], "primary_key") || !boolField(t, colByName["cid"], "not_null") {
		t.Fatalf("messages constraints = id:%v cid:%v", colByName["id"], colByName["cid"])
	}
	indexes := asObjects(t, fieldOf(t, detail, "indexes"))
	idxNames := map[string]bool{}
	for _, idx := range indexes {
		idxNames[strField(t, idx, "name")] = true
		if len(asStrings(t, fieldOf(t, idx, "columns"))) == 0 {
			t.Fatalf("index columns missing: %v", idx)
		}
	}
	for _, want := range []string{"idx_msg_conv_time", "idx_msg_time", "idx_msg_quote"} {
		if !idxNames[want] {
			t.Fatalf("messages indexes missing %s: %v", want, idxNames)
		}
	}
	examples := asStrings(t, fieldOf(t, detail, "examples"))
	if len(examples) != 2 || !strings.HasPrefix(strings.ToUpper(examples[0]), "SELECT") || !strings.HasPrefix(strings.ToUpper(examples[1]), "SELECT") {
		t.Fatalf("messages examples = %v", examples)
	}

	errObj, _ := runCLIError(t, home, 2, "schema", "no_such_table", "--data", dataDir)
	assertError(t, errObj, "VALIDATION_ERROR", "meta")
	if !strings.Contains(strField(t, errObj, "error"), "messages") {
		t.Fatalf("schema invalid table error missing legal tables: %v", errObj)
	}

	result := runCLIObject(t, home, "sql",
		`SELECT mid, text FROM messages WHERE cid = ? ORDER BY mid LIMIT 2`,
		"--param", "gsearch", "--limit", "2", "--data", dataDir)
	if numField(t, result, "count") != 2 || boolField(t, result, "truncated") {
		t.Fatalf("sql basic = %v", result)
	}
	colsOut := asStrings(t, fieldOf(t, result, "columns"))
	if strings.Join(colsOut, ",") != "mid,text" {
		t.Fatalf("sql columns = %v", colsOut)
	}
	rows := asObjects(t, fieldOf(t, result, "rows"))
	if len(rows) != 2 || numField(t, rows[0], "mid") != 1 || strField(t, rows[0], "text") != "CTXKEY 第一段" {
		t.Fatalf("sql rows = %v", rows)
	}

	result = runCLIObject(t, home, "sql",
		`SELECT 'update delete drop' AS a, 'semi;colon' AS b -- trailing comment`, "--data", dataDir)
	rows = asObjects(t, fieldOf(t, result, "rows"))
	if strField(t, rows[0], "a") != "update delete drop" || strField(t, rows[0], "b") != "semi;colon" {
		t.Fatalf("sql literal = %v", rows[0])
	}
	result = runCLIObject(t, home, "sql", `SELECT 1 AS n; -- tail`, "--data", dataDir)
	if numField(t, asObjects(t, fieldOf(t, result, "rows"))[0], "n") != 1 {
		t.Fatalf("sql trailing semicolon = %v", result)
	}

	result = runCLIObject(t, home, "sql",
		`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < 5) SELECT x FROM n ORDER BY x`,
		"--data", dataDir)
	rows = asObjects(t, fieldOf(t, result, "rows"))
	if len(rows) != 5 || numField(t, rows[0], "x") != 1 || numField(t, rows[4], "x") != 5 {
		t.Fatalf("sql recursive CTE = %v", rows)
	}

	result = runCLIObject(t, home, "sql",
		`SELECT name FROM pragma_table_info('messages') WHERE name IN ('cid', 'mid') ORDER BY name`, "--data", dataDir)
	rows = asObjects(t, fieldOf(t, result, "rows"))
	if len(rows) != 2 || strField(t, rows[0], "name") != "cid" || strField(t, rows[1], "name") != "mid" {
		t.Fatalf("sql pragma TVF = %v", rows)
	}

	result = runCLIObject(t, home, "sql", `SELECT count(*) AS n FROM messages WHERE cid = ?`,
		"--param", "gsearch' OR '1'='1", "--data", dataDir)
	if numField(t, asObjects(t, fieldOf(t, result, "rows"))[0], "n") != 0 {
		t.Fatalf("sql param injection = %v", result)
	}

	result = runCLIObject(t, home, "sql",
		`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < 205) SELECT x FROM n`,
		"--data", dataDir)
	if numField(t, result, "count") != 200 || !boolField(t, result, "truncated") {
		t.Fatalf("sql default limit = count:%v truncated:%v", result["count"], result["truncated"])
	}
	assertHelpContains(t, result, "--limit")

	result = runCLIObject(t, home, "sql",
		`SELECT text FROM messages WHERE cid = 'g1' AND mid = 9000`, "--data", dataDir)
	cell := strField(t, asObjects(t, fieldOf(t, result, "rows"))[0], "text")
	if !strings.HasSuffix(cell, "... (已截断，共 350 字)") || len([]rune(strings.TrimSuffix(cell, "... (已截断，共 350 字)"))) != 300 {
		t.Fatalf("sql cell truncation = %q", cell)
	}
	if !boolField(t, result, "truncated") {
		t.Fatalf("sql cell truncation not marked truncated: %v", result)
	}
	assertHelpContains(t, result, "--full")
	result = runCLIObject(t, home, "sql",
		`SELECT text FROM messages WHERE cid = 'g1' AND mid = 9000`, "--full", "--data", dataDir)
	if strField(t, asObjects(t, fieldOf(t, result, "rows"))[0], "text") != strings.Repeat("长", 350) || boolField(t, result, "truncated") {
		t.Fatalf("sql --full cell = %v", result)
	}

	result = runCLIObject(t, home, "sql", `SELECT 1 AS n`, "--sync", "--data", dataDir)
	if numField(t, asObjects(t, fieldOf(t, result, "rows"))[0], "n") != 1 || hasKey(result, "stale") {
		t.Fatalf("sql --sync = %v", result)
	}
}

func TestCLIPhase2SQLGuards(t *testing.T) {
	home, dataDir := setupPhase2(t)
	snap := snapshotPath(t, dataDir)
	before, err := os.ReadFile(snap)
	if err != nil {
		t.Fatal(err)
	}
	blocked := []string{
		`DELETE FROM messages`,
		`UPDATE messages SET text = 'x'`,
		`INSERT INTO meta(key, value) VALUES ('x', 'y')`,
		`DROP TABLE messages`,
		`CREATE TABLE evil(x)`,
		`ALTER TABLE messages ADD COLUMN evil TEXT`,
		`ATTACH DATABASE '/tmp/x.db' AS x`,
		`DETACH DATABASE main`,
		`PRAGMA table_info(messages)`,
		`REINDEX`,
		`ANALYZE`,
		`SELECT 1; SELECT 2`,
		`SELECT 1; DELETE FROM messages`,
		`SELECT 1;;`,
		`-- leading comment
PRAGMA table_info(messages)`,
		`WITH c AS (SELECT 1) DELETE FROM messages`,
		`WITH c AS (SELECT 1) UPDATE messages SET text = 'x'`,
		`SELECT FROM`,
		`SELECT * FROM missing_table`,
	}
	for _, q := range blocked {
		m, _ := runCLIError(t, home, 2, "sql", q, "--data", dataDir)
		assertError(t, m, "VALIDATION_ERROR", "")
		if strings.Contains(strField(t, m, "error"), dataDir) {
			t.Fatalf("sql error leaked data dir: %v", m)
		}
	}
	after, err := os.ReadFile(snap)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("snapshot changed after read-only SQL guards")
	}
}

func TestCLIPhase2SearchSemantics(t *testing.T) {
	home, dataDir := setupPhase2(t)

	strict := runCLIObject(t, home, "search", "ALPHA_ONLY", "BETA_ONLY", "--cid", "gsearch", "--data", dataDir)
	if numField(t, strict, "count") != 0 || hasKey(strict, "fallback") {
		t.Fatalf("strict AND search = %v", strict)
	}
	fallback := runCLIObject(t, home, "search", "ALPHA_ONLY", "BETA_ONLY", "--fallback", "or", "--cid", "gsearch", "--data", dataDir)
	if numField(t, fallback, "count") != 2 || strField(t, fallback, "fallback") != "or" {
		t.Fatalf("fallback search = %v", fallback)
	}
	rows := asObjects(t, fieldOf(t, fallback, "messages"))
	if got := phase2MIDList(t, rows); got != "6,5" {
		t.Fatalf("fallback mids = %s", got)
	}
	andHit := runCLIObject(t, home, "search", "ALPHA_ONLY", "部署", "--fallback", "or", "--cid", "gsearch", "--data", dataDir)
	if numField(t, andHit, "count") != 1 || hasKey(andHit, "fallback") {
		t.Fatalf("fallback with AND hits = %v", andHit)
	}
	for _, args := range [][]string{
		{"search", "x", "--fallback", "and"},
		{"search", "x", "--context", "7"},
		{"search", "x", "--context", "-1"},
		{"search", "x", "--content-type", "bogus"},
	} {
		m, _ := runCLIError(t, home, 2, append(args, "--data", dataDir)...)
		assertError(t, m, "VALIDATION_ERROR", "")
	}
	_, out := runCLIError(t, home, 2, "search", "x", "--content-type", "bogus", "--data", dataDir)
	for _, legal := range []string{"text", "rich", "image", "file", "card", "quote", "forward", "media", "contact", "schedule", "system", "other"} {
		if !strings.Contains(out, legal) {
			t.Fatalf("content-type error missing %s: %s", legal, out)
		}
	}

	plain := runCLIObject(t, home, "search", "CTXKEY", "--cid", "gsearch", "--data", dataDir)
	plainRows := asObjects(t, fieldOf(t, plain, "messages"))
	if len(plainRows) != 2 || hasKey(plainRows[0], "context") {
		t.Fatalf("search without context = %v", plain)
	}
	withCtx := runCLIObject(t, home, "search", "CTXKEY", "--cid", "gsearch", "--context", "1", "--data", dataDir)
	ctxRows := asObjects(t, fieldOf(t, withCtx, "messages"))
	if len(ctxRows) != 2 || numField(t, ctxRows[0], "mid") != 3 || numField(t, ctxRows[1], "mid") != 1 {
		t.Fatalf("search context rows = %v", withCtx)
	}
	firstCtx := asObjects(t, fieldOf(t, ctxRows[0], "context"))
	if got := phase2MIDList(t, firstCtx); got != "2,4" {
		t.Fatalf("mid3 context = %s", got)
	}
	secondCtx := asObjects(t, fieldOf(t, ctxRows[1], "context"))
	if got := phase2MIDList(t, secondCtx); got != "2" {
		t.Fatalf("mid1 context = %s", got)
	}

	longCtx := runCLIObject(t, home, "search", "LONGCTXHIT", "--cid", "glongctx", "--context", "1", "--data", dataDir)
	longRows := asObjects(t, fieldOf(t, longCtx, "messages"))
	if len(longRows) != 1 || numField(t, longRows[0], "mid") != 2 {
		t.Fatalf("long context rows = %v", longCtx)
	}
	neighbors := asObjects(t, fieldOf(t, longRows[0], "context"))
	if got := phase2MIDList(t, neighbors); got != "1,3" {
		t.Fatalf("long context neighbors = %s", got)
	}
	if got := strField(t, neighbors[0], "text"); got != strings.Repeat("长", 350) {
		t.Fatalf("long context 350 text = %q", got)
	}
	if got := strField(t, neighbors[1], "text"); got != strings.Repeat("更", 1000)+"... (已截断，共 1200 字)" {
		t.Fatalf("long context 1200 text = %q", got)
	}

	typed := runCLIObject(t, home, "search", "KINDMATCH", "--cid", "gsearch", "--content-type", "file,card", "--data", dataDir)
	typedRows := asObjects(t, fieldOf(t, typed, "messages"))
	if got := phase2MIDList(t, typedRows); got != "10,9" {
		t.Fatalf("search content-type file,card = %s", got)
	}
	typed = runCLIObject(t, home, "search", "KINDMATCH", "--cid", "gsearch", "--content-type", "text", "--data", dataDir)
	if got := phase2MIDList(t, asObjects(t, fieldOf(t, typed, "messages"))); got != "7" {
		t.Fatalf("search content-type text = %s", got)
	}
	typed = runCLIObject(t, home, "search", "KINDMATCH", "--cid", "gsearch", "--content-type", "rich,quote", "--data", dataDir)
	if got := phase2MIDList(t, asObjects(t, fieldOf(t, typed, "messages"))); got != "11,8" {
		t.Fatalf("search content-type rich,quote = %s", got)
	}
}

func TestCLIPhase2MessagesSemantics(t *testing.T) {
	home, dataDir := setupPhase2(t)

	typed := runCLIObject(t, home, "messages", "gsearch", "--content-type", "file,card", "--data", dataDir)
	rows := asObjects(t, fieldOf(t, typed, "messages"))
	if got := phase2MIDList(t, rows); got != "9,10" {
		t.Fatalf("messages content-type = %s", got)
	}
}

func TestCLIPhase2MessagesAroundAndQuoteChain(t *testing.T) {
	home, dataDir := setupPhase2(t)

	around := runCLIObject(t, home, "messages", "gtype", "--around", "3", "--context", "2", "--content-type", "file,card", "--data", dataDir)
	rows := asObjects(t, fieldOf(t, around, "messages"))
	if got := phase2MIDList(t, rows); got != "1,3,5" {
		t.Fatalf("around content-type anchor retention = %s", got)
	}

	asym := runCLIObject(t, home, "messages", "garound", "--around", "4", "--before-count", "2", "--after-count", "1", "--data", dataDir)
	if got := phase2MIDList(t, asObjects(t, fieldOf(t, asym, "messages"))); got != "2,3,4,5" {
		t.Fatalf("asymmetric window = %s", got)
	}
	asym = runCLIObject(t, home, "messages", "garound", "--around", "4", "--before-count", "0", "--data", dataDir)
	if got := phase2MIDList(t, asObjects(t, fieldOf(t, asym, "messages"))); got != "4,5,6,7,8,9" {
		t.Fatalf("before-count 0 default after = %s", got)
	}
	asym = runCLIObject(t, home, "messages", "garound", "--around", "4", "--after-count", "0", "--data", dataDir)
	if got := phase2MIDList(t, asObjects(t, fieldOf(t, asym, "messages"))); got != "1,2,3,4" {
		t.Fatalf("after-count 0 default before = %s", got)
	}
	wide := runCLIObject(t, home, "messages", "garound", "--around", "4", "--context", "100", "--data", dataDir)
	if got := phase2MIDList(t, asObjects(t, fieldOf(t, wide, "messages"))); got != "1,2,3,4,5,6,7,8,9,10" {
		t.Fatalf("context above 50 = %s", got)
	}
	for _, args := range [][]string{
		{"messages", "garound", "--around", "4", "--context", "1", "--before-count", "1"},
		{"messages", "garound", "--around", "4", "--before-count", "-1"},
		{"messages", "garound", "--around", "4", "--after-count", "51"},
		{"messages", "garound", "--before-count", "1"},
		{"messages", "gquote", "--quote-chain"},
	} {
		m, _ := runCLIError(t, home, 2, append(args, "--data", dataDir)...)
		assertError(t, m, "VALIDATION_ERROR", "")
	}

	detail := runCLIObject(t, home, "message", "gquote", "3", "--quote-chain", "--data", dataDir)
	chain := asObjects(t, fieldOf(t, detail, "quote_chain"))
	if got := phase2MIDList(t, chain); got != "1,2" {
		t.Fatalf("quote chain 3 = %s", got)
	}
	if strField(t, chain[0], "text") != "引用层0" {
		t.Fatalf("quote chain root text = %v", chain[0])
	}

	deep := runCLIObject(t, home, "message", "gquote", "13", "--quote-chain", "--data", dataDir)
	deepChain := asObjects(t, fieldOf(t, deep, "quote_chain"))
	if len(deepChain) != 10 || numField(t, deepChain[0], "mid") != 3 || numField(t, deepChain[9], "mid") != 12 {
		t.Fatalf("quote chain depth cap = %v mids=%s", len(deepChain), phase2MIDList(t, deepChain))
	}

	cycle := runCLIObject(t, home, "message", "gquote", "20", "--quote-chain", "--data", dataDir)
	cycleChain := asObjects(t, fieldOf(t, cycle, "quote_chain"))
	if len(cycleChain) != 1 || numField(t, cycleChain[0], "mid") != 21 {
		t.Fatalf("quote chain cycle = %v", cycleChain)
	}
	missing := runCLIObject(t, home, "message", "gquote", "22", "--quote-chain", "--data", dataDir)
	if got := asObjects(t, fieldOf(t, missing, "quote_chain")); len(got) != 0 {
		t.Fatalf("quote chain missing target = %v", got)
	}
	none := runCLIObject(t, home, "message", "gquote", "1", "--quote-chain", "--data", dataDir)
	if got := asObjects(t, fieldOf(t, none, "quote_chain")); len(got) != 0 {
		t.Fatalf("quote chain root = %v", got)
	}

	aroundChain := runCLIObject(t, home, "messages", "gquote", "--around", "3", "--context", "0", "--quote-chain", "--data", dataDir)
	aroundRows := asObjects(t, fieldOf(t, aroundChain, "messages"))
	if len(aroundRows) != 1 || numField(t, aroundRows[0], "mid") != 3 {
		t.Fatalf("around quote chain rows = %v", aroundRows)
	}
	if got := phase2MIDList(t, asObjects(t, fieldOf(t, aroundRows[0], "quote_chain"))); got != "1,2" {
		t.Fatalf("around quote chain = %s", got)
	}
}

func TestCLIPhase2ValidationBeforeVaultAndHelp(t *testing.T) {
	home := t.TempDir()
	fresh := filepath.Join(t.TempDir(), "fresh-data")
	cases := [][]string{
		{"schema", "nope"},
		{"sql", "PRAGMA table_info(messages)"},
		{"sql", "SELECT 1; SELECT 2"},
		{"sql", "SELECT ?"},
		{"sql", "SELECT 1", "--limit", "0"},
		{"sql", "SELECT 1", "--limit", "1001"},
		{"search", "x", "--context", "7"},
		{"search", "x", "--context", "-1"},
		{"search", "x", "--content-type", "bogus"},
		{"search", "x", "--fallback", "and"},
		{"messages", "g1", "--content-type", "bogus"},
		{"messages", "g1", "--content-type", ""},
		{"messages", "g1", "--around", "1", "--before-count", "-1"},
		{"messages", "g1", "--around", "1", "--before-count", "51"},
		{"messages", "g1", "--around", "1", "--after-count", "51"},
		{"messages", "g1", "--around", "1", "--context", "1", "--before-count", "1"},
		{"messages", "g1", "--before-count", "1"},
		{"messages", "g1", "--quote-chain"},
		{"schema", "--unknown"},
		{"sql", "SELECT 1", "--unknown"},
	}
	for _, args := range cases {
		m, _ := runCLIError(t, home, 2, append(args, "--data", fresh)...)
		assertError(t, m, "VALIDATION_ERROR", "")
		if _, err := os.Stat(fresh); !os.IsNotExist(err) {
			t.Fatalf("%v touched data dir: %v", args, err)
		}
	}
	if m, _ := runCLIError(t, home, 3, "schema", "--data", fresh); strField(t, m, "code") != "NO_SNAPSHOT" {
		t.Fatalf("schema no snapshot = %v", m)
	}
	if m, _ := runCLIError(t, home, 3, "sql", "SELECT 1", "--data", fresh); strField(t, m, "code") != "NO_SNAPSHOT" {
		t.Fatalf("sql no snapshot = %v", m)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatalf("no-snapshot schema/sql created data dir")
	}

	checks := []struct {
		args []string
		want []string
	}{
		{[]string{"--help"}, []string{"schema", "sql", "messages"}},
		{[]string{"schema", "--help"}, []string{"schema", "meta", "messages", "示例"}},
		{[]string{"sql", "--help"}, []string{"--param", "--limit", "--full", "SELECT/WITH"}},
		{[]string{"messages", "--help"}, []string{"--content-type", "--before-count", "--after-count", "--quote-chain"}},
		{[]string{"search", "--help"}, []string{"--content-type", "--context", "--fallback"}},
		{[]string{"message", "--help"}, []string{"--quote-chain"}},
		{[]string{"help", "sql"}, []string{"--param", "SELECT/WITH"}},
	}
	for _, tc := range checks {
		stdout, stderr, code := runCLI(t, home, tc.args...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v exit=%d stderr=%s", tc.args, code, stderr)
		}
		for _, want := range tc.want {
			if !strings.Contains(stdout, want) {
				t.Fatalf("%v help missing %q: %s", tc.args, want, stdout)
			}
		}
	}
}

func TestCLIPhase2SQLDuplicateColumns(t *testing.T) {
	home, dataDir := setupPhase2(t)
	m, _ := runCLIError(t, home, 2, "sql", `SELECT 1 AS x, 2 AS x`, "--data", dataDir)
	assertError(t, m, "VALIDATION_ERROR", "")
	if !strings.Contains(strField(t, m, "error"), "重复列名") {
		t.Fatalf("sql duplicate columns error = %v", m)
	}
}
