package reader

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

const (
	CTText            = 1
	CTImage           = 2
	CTMedia           = 202
	CTWorkCard        = 300
	CTCloudFile       = 500
	CTFile            = 501
	CTFileCard        = 503
	CTForward         = 1500
	CTSchedule        = 1600
	CTContact         = 600
	CTRichText        = 1200
	CTCall            = 1101
	CTApproval        = 1400
	CTInteractiveCard = 2900
	CTMiniAppCard     = 2950
	CTQuote           = 3100
)

var contentTypeNames = map[int64]string{
	CTText: "文本", CTImage: "图片", 4: "文件", 102: "系统消息", 104: "系统通知", CTMedia: "媒体",
	CTWorkCard: "工作通知", 400: "视频", CTCloudFile: "云盘文件", CTFile: "文件", CTFileCard: "文件", CTCall: "通话",
	CTRichText: "富文本", 1201: "交互卡片", 1202: "系统提示", CTApproval: "审批", CTForward: "合并转发",
	CTSchedule: "日程", CTInteractiveCard: "互动卡片", CTMiniAppCard: "小程序卡片", CTContact: "名片", CTQuote: "引用消息",
}

type Attachment struct {
	Type           int64  `json:"type"`
	URL            string `json:"url"`
	Size           int64  `json:"size"`
	Filename       string `json:"filename,omitempty"`
	FileSize       int64  `json:"file_size,omitempty"`
	FileType       string `json:"file_type,omitempty"`
	LocalAvailable *bool  `json:"local_available,omitempty"`
	LocalPath      string `json:"local_path,omitempty"`
	Markdown       string `json:"markdown,omitempty"`
	Description    string `json:"description,omitempty"`
}

type Image struct {
	FileSize   int64  `json:"file_size"`
	URL        string `json:"url"`
	Cached     bool   `json:"cached"`
	LocalPath  string `json:"local_path"`
	IsOriginal bool   `json:"is_original"`
}

type ImageInfo struct {
	FileSize   int64   `json:"file_size"`
	URL        string  `json:"url"`
	Cached     bool    `json:"cached"`
	LocalPath  string  `json:"local_path"`
	IsOriginal bool    `json:"is_original"`
	Images     []Image `json:"images"`
}

type WorkCard struct {
	App    string      `json:"app"`
	Kind   string      `json:"kind,omitempty"`
	Title  string      `json:"title"`
	Body   string      `json:"body,omitempty"`
	URL    string      `json:"url,omitempty"`
	Fields []CardField `json:"fields,omitempty"`
	Author string      `json:"author,omitempty"`
	Files  int         `json:"files,omitempty"`
}

type CardField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Quote struct {
	Mid          int64  `json:"mid"`
	CID          string `json:"cid"`
	SenderID     int64  `json:"sender_id"`
	SenderName   string `json:"sender_name"`
	CreatedAtStr string `json:"created_at_str"`
	Text         string `json:"text"`
}

type Emotion struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type Reactions struct {
	EmotionCount   int64     `json:"emotion_count"`
	SampleEmotions []Emotion `json:"sample_emotions,omitempty"`
}

