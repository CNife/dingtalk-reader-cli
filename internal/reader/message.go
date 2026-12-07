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
	CTText     = 1
	CTImage    = 2
	CTWorkCard = 300
	CTFile     = 501
	CTRichText = 1200
	CTCall     = 1101
	CTApproval = 1400
	CTQuote    = 3100
)

var contentTypeNames = map[int64]string{
	1: "文本", 2: "图片", 4: "文件", 102: "系统消息", 104: "系统通知", 202: "链接",
	300: "工作通知", 400: "视频", 500: "位置", 501: "文件", 503: "文件", 1101: "通话",
	1200: "富文本", 1201: "交互卡片", 1202: "系统提示", 1400: "审批", 1500: "任务",
	1600: "日程", 2900: "互动卡片", 2950: "小程序卡片", 3100: "引用消息",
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
	Title  string      `json:"title"`
	Body   string      `json:"body,omitempty"`
	Fields []CardField `json:"fields,omitempty"`
	Author string      `json:"author,omitempty"`
	Files  int         `json:"files,omitempty"`
}

type CardField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func (c *WorkCard) Text() string {
	var b strings.Builder
	if c.App != "" {
		b.WriteString("【" + c.App + "】")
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
	ID                int64             `json:"id"`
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
	IsMine            bool              `json:"is_mine"`
	MentionsMe        bool              `json:"mentions_me"`
	MentionsAll       bool              `json:"mentions_all"`
	IsSystem          bool              `json:"is_system"`

	searchText  string
	blurredPath string
}

const msgCols = `mid, cid, senderId, createdAt, contentType, content, recallStatus, atIds, attachments, creatorType`

type rowsScanner interface {
	Next() bool
	Scan(...any) error
	Err() error
}

func (r *Reader) scanMessage(rows rowsScanner, withImages bool) (Message, error) {
	var mid, cid, sender, created, ct, content, recall, atIDs, atts, creator any
	if err := rows.Scan(&mid, &cid, &sender, &created, &ct, &content, &recall, &atIDs, &atts, &creator); err != nil {
		return Message{}, err
	}
	m := r.parseMessage(sqlitex.Int(mid), sqlitex.Str(cid), sqlitex.Int(sender), sqlitex.Int(created),
		sqlitex.Int(ct), sqlitex.Str(content), sqlitex.Int(recall), sqlitex.Str(atIDs), sqlitex.Str(atts), withImages)
	if sqlitex.Int(creator) == 2 || m.ContentType == 102 || m.ContentType == 104 || m.ContentType == 1202 {
		m.IsSystem, m.IsMine, m.MentionsMe = true, false, false
	}
	m.ConversationTitle = r.ConvTitle(m.CID)
	return m, nil
}

func (r *Reader) scanMessages(rows rowsScanner, withImages bool) ([]Message, error) {
	out := []Message{}
	for rows.Next() {
		m, err := r.scanMessage(rows, withImages)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Reader) parseMessage(mid int64, cid string, sender, created, ct int64, contentRaw string,
	recall int64, atRaw, attRaw string, withImages bool) Message {

	content := map[string]any{}
	if contentRaw != "" {
		if json.Unmarshal([]byte(contentRaw), &content) != nil {
			content = map[string]any{"text": contentRaw}
		}
	}

	var text string
	var card *WorkCard
	switch ct {
	case CTText:
		text = sqlitex.Str(content["text"])
	case CTImage:
		text = "[图片]"
	case CTWorkCard:
		if card = parseWorkCard(content); card != nil {
			text = card.Text()
		} else {
			text = "[语音]"
		}
	case CTFile:
		text = "[文件]"
	case CTRichText, 1201, 1202:
		text = richText(content)
	case CTQuote:
		text = quoteText(content)
	case 2900, 2950:
		text = cardText(content)
	case CTApproval:
		text = approvalText(content)
	case CTCall:
		text = "[通话记录]"
	default:
		text = sqlitex.Str(content["text"])
	}

	m := Message{
		ID: mid, CID: cid, SenderID: sender, ContentType: ct,
		Text: cleanText(text), CreatedAt: created, CreatedAtStr: formatMS(created),
		RecallStatus: recall, AtIDs: map[string]string{}, Card: card,
	}
	if n, ok := contentTypeNames[ct]; ok {
		m.ContentTypeName = n
		if ct == CTWorkCard && text == "[语音]" {
			m.ContentTypeName = "语音"
		}
	} else {
		m.ContentTypeName = "未知(" + strconv.FormatInt(ct, 10) + ")"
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
	if strings.Contains(m.Text, "@所有人") {
		m.MentionsAll = true
	}

	m.Attachments = parseAttachments(attRaw, content)
	m.searchText = buildSearchText(content, attRaw, m.Text, card)
	m.blurredPath = sqlitex.Str(content["blurredPath"])
	if withImages {
		r.attachImage(&m)
	}
	return m
}

func (r *Reader) attachImage(m *Message) {
	if m.ContentType == CTImage || strings.Contains(m.Text, "[图片]") {
		m.ImageInfo = r.imageInfo(m.CID, m.ID, map[string]any{"blurredPath": m.blurredPath})
	}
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

func quoteText(content map[string]any) string {
	ext := firstAttachmentExt(content)
	if d := sqlitex.Str(ext["desc"]); d != "" {
		return d
	}
	if t := sqlitex.Str(ext["title"]); t != "" {
		return t
	}
	return sqlitex.Str(content["text"])
}

func cardText(content map[string]any) string {
	ext := firstAttachmentExt(content)
	if d := sqlitex.Str(ext["searchDesc"]); d != "" {
		return d
	}
	if i18n := asMap(ext["LastMessageI18n"]); sqlitex.Str(i18n["zh_CN"]) != "" {
		return sqlitex.Str(i18n["zh_CN"])
	}
	if d := sqlitex.Str(ext["interactiveCardLastMessage"]); d != "" {
		return d
	}
	return sqlitex.Str(ext["title"])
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

func decodeAttachment(att, ext map[string]any, fromColumn bool, byName map[string]string) Attachment {
	a := Attachment{Type: sqlitex.Int(att["type"]), URL: sqlitex.Str(att["url"]), Size: sqlitex.Int(att["size"])}
	a.Filename = sqlitex.Str(ext["f_name"])
	if a.Filename != "" || (fromColumn && a.Type == CTFile) {
		a.FileSize = sqlitex.Int(ext["f_size"])
		a.FileType = sqlitex.Str(ext["f_type"])
		resolveLocal(&a, sqlitex.Str(ext["path"]), sqlitex.Str(att["filepath"]), byName[a.Filename])
	}
	return a
}

func parseAttachments(raw string, content map[string]any) []Attachment {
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
			for _, item := range list {
				att := asMap(item)
				ext := asMap(att["extension"])
				out = append(out, decodeAttachment(att, ext, true, byName))
			}
		}
	}

	if len(out) == 0 {
		for _, item := range contentAtts {
			att := asMap(item)
			ext := asMap(att["extension"])
			a := decodeAttachment(att, ext, false, nil)
			if md := sqlitex.Str(ext["markdown"]); md != "" {
				a.Markdown = truncRunes(md, 500)
			}
			if d := sqlitex.Str(ext["desc"]); d != "" {
				a.Description = truncRunes(d, 500)
			}
			out = append(out, a)
		}
	}
	return out
}

var thumbSuffix = regexp.MustCompile(`_\d+x\d+q\d+\.[a-z]+_(\.[a-z]+)?$`)

var searchTextKeys = []string{"markdown", "title", "desc", "searchDesc", "interactiveCardLastMessage", "f_name", "filename", "h_tl", "b_tl", "b_content", "author"}

func writeSearchValue(b *strings.Builder, s string) {
	if s != "" {
		b.WriteString("\n")
		b.WriteString(s)
	}
}

func writeSearchExtension(b *strings.Builder, ext map[string]any) {
	for _, k := range searchTextKeys {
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

func buildSearchText(content map[string]any, attRaw, text string, card *WorkCard) string {
	var b strings.Builder
	writeSearchValue(&b, text)
	writeSearchValue(&b, sqlitex.Str(content["text"]))
	if atts, ok := content["attachments"].([]any); ok {
		for _, ca := range atts {
			cam := asMap(ca)
			writeSearchValue(&b, sqlitex.Str(cam["filename"]))
			writeSearchExtension(&b, asMap(cam["extension"]))
		}
	}
	if attRaw != "" {
		var list []any
		if json.Unmarshal([]byte(attRaw), &list) == nil {
			for _, item := range list {
				att := asMap(item)
				writeSearchValue(&b, sqlitex.Str(att["filename"]))
				writeSearchExtension(&b, asMap(att["extension"]))
			}
		}
	}
	if card != nil {
		writeSearchValue(&b, card.App)
		writeSearchValue(&b, card.Title)
		writeSearchValue(&b, card.Body)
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
			p := sqlitex.Str(lp)
			st, err := os.Stat(p)
			if p == "" || err != nil || st.Size() <= 500 {
				continue
			}
			u := sqlitex.Str(url)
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
			img := &Image{FileSize: st.Size(), URL: u, Cached: true, LocalPath: p}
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
		if img == nil {
			img = pr.thumb
		} else {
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
		info.FileSize, info.URL, info.Cached, info.LocalPath, info.IsOriginal = p.FileSize, p.URL, true, p.LocalPath, p.IsOriginal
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
