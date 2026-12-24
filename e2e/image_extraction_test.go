package e2e_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

func TestCLIImageExtractionCoverage(t *testing.T) {
	home, dataDir := setupFeature(t)
	mediaDir := t.TempDir()
	origImg := filepath.Join(mediaDir, "fallback-orig.png")
	blurImg := filepath.Join(mediaDir, "fallback-blur.webp")
	payloadImg := filepath.Join(mediaDir, "payload-local.png")
	quoteOrigImg := filepath.Join(mediaDir, "quote-orig.png")
	rowOrigImg := filepath.Join(mediaDir, "row-orig.png")
	rowThumbImg := filepath.Join(mediaDir, "row-thumb.jpg")
	payloadImg2 := filepath.Join(mediaDir, "payload-second.png")
	crossOrigImg := filepath.Join(mediaDir, "cross-orig.png")
	decoyImg := filepath.Join(mediaDir, "decoy.png")
	for p, size := range map[string]int{
		origImg: 2048, blurImg: 1024, payloadImg: 1500, quoteOrigImg: 2048,
		rowOrigImg: 2048, rowThumbImg: 1024, payloadImg2: 1500, crossOrigImg: 2048, decoyImg: 1024,
	} {
		if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	markdownImg := "https://down.dingtalk.com/ddmedia/rich-preview.png_720x720q90.jpg"
	dupImg := "https://down.dingtalk.com/ddmedia/iwEdup.png_720x720q90.jpg"
	linkImg := "https://down.dingtalk.com/ddmedia/link-preview.png"
	linkImg2 := "https://down.dingtalk.com/ddmedia/link-card-preview.jpg"
	sysImg := "https://down.dingtalk.com/ddmedia/system-notice.png"
	mdPromptImg := "https://img.alicdn.com/prompt-icon.png"
	rowThumbURL := "https://down.dingtalk.com/ddmedia/row-thumb.png_720x720q90.jpg"
	queryBase := "https://example.com/query-base.png"
	queryThumb := queryBase + "_720x720q90.jpg?token=abc"
	sameImgURL := "https://down.dingtalk.com/ddmedia/attachment-image.png"
	sharedCardURL := "https://example.com/shared-card-action.png"
	rowExtImgURL := "https://down.dingtalk.com/ddmedia/row-ext-image.png"
	now := time.Now().UnixMilli() + 1300000

	mutateSource(t, home, dataDir, func(db *sql.DB) {
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			430, "g1", "77777777", now+430000, `{"text":"","filepath":`+quoteJSON(origImg)+`}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			431, "g1", "77777777", now+431000, `{"text":"","url":"https://example.com/thumb-view.png_720x720q90.jpg"}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			432, "g1", "77777777", now+432000, `{"text":"","blurredPath":`+quoteJSON(blurImg)+`}`)

		richMD := `{"attachments":[{"type":1200,"extension":{"markdown":` + quoteJSON("![FromImage]("+markdownImg+")") + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
			433, "g1", "77777777", now+433000, richMD)

		model := `{"messageId":999999,"conversationId":"g1","content":{"contentType":3100,"attachments":[{"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[` +
			`{"type":"text","data":{"text":"图 "}},` +
			`{"type":"image","data":{"path":` + quoteJSON(payloadImg) + `,"url":"@mediaPayload","authMediaId":"$iwEpayload"}}]}}]}}}]}}`
		richNested := `{"attachments":[{"type":1200,"extension":{"sourceMessageModel":` + quoteJSON(model) + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
			434, "g1", "77777777", now+434000, richNested)

		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			435, "g1", "77777777", now+435000, `{"text":"","filepath":`+quoteJSON(quoteOrigImg)+`,"authMedia":{"authMediaId":"$iwEquote"}}`)

		quotePayload := `{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":"回复 "}},{"type":"image","data":{"url":"media1"}}]}}]}}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 3100, ?, 0, '', '', 0, ?)`,
			436, "g1", "77777777", now+436000, quotePayload, `{"topicSourceMsgId":"435","topicSourceCid":"g1"}`)

		modelQuote := `{"messageId":435,"conversationId":"g1","content":{"contentType":2,"photoContent":{"authMedia":{"authMediaId":"$iwEquote"},"filename":"quote-orig.png"}}}`
		quoteModelPayload := `{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[{"type":"text","data":{"text":"引用回复 "}},{"type":"image","data":{"url":"media2"}}]}}]}}},{"type":1200,"extension":{"sourceMessageModel":` + quoteJSON(modelQuote) + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 3100, ?, 0, '', '', 0, '')`,
			437, "g1", "77777777", now+437000, quoteModelPayload)

		richOriginal := `{"attachments":[{"type":1200,"extension":{"markdown":` + quoteJSON("> ###### 张三\n> 原始消息\n\n---\n#### 回复文字") + `,"md_original_mid":"435","md_original_cid":"g1"}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
			438, "g1", "77777777", now+438000, richOriginal)

		linkCards := `[{"img":` + quoteJSON(linkImg) + `}]`
		linkAtt := `[{"type":1,"extension":{"linkCardInfos":` + quoteJSON(linkCards) + `}}]`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', ?, 0, '')`,
			440, "g1", "77777777", now+440000, `{"text":"链接预览正文"}`, linkAtt)

		linkCardInfo := `{"img":` + quoteJSON(linkImg2) + `}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', '', 0, ?)`,
			441, "g1", "77777777", now+441000, `{"text":"行扩展链接卡片"}`, `{"linkCardInfo":`+quoteJSON(linkCardInfo)+`}`)

		sysAtt := `{"attachments":[{"type":16,"extension":` + quoteJSON(`{"imageUrl":`+quoteJSON(sysImg)+`}`) + `}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 102, ?, 0, '', '', 0, '')`,
			442, "g1", "77777777", now+442000, sysAtt)

		promptMD := `{"attachments":[{"type":1202,"extension":{"markdown":` + quoteJSON("![icon]("+mdPromptImg+")") + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1202, ?, 0, '', '', 0, '')`,
			443, "g1", "77777777", now+443000, promptMD)

		dupModel := `{"content":{"contentType":2,"photoContent":{"authMedia":{"authMediaId":"$iwEdup"}}}}`
		dupRich := `{"attachments":[{"type":1200,"extension":{"markdown":` + quoteJSON("![FromImage]("+dupImg+")") + `}},{"type":1200,"extension":{"sourceMessageModel":` + quoteJSON(dupModel) + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
			444, "g1", "77777777", now+444000, dupRich)

		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			445, "g1", "77777777", now+445000, `{"text":"","filepath":`+quoteJSON(rowOrigImg)+`}`)
		execSQL(t, db, `INSERT INTO im_image_info VALUES (?, 'g1', 445, ?, ?, 1)`,
			701, rowThumbURL, rowThumbImg)

		orderedPayload := `{"attachments":[{"type":3100,"extension":{"payloadV2":{"contents":[{"type":"markdown","text":{"items":[` +
			`{"type":"text","data":{"text":"前 "}},` +
			`{"type":"image","data":{"authMediaId":"$iwEmissing"}},` +
			`{"type":"text","data":{"text":" 后 "}},` +
			`{"type":"image","data":{"path":` + quoteJSON(payloadImg2) + `}}]}}]}}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 3100, ?, 0, '', '', 0, '')`,
			446, "g1", "77777777", now+446000, orderedPayload)

		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			900, "g2", "77777777", now+900000, `{"text":"","filepath":`+quoteJSON(crossOrigImg)+`}`)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			900, "g1", "77777777", now+900000, `{"text":"","filepath":`+quoteJSON(decoyImg)+`}`)
		crossModel := `{"conversationId":"g2","content":{"attachments":[{"extension":{"md_original_mid":"900"}}]}}`
		crossQuote := `{"text":"嵌套引用","attachments":[{"type":1200,"extension":{"sourceMessageModel":` + quoteJSON(crossModel) + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 3100, ?, 0, '', '', 0, '')`,
			447, "g1", "77777777", now+447000, crossQuote)

		queryMD := `{"attachments":[{"type":1200,"extension":{"markdown":` + quoteJSON("![orig]("+queryBase+") ![thumb]("+queryThumb+")") + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1200, ?, 0, '', '', 0, '')`,
			448, "g1", "77777777", now+448000, queryMD)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, '')`,
			449, "g1", "77777777", now+449000, `{"text":"","url":`+quoteJSON(queryThumb)+`}`)

		attImage := `[{"type":1,"url":` + quoteJSON(sameImgURL) + `,"extension":{"imageUrl":` + quoteJSON(sameImgURL) + `}}]`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1, ?, 0, '', ?, 0, '')`,
			450, "g1", "77777777", now+450000, `{"text":"附件图片"}`, attImage)

		cardContent := `{"attachments":[{"type":1201,"extension":{"title":"卡片标题","single_url":` + quoteJSON(sharedCardURL) + `,"imageUrl":` + quoteJSON(sharedCardURL) + `}}]}`
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 1201, ?, 0, '', '', 0, '')`,
			451, "g1", "77777777", now+451000, cardContent)
		execSQL(t, db, `INSERT INTO tbmsg_001 VALUES (?, ?, ?, ?, 2, ?, 0, '', '', 0, ?)`,
			452, "g1", "77777777", now+452000, `{"text":""}`, `{"imageUrl":`+quoteJSON(rowExtImgURL)+`}`)
	})

	messageImages := func(mid int64) (map[string]any, []map[string]any) {
		t.Helper()
		m := runCLIObject(t, home, "message", "g1", strconv.FormatInt(mid, 10), "--data", dataDir, "--fields", "images")
		return m, asObjects(t, fieldOf(t, m, "images"))
	}
	assertSingleImage := func(mid int64, url, local string, cached, original bool) map[string]any {
		t.Helper()
		m, images := messageImages(mid)
		if len(images) != 1 {
			t.Fatalf("message %d images = %v", mid, images)
		}
		img := images[0]
		if strField(t, img, "url") != url || strField(t, img, "local_path") != local ||
			boolField(t, img, "cached") != cached || boolField(t, img, "is_original") != original {
			t.Fatalf("message %d image = %v", mid, img)
		}
		return m
	}

	m := assertSingleImage(430, "", origImg, true, true)
	if strField(t, m, "text") != "[图片(原图): "+origImg+"]" {
		t.Fatalf("filepath fallback text = %q", strField(t, m, "text"))
	}
	thumbURL := "https://example.com/thumb-view.png_720x720q90.jpg"
	m = assertSingleImage(431, thumbURL, "", false, false)
	if strField(t, m, "text") != "[图片(未缓存)]" {
		t.Fatalf("url fallback text = %q", strField(t, m, "text"))
	}
	m = assertSingleImage(432, "", blurImg, true, false)
	if strField(t, m, "text") != "[图片(缩略图): "+blurImg+"]" {
		t.Fatalf("blurred fallback text = %q", strField(t, m, "text"))
	}
	assertSingleImage(433, markdownImg, "", false, false)
	assertSingleImage(434, "", payloadImg, true, true)
	assertSingleImage(435, "", quoteOrigImg, true, true)

	m, images := messageImages(436)
	if len(images) != 1 || strField(t, images[0], "local_path") != quoteOrigImg || !boolField(t, images[0], "cached") {
		t.Fatalf("quote topicSource images = %v", images)
	}
	if !strings.Contains(strField(t, m, "text"), quoteOrigImg) {
		t.Fatalf("quote topicSource text = %q", strField(t, m, "text"))
	}
	m, images = messageImages(437)
	if len(images) != 1 || strField(t, images[0], "local_path") != quoteOrigImg || !boolField(t, images[0], "cached") {
		t.Fatalf("quote sourceMessageModel images = %v", images)
	}
	if !strings.Contains(strField(t, m, "text"), quoteOrigImg) {
		t.Fatalf("quote sourceMessageModel text = %q", strField(t, m, "text"))
	}
	m, images = messageImages(438)
	if len(images) != 1 || strField(t, images[0], "local_path") != quoteOrigImg || !boolField(t, images[0], "cached") {
		t.Fatalf("rich md_original images = %v", images)
	}
	if !strings.Contains(strField(t, m, "text"), quoteOrigImg) {
		t.Fatalf("rich md_original text = %q", strField(t, m, "text"))
	}

	assertSingleImage(440, linkImg, "", false, true)
	assertSingleImage(441, linkImg2, "", false, true)
	assertSingleImage(442, sysImg, "", false, true)
	assertSingleImage(443, mdPromptImg, "", false, true)
	assertSingleImage(444, dupImg, "", false, false)
	assertSingleImage(445, "", rowOrigImg, true, true)

	m, images = messageImages(446)
	if len(images) != 2 || strField(t, images[0], "url") != "" || strField(t, images[0], "local_path") != "" ||
		boolField(t, images[0], "cached") || boolField(t, images[0], "is_original") {
		t.Fatalf("placeholder first image = %v", images)
	}
	if strField(t, images[1], "local_path") != payloadImg2 || !boolField(t, images[1], "cached") ||
		!boolField(t, images[1], "is_original") {
		t.Fatalf("placeholder second image = %v", images)
	}
	if got := strField(t, m, "text"); got != "前 [图片(未缓存)] 后 [图片(原图): "+payloadImg2+"]" {
		t.Fatalf("placeholder order text = %q", got)
	}

	assertSingleImage(447, "", crossOrigImg, true, true)
	assertSingleImage(448, queryBase, "", false, true)
	assertSingleImage(449, queryThumb, "", false, false)
	assertSingleImage(450, sameImgURL, "", false, true)
	assertSingleImage(451, sharedCardURL, "", false, true)
	assertSingleImage(452, rowExtImgURL, "", false, true)

	if err := os.Remove(rowOrigImg); err != nil {
		t.Fatal(err)
	}
	assertSingleImage(445, rowThumbURL, rowThumbImg, true, false)

	db, err := sqlitex.Open(snapshotPath(t, dataDir), "mode=ro&immutable=1")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, u := range []string{markdownImg, dupImg, linkImg, linkImg2, sysImg, mdPromptImg, sameImgURL, queryBase, queryThumb, rowExtImgURL} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM message_links WHERE url = ?`, u).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("image url %q leaked into message_links: %d", u, n)
		}
	}
	var actionCount int
	if err := db.QueryRow(`SELECT count(*) FROM message_links WHERE mid = 451 AND kind = 'action' AND url = ?`, sharedCardURL).Scan(&actionCount); err != nil {
		t.Fatal(err)
	}
	if actionCount != 1 {
		t.Fatalf("shared card action link count = %d, want 1", actionCount)
	}
}