type MediaLink struct {
	URL      string `json:"url,omitempty"`
	Duration int64  `json:"duration,omitempty"`
	FileType string `json:"file_type,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

type Contact struct {
	Name  string `json:"name,omitempty"`
	Phone string `json:"phone,omitempty"`
	UID   string `json:"uid,omitempty"`
}

type Ding struct {
	Content string `json:"content"`
	BizType string `json:"biz_type,omitempty"`
}

func (c *WorkCard) Text() string {
	var b strings.Builder
	prefix := c.App
	if prefix == "" {
		prefix = c.Kind
	}
	if prefix != "" {
		b.WriteString("【" + prefix + "】")
	}
	b.WriteString(c.Title)
	if c.Body != "" {
		b.WriteString("\n" + c.Body)
	}
	for _, f := range c.Fields {
		b.WriteString("\n" + f.Name + " " + f.Value)
	}
	return b.String()
}

type Message struct {
	ID                int64             `json:"mid"`
	CID               string            `json:"cid"`
	ConversationTitle string            `json:"conversation_title,omitempty"`
	SenderID          int64             `json:"sender_id"`
	SenderName        string            `json:"sender_name"`
	ContentType       int64             `json:"content_type"`
	ContentTypeName   string            `json:"content_type_name"`
	Text              string            `json:"text"`
	CreatedAt         int64             `json:"created_at"`
	CreatedAtStr      string            `json:"created_at_str"`
	RecallStatus      int64             `json:"recall_status"`
	AtIDs             map[string]string `json:"at_ids"`
	Attachments       []Attachment      `json:"attachments"`
	ImageInfo         *ImageInfo        `json:"image_info,omitempty"`
	Card              *WorkCard         `json:"card,omitempty"`
	Quote             *Quote            `json:"quote,omitempty"`
	Reactions         *Reactions        `json:"reactions,omitempty"`
	Media             *MediaLink        `json:"media,omitempty"`
	Contact           *Contact          `json:"contact,omitempty"`
	Ding              *Ding             `json:"ding,omitempty"`
	IsMine            bool              `json:"is_mine"`
	MentionsMe        bool              `json:"mentions_me"`
	MentionsAll       bool              `json:"mentions_all"`
	IsSystem          bool              `json:"is_system"`

	searchText   string
	ownText      string
	blurredPath  string
	quoteTable   string
	quoteCid     string
	quoteMid     int64
	actionURL    string
	myReaction   bool
	richPending  bool
	richContent  map[string]any
	richFallback string
}

const msgCols = `mid, cid, senderId, createdAt, contentType, content, recallStatus, atIds, attachments, creatorType, extension`

const msgColsLegacy = `mid, cid, senderId, createdAt, contentType, content, recallStatus, atIds, attachments, creatorType, NULL AS extension`

type rowsScanner interface {
	Next() bool
	Scan(...any) error
	Err() error
}

func (r *Reader) scanMessage(rows rowsScanner, withQuote, withImages bool) (Message, error) {
	var mid, cid, sender, created, ct, content, recall, atIDs, atts, creator, ext any
	if err := rows.Scan(&mid, &cid, &sender, &created, &ct, &content, &recall, &atIDs, &atts, &creator, &ext); err != nil {
		return Message{}, err
	}
	m := r.parseMessage(sqlitex.Int(mid), sqlitex.Str(cid), sqlitex.Int(sender), sqlitex.Int(created),
		sqlitex.Int(ct), sqlitex.Str(content), sqlitex.Int(recall), sqlitex.Str(atIDs), sqlitex.Str(atts), sqlitex.Str(ext), withQuote, withImages)
	if sqlitex.Int(creator) == 2 || m.ContentType == 102 || m.ContentType == 104 || m.ContentType == 1202 {
		m.IsSystem, m.IsMine, m.MentionsMe = true, false, false
	}
	m.ConversationTitle = r.ConvTitle(m.CID)
	return m, nil
}

func (r *Reader) scanMessages(rows rowsScanner, withQuote, withImages bool) ([]Message, error) {
	out := []Message{}
	for rows.Next() {
		m, err := r.scanMessage(rows, withQuote, withImages)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Reader) parseMessage(mid int64, cid string, sender, created, ct int64, contentRaw string,
	recall int64, atRaw, attRaw, extRaw string, withQuote, withImages bool) Message {

	content := jsonObject(contentRaw)
	rowExt := jsonObject(extRaw)

	text, card := contentText(ct, content, rowExt, attRaw)
	mentionText := text
	richFallback := text
	richPending := false
	if ct == CTRichText {
		mentionText = richTextMentionText(content)
		if withQuote {
			text = r.richTextText(cid, content, text, nil)
		} else {
			richPending = true
		}
	}
	ownText := text
	var quote *Quote
	if withQuote {
		quote = r.resolveQuote(ct, cid, rowExt)
		if quote != nil {
			text = quoteLine(quote) + "\n" + text
		}
	}
	reactions := parseReactions(rowExt)
	if line := reactionsLine(reactions); line != "" {
		if text != "" {
			text += "\n" + line
		} else {
			text = line
		}
	}

	actionURL := ""
	if ct == 1201 {
		actionURL = interactiveActionURL(content)
	}
	m := Message{
		ID: mid, CID: cid, SenderID: sender, ContentType: ct,
		Text: cleanText(text), CreatedAt: created, CreatedAtStr: formatMS(created),
		RecallStatus: recall, AtIDs: map[string]string{}, Card: card,
		Quote: quote, Reactions: reactions, ownText: cleanText(ownText),
		Media: parseMedia(ct, content, attRaw), Contact: parseContact(ct, content), Ding: parseDing(ct, content),
		actionURL: actionURL, myReaction: reactedByMe(rowExt, r.myUID),
	}
	if richPending {
		m.richPending = true
		m.richContent = content
		m.richFallback = richFallback
	}
	m.ContentTypeName = typeName(ct, content, rowExt, attRaw)
	if ct == CTWorkCard && card == nil {
		m.ContentTypeName = "语音"
	}
	m.SenderName = cleanText(r.UserName(cid, sender))
	m.IsMine = r.myUID != 0 && sender == r.myUID

	if atRaw != "" {
		var at map[string]any
		if json.Unmarshal([]byte(atRaw), &at) == nil {
			me := strconv.FormatInt(r.myUID, 10)
			for k, v := range at {
				name := sqlitex.Str(v)
				m.AtIDs[k] = name
				if k == me {
					m.MentionsMe = true
				}
				if name == "所有人" || name == "all" || k == "-1" {
					m.MentionsAll = true
				}
			}
		}
	}
	if strings.Contains(mentionText, "@所有人") {
		m.MentionsAll = true
	}

	m.Attachments = parseAttachments(attRaw, content, rowExt)
	skipMarkdownSearch := ct == CTRichText && sqlitex.Int(firstAttachmentExt(content)["md_original_mid"]) != 0
	m.searchText = buildSearchText(content, rowExt, attRaw, m.Text, card, skipMarkdownSearch)
	m.blurredPath = sqlitex.Str(content["blurredPath"])
	if ct == CTQuote {
		m.quoteTable, m.quoteCid, m.quoteMid = r.quoteSource(cid, rowExt)
	}
	if withImages {
		r.attachImage(&m)
	}
	return m
}

func (m Message) OwnText() string {
	return m.ownText
}

func (m Message) ActionURL() string {
	return m.actionURL
}

func (r *Reader) attachImage(m *Message) {
	if m.ContentType == CTImage || strings.Contains(m.ownText, "[图片]") {
		m.ImageInfo = r.imageInfo(m.CID, m.ID, map[string]any{"blurredPath": m.blurredPath})
	}
}

func jsonObject(raw string) map[string]any {
	m := map[string]any{}
	if raw != "" {
		if json.Unmarshal([]byte(raw), &m) != nil {
			m = map[string]any{"text": raw}
		}
	}
	return m
}

func contentText(ct int64, content, rowExt map[string]any, attRaw string) (string, *WorkCard) {
	switch ct {
	case CTText:
		return sqlitex.Str(content["text"]), nil
	case CTImage:
		return "[图片]", nil
	case CTWorkCard:
		if card := parseWorkCard(content); card != nil {
			return card.Text(), card
		}
		return "[语音]", nil
	case CTFile:
		return "[文件]", nil
	case CTCloudFile, CTFileCard:
		if fileAttached(content, rowExt, attRaw) {
			return "[文件]", nil
		}
		return sqlitex.Str(content["text"]), nil
	case CTRichText, 1201, 1202:
		return richText(content), nil
	case CTQuote:
		return quotePayloadText(content), nil
	case CTInteractiveCard, CTMiniAppCard:
		if card := parseInteractiveCard(ct, content, rowExt); card != nil {
			return card.Text(), card
		}
		return "[" + contentTypeNames[ct] + "]", nil
	case CTApproval:
		return approvalText(content), nil
	case CTCall:
		return "[通话记录]", nil
	case CTForward:
		return forwardText(content), nil
	case CTSchedule:
		return dingText(content), nil
	case CTMedia:
		if t := mediaText(content, attRaw); t != "" {
			return t, nil
		}
		return sqlitex.Str(content["text"]), nil
	case CTContact:
		return contactText(content), nil
	default:
		return sqlitex.Str(content["text"]), nil
	}
}

func fileAttached(content, rowExt map[string]any, attRaw string) bool {
	ext := firstAttachmentExt(content)
	if firstNonEmpty(sqlitex.Str(ext["f_name"]), sqlitex.Str(rowExt["sp_fName"])) != "" {
		return true
	}
	att := primaryAttachment(content, attRaw)
	aext := asMap(att["extension"])
	return firstNonEmpty(sqlitex.Str(aext["f_name"]), sqlitex.Str(att["filename"])) != ""
}

func primaryAttachment(content map[string]any, attRaw string) map[string]any {
	if attRaw != "" {
		var list []any
		if json.Unmarshal([]byte(attRaw), &list) == nil && len(list) > 0 {
			return asMap(list[0])
		}
	}
	return firstAttachment(content)
}

func asMap(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(x), &m) == nil {
			return m
		}
	}
	return map[string]any{}
}

func firstAttachmentExt(content map[string]any) map[string]any {
	atts, _ := content["attachments"].([]any)
	if len(atts) == 0 {
		return map[string]any{}
	}
	return asMap(asMap(atts[0])["extension"])
}

func firstAttachment(content map[string]any) map[string]any {
	atts, _ := content["attachments"].([]any)
	if len(atts) == 0 {
		return map[string]any{}
	}
	return asMap(atts[0])
}

func richText(content map[string]any) string {
	ext := firstAttachmentExt(content)
	if md := sqlitex.Str(ext["markdown"]); md != "" {
		var keep []string
		for _, line := range strings.Split(md, "\n") {
			if strings.HasPrefix(line, "> ###### ") || strings.HasPrefix(line, "---") {
				continue
			}
			keep = append(keep, line)
		}
		return strings.TrimSpace(strings.Join(keep, "\n"))
	}
	if t := sqlitex.Str(ext["title"]); t != "" {
		return t
	}
	return sqlitex.Str(ext["desc"])
}

func richTextMentionText(content map[string]any) string {
	ext := firstAttachmentExt(content)
	md := sqlitex.Str(ext["markdown"])
	if md == "" || sqlitex.Int(ext["md_original_mid"]) == 0 {
		return richText(content)
	}
	lines := strings.Split(md, "\n")
	sep := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "---") {
			sep = i
			break
		}
	}
	if sep < 0 {
		var own []string
		for _, line := range lines {
			if strings.HasPrefix(line, ">") {
				continue
			}
			own = append(own, line)
		}
		return strings.TrimSpace(strings.Join(own, "\n"))
	}
	var own []string
	for _, line := range lines[sep+1:] {
		if strings.HasPrefix(line, "> ###### ") {
			continue
		}
		own = append(own, line)
	}
	return strings.TrimSpace(strings.Join(own, "\n"))
}

func (r *Reader) richTextText(cid string, content map[string]any, fallback string, visiting map[string]bool) string {
	ext := firstAttachmentExt(content)
	md := sqlitex.Str(ext["markdown"])
	origMid := sqlitex.Int(ext["md_original_mid"])
	if md == "" || origMid == 0 {
		return fallback
	}
	origCID := sqlitex.Str(ext["md_original_cid"])
	if origCID == "" {
		origCID = cid
	}
	table := r.cidTable[origCID]
	if table == "" {
		table = r.cidTable[cid]
	}
	if table == "" {
		return fallback
	}
	full := r.lookupOriginalCached(table, origCID, origMid, visiting)
	if strings.TrimSpace(full) == "" {
		return fallback
	}
	if replaced := richTextWithOriginal(md, full); replaced != "" {
		return replaced
	}
	return fallback
}

func richTextWithOriginal(md, full string) string {
	lines := strings.Split(md, "\n")
	sep := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "---") {
			sep = i
			break
		}
	}
	if sep < 0 {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(full, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			b.WriteString("> \n")
			continue
		}
		b.WriteString("> " + line + "\n")
	}
	b.WriteString("\n")
	for _, line := range lines[sep+1:] {
		b.WriteString(line + "\n")
	}
	return strings.TrimSpace(b.String())
}

func interactiveActionURL(content map[string]any) string {
	ext := firstAttachmentExt(content)
	if u := sqlitex.Str(ext["single_url"]); u != "" {
		return u
	}
	return sqlitex.Str(asMap(ext["btn_json"])["action_url"])
}

func quotePayloadText(content map[string]any) string {
	ext := firstAttachmentExt(content)
	if t := renderPayloadV2(asMap(ext["payloadV2"])); t != "" {
		return t
	}
	if t := renderPayloadV1(asMap(ext["payload"])); t != "" {
		return t
	}
	if d := sqlitex.Str(ext["desc"]); d != "" {
		return d
	}
	if t := sqlitex.Str(ext["title"]); t != "" {
		return t
	}
	return sqlitex.Str(content["text"])
}

func renderPayloadV2(pv2 map[string]any) string {
	contents, _ := pv2["contents"].([]any)
	var b strings.Builder
	for _, raw := range contents {
		text := asMap(asMap(raw)["text"])
		renderPayloadItems(&b, asSlice(text["items"]))
	}
	return normalizeRichText(b.String())
}

func renderPayloadItems(b *strings.Builder, items []any) {
	for _, raw := range items {
		item := asMap(raw)
		data := asMap(item["data"])
		switch sqlitex.Str(item["type"]) {
		case "text":
			b.WriteString(sqlitex.Str(data["text"]))
		case "at":
			name := firstNonEmpty(sqlitex.Str(data["nick"]), sqlitex.Str(data["uid"]))
			if name != "" {
				b.WriteString("@" + name)
			}
		case "link":
			b.WriteString(firstNonEmpty(sqlitex.Str(data["text"]), sqlitex.Str(data["url"])))
		case "image":
			b.WriteString("[图片]")
		case "video":
			b.WriteString(videoLabel(data))
		case "newLine":
			b.WriteString("\n")
		case "orderedList", "unorderedList":
			for _, li := range asSlice(data["items"]) {
				item := asMap(li)
				var ib strings.Builder
				renderPayloadItems(&ib, asSlice(item["content"]))
				line := strings.TrimSpace(ib.String())
				if line == "" {
					continue
				}
				b.WriteString(sqlitex.Str(item["prefix"]) + line + "\n")
			}
		}
	}
}

func renderPayloadV1(payload map[string]any) string {
	var b strings.Builder
	for _, raw := range asSlice(payload["items"]) {
		item := asMap(raw)
		switch sqlitex.Str(item["type"]) {
		case "rt":
			for _, run := range asSlice(asMap(item["value"])["textRuns"]) {
				b.WriteString(sqlitex.Str(asMap(run)["text"]))
			}
		case "img":
			b.WriteString("[图片]")
		}
	}
	return normalizeRichText(b.String())
}

func videoLabel(data map[string]any) string {
	if d := sqlitex.Int(data["duration"]); d > 0 {
		return "[视频 " + strconv.FormatInt(d, 10) + "s]"
	}
	return "[视频]"
}

func normalizeRichText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	s = strings.Join(lines, "\n")
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

func forwardText(content map[string]any) string {
	ext := firstAttachmentExt(content)
	title := normalizeNewlines(sqlitex.Str(ext["title"]))
	summary := normalizeNewlines(sqlitex.Str(ext["summary"]))
	switch {
	case title != "" && summary != "":
		return title + "\n" + summary
	case title != "":
		return title
	case summary != "":
		return summary
	}
	return sqlitex.Str(content["text"])
}

func dingText(content map[string]any) string {
	if d := normalizeNewlines(sqlitex.Str(firstAttachmentExt(content)["dingContent"])); d != "" {
		return d
	}
	return sqlitex.Str(content["text"])
}

func mediaText(content map[string]any, attRaw string) string {
	att := primaryAttachment(content, attRaw)
	ext := asMap(att["extension"])
	var parts []string
	if ft := sqlitex.Str(ext["fileType"]); ft != "" {
		parts = append(parts, ft)
	}
	if d := sqlitex.Int(ext["duration"]); d > 0 {
		parts = append(parts, strconv.FormatInt(d, 10)+"s")
	}
	if len(parts) == 0 {
		return ""
	}
	return "[媒体: " + strings.Join(parts, " ") + "]"
}

func contactText(content map[string]any) string {
	ext := firstAttachmentExt(content)
	name := strings.TrimSpace(sqlitex.Str(ext["name"]))
	phone := strings.TrimSpace(sqlitex.Str(ext["phone"]))
	switch {
	case name != "" && phone != "":
		return "[名片: " + name + " " + phone + "]"
	case name != "":
		return "[名片: " + name + "]"
	case phone != "":
		return "[名片: " + phone + "]"
	}
	return "[名片]"
}

func parseInteractiveCard(ct int64, content, rowExt map[string]any) *WorkCard {
	ext := firstAttachmentExt(content)
	i18n := asMap(ext["LastMessageI18n"])
	if len(i18n) == 0 {
		i18n = asMap(rowExt["LastMessageI18n"])
	}
	title := firstNonEmpty(sqlitex.Str(rowExt["biz_custom_title"]), sqlitex.Str(ext["searchDesc"]), sqlitex.Str(ext["title"]))
	body := firstNonEmpty(sqlitex.Str(rowExt["biz_custom_desc"]), sqlitex.Str(i18n["zh_CN"]), sqlitex.Str(ext["interactiveCardLastMessage"]), sqlitex.Str(ext["searchDesc"]), sqlitex.Str(ext["title"]))
	if title == "" {
		title, body = body, ""
	}
	if body == title {
		body = ""
	}
	url := sqlitex.Str(rowExt["biz_custom_action_url"])
	if title == "" && body == "" && url == "" {
		return nil
	}
	return &WorkCard{Kind: contentTypeNames[ct], Title: title, Body: body, URL: url}
}

func parseMedia(ct int64, content map[string]any, attRaw string) *MediaLink {
	if ct != CTMedia {
		return nil
	}
	att := primaryAttachment(content, attRaw)
	ext := asMap(att["extension"])
	media := &MediaLink{
		URL:      sqlitex.Str(att["url"]),
		Duration: sqlitex.Int(ext["duration"]),
		FileType: sqlitex.Str(ext["fileType"]),
		Size:     sqlitex.Int(att["size"]),
	}
	if media.URL == "" && media.Duration == 0 && media.FileType == "" && media.Size == 0 {
		return nil
	}
	return media
}

func parseContact(ct int64, content map[string]any) *Contact {
	if ct != CTContact {
		return nil
	}
	ext := firstAttachmentExt(content)
	c := &Contact{Name: sqlitex.Str(ext["name"]), Phone: sqlitex.Str(ext["phone"]), UID: sqlitex.Str(ext["uid"])}
	if c.Name == "" && c.Phone == "" && c.UID == "" {
		return nil
	}
	return c
}

func parseDing(ct int64, content map[string]any) *Ding {
	if ct != CTSchedule {
		return nil
	}
	ext := firstAttachmentExt(content)
	d := &Ding{Content: normalizeNewlines(sqlitex.Str(ext["dingContent"])), BizType: sqlitex.Str(ext["dingBizType"])}
	if d.Content == "" && d.BizType == "" {
		return nil
	}
	return d
}

func parseReactions(rowExt map[string]any) *Reactions {
	inter := asMap(rowExt["interaction"])
	if len(inter) == 0 {
		return nil
	}
	count := sqlitex.Int(inter["emotionCount"])
	var list []Emotion
	for _, raw := range asSlice(inter["sampleEmotions"]) {
		e := asMap(raw)
		name := sqlitex.Str(e["name"])
		n := sqlitex.Int(e["count"])
		if name == "" || n <= 0 {
			continue
		}
		list = append(list, Emotion{Name: name, Count: n})
	}
	if count <= 0 && len(list) == 0 {
		return nil
	}
	return &Reactions{EmotionCount: count, SampleEmotions: list}
}

func reactedByMe(rowExt map[string]any, myUID int64) bool {
	if myUID == 0 {
		return false
	}
	inter := asMap(rowExt["interaction"])
	for _, raw := range asSlice(inter["sampleEmotions"]) {
		for _, uid := range asSlice(asMap(raw)["uids"]) {
			if sqlitex.Int(uid) == myUID {
				return true
			}
		}
	}
	return false
}

func isNoReplyContent(m *Message) bool {
	if m == nil || m.IsSystem {
		return true
	}
	switch m.ContentType {
	case CTSchedule, CTInteractiveCard, CTMiniAppCard, 1201:
		return true
	case CTWorkCard:
		return m.Card != nil
	}
	return false
}

func reactionsLine(r *Reactions) string {
	if r == nil {
		return ""
	}
	var parts []string
	for _, e := range r.SampleEmotions {
		parts = append(parts, e.Name+"×"+strconv.FormatInt(e.Count, 10))
	}
	if len(parts) == 0 && r.EmotionCount > 0 {
		parts = append(parts, "×"+strconv.FormatInt(r.EmotionCount, 10))
	}
	if len(parts) == 0 {
		return ""
	}
	return "[回应: " + strings.Join(parts, ", ") + "]"
}

func quoteLine(q *Quote) string {
	if q == nil {
		return ""
	}
	if q.SenderName != "" {
		return "[引用 " + q.SenderName + ": " + q.Text + "]"
	}
	return "[引用: " + q.Text + "]"
}

func (r *Reader) quoteSource(cid string, rowExt map[string]any) (string, string, int64) {
	sourceMid := sqlitex.Int(rowExt["topicSourceMsgId"])
	if sourceMid == 0 {
		return "", "", 0
	}
	sourceCID := sqlitex.Str(rowExt["topicSourceCid"])
	if sourceCID == "" {
		sourceCID = cid
	}
	table := r.cidTable[sourceCID]
	if table == "" {
		table = r.cidTable[cid]
	}
	return table, sourceCID, sourceMid
}

func (r *Reader) resolveQuote(ct int64, cid string, rowExt map[string]any) *Quote {
	if ct != CTQuote {
		return nil
	}
	table, sourceCID, sourceMid := r.quoteSource(cid, rowExt)
	if table == "" {
		return nil
	}
	hit := r.quoteHit(table, sourceCID, sourceMid, nil)
	if hit == nil || hit.quote == nil {
		return nil
	}
	return hit.quote
}

func (r *Reader) lookupQuoteCached(table, sourceCID string, sourceMid int64) *Quote {
	hit := r.quoteHit(table, sourceCID, sourceMid, nil)
	if hit == nil {
		return nil
	}
	return hit.quote
}

func (r *Reader) lookupOriginalCached(table, sourceCID string, sourceMid int64, visiting map[string]bool) string {
	hit := r.quoteHit(table, sourceCID, sourceMid, visiting)
	if hit == nil {
		return ""
	}
	return hit.full
}

func (r *Reader) quoteHit(table, sourceCID string, sourceMid int64, visiting map[string]bool) *quoteHit {
	key := table + "/" + sourceCID + "/" + strconv.FormatInt(sourceMid, 10)
	if hit, ok := r.quoteCache[key]; ok {
		return hit
	}
	if visiting == nil {
		visiting = map[string]bool{}
	}
	if visiting[key] {
		return &quoteHit{}
	}
	visiting[key] = true
	quote, full := r.lookupQuote(table, sourceMid, sourceCID, visiting)
	delete(visiting, key)
	hit := &quoteHit{quote: quote, full: full}
	r.quoteCache[key] = hit
	return hit
}

func (r *Reader) resolveMessageQuote(m *Message) {
	if m.richPending {
		m.richPending = false
		expanded := cleanText(r.richTextText(m.CID, m.richContent, m.richFallback, nil))
		m.ownText = expanded
		text := expanded
		if line := reactionsLine(m.Reactions); line != "" {
			if text != "" {
				text += "\n" + line
			} else {
				text = line
			}
		}
		m.Text = cleanText(text)
	}
	if m.Quote != nil || m.quoteTable == "" {
		return
	}
	quote := r.lookupQuoteCached(m.quoteTable, m.quoteCid, m.quoteMid)
	if quote == nil {
		return
	}
	m.Quote = quote
	m.Text = cleanText(quoteLine(quote) + "\n" + m.Text)
}

func (r *Reader) lookupQuote(table string, mid int64, sourceCID string, visiting map[string]bool) (*Quote, string) {
	r.quoteLookups++
	var cid, sender, created, ct, content, atts, ext any
	extCol := `extension`
	if !r.hasExt[table] {
		extCol = `NULL AS extension`
	}
	query := `SELECT cid, senderId, createdAt, contentType, content, attachments, ` + extCol + ` FROM "` + table + `" WHERE mid = ? AND cid = ? AND recallStatus = 0 LIMIT 1`
	row := r.db.QueryRow(query, mid, sourceCID)
	if err := row.Scan(&cid, &sender, &created, &ct, &content, &atts, &ext); err != nil {
		return nil, ""
	}
	contentMap := jsonObject(sqlitex.Str(content))
	rowExt := jsonObject(sqlitex.Str(ext))
	resultCID := sqlitex.Str(cid)
	if resultCID == "" {
		resultCID = sourceCID
	}
	ctInt := sqlitex.Int(ct)
	text, _ := contentText(ctInt, contentMap, rowExt, sqlitex.Str(atts))
	full := text
	if ctInt == CTRichText {
		text = r.richTextText(resultCID, contentMap, text, visiting)
		full = text
	} else if ctInt == CTQuote {
		if qTable, qCID, qMid := r.quoteSource(resultCID, rowExt); qTable != "" {
			if inner := r.quoteHit(qTable, qCID, qMid, visiting); inner != nil && inner.quote != nil {
				text = quoteLine(inner.quote) + "\n" + text
				full = quoteLine(&Quote{SenderName: inner.quote.SenderName, Text: inner.full}) + "\n" + full
			}
		}
	}
	text = cleanText(text)
	full = cleanText(full)
	if full == "" {
		full = text
	}
	if full == "" {
		full = "[" + typeName(ctInt, contentMap, rowExt, sqlitex.Str(atts)) + "]"
	}
	text = full
	return &Quote{
		Mid: mid, CID: resultCID, SenderID: sqlitex.Int(sender),
		SenderName:   cleanText(r.UserName(resultCID, sqlitex.Int(sender))),
		CreatedAtStr: formatMS(sqlitex.Int(created)), Text: text,
	}, full
}

func typeName(ct int64, content, rowExt map[string]any, attRaw string) string {
	switch ct {
	case CTMedia:
		if mediaText(content, attRaw) != "" {
			return "媒体"
		}
		return "链接"
	case CTCloudFile:
		if fileAttached(content, rowExt, attRaw) {
			return "云盘文件"
		}
		return "位置"
	}
	if n, ok := contentTypeNames[ct]; ok {
		return n
	}
	return "未知(" + strconv.FormatInt(ct, 10) + ")"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func approvalText(content map[string]any) string {
	ext := firstAttachmentExt(content)
	if md := sqlitex.Str(ext["markdown"]); md != "" {
		return md
	}
	return sqlitex.Str(ext["title"])
}

func parseWorkCard(content map[string]any) *WorkCard {
	ext := firstAttachmentExt(content)
	c := &WorkCard{
		App:    strings.TrimSpace(sqlitex.Str(ext["h_tl"])),
		Title:  strings.TrimSpace(sqlitex.Str(ext["b_tl"])),
		Body:   normalizeNewlines(sqlitex.Str(ext["b_content"])),
		Author: strings.TrimSpace(sqlitex.Str(ext["author"])),
	}
	c.Files, _ = strconv.Atoi(sqlitex.Str(ext["b_file_count"]))
	if c.App == "" && c.Title == "" {
		return nil
	}
	raw, _ := ext["b_form"].(string)
	var form []struct {
		K string `json:"k"`
		V string `json:"v"`
	}
	if raw != "" && json.Unmarshal([]byte(raw), &form) == nil {
		for _, f := range form {
			if v := normalizeNewlines(f.V); v != "" {
				c.Fields = append(c.Fields, CardField{Name: strings.TrimSpace(f.K), Value: v})
			}
		}
	}
	return c
}

func normalizeNewlines(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

func fileExists(p string) bool {
	if p == "" || strings.HasPrefix(p, `\\`) {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

func resolveLocal(a *Attachment, candidates ...string) {
	for _, p := range candidates {
		if fileExists(p) {
			a.LocalPath = p
			a.LocalAvailable = new(true)
			return
		}
	}
	a.LocalAvailable = new(false)
}

func decodeAttachment(att, ext, rowExt map[string]any, fromColumn bool, byName map[string]string) Attachment {
	a := Attachment{Type: sqlitex.Int(att["type"]), URL: sqlitex.Str(att["url"]), Size: sqlitex.Int(att["size"])}
	a.Filename = firstNonEmpty(sqlitex.Str(ext["f_name"]), sqlitex.Str(rowExt["sp_fName"]))
	if a.Filename != "" || (fromColumn && (a.Type == CTFile || a.Type == CTFileCard || a.Type == CTCloudFile)) {
		a.FileSize = sqlitex.Int(ext["f_size"])
		if a.FileSize == 0 {
			a.FileSize = sqlitex.Int(rowExt["sp_fSize"])
		}
		a.FileType = firstNonEmpty(sqlitex.Str(ext["f_type"]), sqlitex.Str(ext["content_type"]), sqlitex.Str(ext["type"]))
		resolveLocal(&a, sqlitex.Str(ext["path"]), sqlitex.Str(att["filepath"]), byName[a.Filename])
	}
	if md := sqlitex.Str(ext["markdown"]); md != "" {
		a.Markdown = md
	}
	if d := sqlitex.Str(ext["desc"]); d != "" {
		a.Description = d
	}
	return a
}

func matchContentAttachment(att, ext map[string]any, index int, contentAtts []any) map[string]any {
	if len(contentAtts) == 0 {
		return nil
	}
	url := sqlitex.Str(att["url"])
	name := firstNonEmpty(sqlitex.Str(ext["f_name"]), sqlitex.Str(att["filename"]))
	for _, item := range contentAtts {
		cam := asMap(item)
		cext := asMap(cam["extension"])
		if url != "" && sqlitex.Str(cam["url"]) == url {
			return cext
		}
		if name != "" && firstNonEmpty(sqlitex.Str(cext["f_name"]), sqlitex.Str(cam["filename"])) == name {
			return cext
		}
	}
	if index >= 0 && index < len(contentAtts) {
		return asMap(asMap(contentAtts[index])["extension"])
	}
	return nil
}

func parseAttachments(raw string, content, rowExt map[string]any) []Attachment {
	out := []Attachment{}
	contentAtts, _ := content["attachments"].([]any)
	byName := map[string]string{}
	for _, ca := range contentAtts {
		cam := asMap(ca)
		ext := asMap(cam["extension"])
		name := sqlitex.Str(ext["f_name"])
		if name == "" {
			name = sqlitex.Str(cam["filename"])
		}
		if fp := sqlitex.Str(cam["filepath"]); name != "" && fp != "" {
			byName[name] = fp
		}
	}

	if raw != "" {
		var list []any
		if json.Unmarshal([]byte(raw), &list) == nil {
			for i, item := range list {
				att := asMap(item)
				ext := asMap(att["extension"])
				if cext := matchContentAttachment(att, ext, i, contentAtts); cext != nil {
					if sqlitex.Str(ext["markdown"]) == "" {
						ext["markdown"] = sqlitex.Str(cext["markdown"])
					}
					if sqlitex.Str(ext["desc"]) == "" {
						ext["desc"] = sqlitex.Str(cext["desc"])
					}
				}
				out = append(out, decodeAttachment(att, ext, rowExt, true, byName))
			}
		}
	}

	if len(out) == 0 {
		for _, item := range contentAtts {
			att := asMap(item)
			ext := asMap(att["extension"])
			out = append(out, decodeAttachment(att, ext, rowExt, false, nil))
		}
	}
	return out
}

var thumbSuffix = regexp.MustCompile(`_\d+x\d+q\d+\.[a-z]+_(\.[a-z]+)?$`)

var searchTextKeys = []string{
	"markdown", "title", "desc", "searchDesc", "interactiveCardLastMessage", "f_name", "filename",
	"h_tl", "b_tl", "b_content", "author", "summary", "dingContent", "biz_custom_title", "biz_custom_desc",
	"biz_custom_action_url", "sp_fName", "name", "phone",
}

func writeSearchValue(b *strings.Builder, s string) {
	if s != "" {
		b.WriteString("\n")
		b.WriteString(s)
	}
}

func writeSearchExtension(b *strings.Builder, ext map[string]any, skipMarkdown bool) {
	for _, k := range searchTextKeys {
		if skipMarkdown && k == "markdown" {
			continue
		}
		writeSearchValue(b, sqlitex.Str(ext[k]))
	}
	if i18n := asMap(ext["LastMessageI18n"]); len(i18n) > 0 {
		writeSearchValue(b, sqlitex.Str(i18n["zh_CN"]))
	}
	if raw := sqlitex.Str(ext["b_form"]); raw != "" {
		var form []struct {
			K string `json:"k"`
			V string `json:"v"`
		}
		if json.Unmarshal([]byte(raw), &form) == nil {
			for _, f := range form {
				writeSearchValue(b, f.K)
				writeSearchValue(b, f.V)
			}
		}
	}
}

func buildSearchText(content, rowExt map[string]any, attRaw, text string, card *WorkCard, skipMarkdown bool) string {
	var b strings.Builder
	writeSearchValue(&b, text)
	writeSearchValue(&b, sqlitex.Str(content["text"]))
	writeSearchExtension(&b, rowExt, skipMarkdown)
	if atts, ok := content["attachments"].([]any); ok {
		for _, ca := range atts {
			cam := asMap(ca)
			writeSearchValue(&b, sqlitex.Str(cam["filename"]))
			writeSearchExtension(&b, asMap(cam["extension"]), skipMarkdown)
		}
	}
	if attRaw != "" {
		var list []any
		if json.Unmarshal([]byte(attRaw), &list) == nil {
			for _, item := range list {
				att := asMap(item)
				writeSearchValue(&b, sqlitex.Str(att["filename"]))
				writeSearchExtension(&b, asMap(att["extension"]), skipMarkdown)
			}
		}
	}
	if card != nil {
		writeSearchValue(&b, card.App)
		writeSearchValue(&b, card.Kind)
		writeSearchValue(&b, card.Title)
		writeSearchValue(&b, card.Body)
		writeSearchValue(&b, card.URL)
		writeSearchValue(&b, card.Author)
		for _, f := range card.Fields {
			writeSearchValue(&b, f.Name)
			writeSearchValue(&b, f.Value)
		}
	}
	return b.String()
}

func (r *Reader) imageInfo(cid string, mid int64, content map[string]any) *ImageInfo {
	info := &ImageInfo{Images: []Image{}}
	type pair struct{ orig, thumb *Image }
	var order []string
	byBase := map[string]*pair{}
	rows, err := r.db.Query(`SELECT url, local_path, image_type FROM im_image_info WHERE cid = ? AND mid = ?
		ORDER BY primary_key`, cid, mid)
	if err == nil {
		for rows.Next() {
			var url, lp, typ any
			rows.Scan(&url, &lp, &typ)
			u := sqlitex.Str(url)
			p := sqlitex.Str(lp)
			if u == "" && p == "" {
				continue
			}
			cached := false
			var size int64
			if st, err := os.Stat(p); err == nil && st.Size() > 500 {
				cached, size = true, st.Size()
			}
			isThumb := sqlitex.Int(typ) == 1 || thumbSuffix.MatchString(u)
			base := thumbSuffix.ReplaceAllString(u, "")
			if base == "" {
				base = p
			}
			pr := byBase[base]
			if pr == nil {
				pr = &pair{}
				byBase[base] = pr
				order = append(order, base)
			}
			img := &Image{FileSize: size, URL: u, Cached: cached, LocalPath: p}
			if isThumb {
				pr.thumb = img
			} else {
				pr.orig = img
			}
		}
		rows.Close()
	}
	for _, b := range order {
		pr := byBase[b]
		img := pr.orig
		if img == nil || (!img.Cached && pr.thumb != nil && pr.thumb.Cached) {
			img = pr.thumb
		}
		if img == pr.orig {
			img.IsOriginal = true
		}
		info.Images = append(info.Images, *img)
	}
	if len(info.Images) == 0 {
		if p := sqlitex.Str(content["blurredPath"]); p != "" {
			if st, err := os.Stat(p); err == nil && st.Size() > 500 {
				info.Images = append(info.Images, Image{FileSize: st.Size(), Cached: true, LocalPath: p})
			}
		}
	}
	if len(info.Images) > 0 {
		p := info.Images[0]
		info.FileSize, info.URL, info.Cached, info.LocalPath, info.IsOriginal = p.FileSize, p.URL, p.Cached, p.LocalPath, p.IsOriginal
	}
	return info
}

func cleanText(s string) string {
	return strings.ToValidUTF8(s, "")
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
