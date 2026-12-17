package snapshot

import (
	"database/sql"
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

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

type storedCandidate struct {
	URL        string `json:"url,omitempty"`
	LocalPath  string `json:"local_path,omitempty"`
	IsOriginal bool   `json:"is_original,omitempty"`
}

type attachment struct {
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
	candidates     []string
}

type storedAttachment struct {
	Kind           string            `json:"kind,omitempty"`
	Type           int64             `json:"type,omitempty"`
	URL            string            `json:"url,omitempty"`
	Size           int64             `json:"size,omitempty"`
	Filename       string            `json:"filename,omitempty"`
	FileSize       int64             `json:"file_size,omitempty"`
	FileType       string            `json:"file_type,omitempty"`
	LocalAvailable *bool             `json:"local_available,omitempty"`
	LocalPath      string            `json:"local_path,omitempty"`
	Markdown       string            `json:"markdown,omitempty"`
	Description    string            `json:"description,omitempty"`
	Cached         bool              `json:"cached,omitempty"`
	IsOriginal     bool              `json:"is_original,omitempty"`
	Candidates     []storedCandidate `json:"candidates,omitempty"`
}

type image struct {
	FileSize   int64  `json:"file_size"`
	URL        string `json:"url"`
	Cached     bool   `json:"cached"`
	LocalPath  string `json:"local_path"`
	IsOriginal bool   `json:"is_original"`
	candidates []storedCandidate
}

type imageInfo struct {
	FileSize   int64   `json:"file_size"`
	URL        string  `json:"url"`
	Cached     bool    `json:"cached"`
	LocalPath  string  `json:"local_path"`
	IsOriginal bool    `json:"is_original"`
	Images     []image `json:"images"`
}

type workCard struct {
	App    string      `json:"app"`
	Kind   string      `json:"kind,omitempty"`
	Title  string      `json:"title"`
	Body   string      `json:"body,omitempty"`
	URL    string      `json:"url,omitempty"`
	Fields []cardField `json:"fields,omitempty"`
	Author string      `json:"author,omitempty"`
	Files  int         `json:"files,omitempty"`
}

type cardField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func (c *workCard) Text() string {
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

type quote struct {
	Mid          int64  `json:"mid"`
	CID          string `json:"cid"`
	SenderID     int64  `json:"sender_id"`
	SenderName   string `json:"sender_name"`
	CreatedAtStr string `json:"created_at_str"`
	Text         string `json:"text"`
}

type emotion struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type reactions struct {
	EmotionCount   int64     `json:"emotion_count"`
	SampleEmotions []emotion `json:"sample_emotions,omitempty"`
}

type mediaLink struct {
	URL      string `json:"url,omitempty"`
	Duration int64  `json:"duration,omitempty"`
	FileType string `json:"file_type,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

type contact struct {
	Name  string `json:"name,omitempty"`
	Phone string `json:"phone,omitempty"`
	UID   string `json:"uid,omitempty"`
}

type ding struct {
	Content string `json:"content"`
	BizType string `json:"biz_type,omitempty"`
}

type qHit struct {
	quote *quote
	full  string
}

type projectedMessage struct {
	CID             string
	MID             int64
	SenderID        int64
	SenderName      string
	CreatedAt       int64
	CreatedAtStr    string
	ContentType     int64
	ContentTypeName string
	ContentKind     string
	Text            string
	OwnText         string
	SearchText      string
	IsMine          bool
	IsBotSender     bool
	IsBotConv       bool
	IsSystem        bool
	IsRecalled      bool
	MentionsMe      bool
	MentionsAll     bool
	MyReaction      bool
	QuoteCID        string
	QuoteMID        int64
	ThreadParentID  string
	ActionURL       string
	BlurredPath     string
	Card            *workCard
	Attachments     []attachment
	Quote           *quote
	Reactions       *reactions
	Media           *mediaLink
	Contact         *contact
	Ding            *ding
	AtIDs           map[string]string
	ImageInfo       *imageInfo
	Links           []linkRow
}

type linkRow struct {
	Kind     string
	Title    string
	URL      string
	Filename string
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

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func firstAttachment(content map[string]any) map[string]any {
	atts, _ := content["attachments"].([]any)
	if len(atts) == 0 {
		return map[string]any{}
	}
	return asMap(atts[0])
}

func firstAttachmentExt(content map[string]any) map[string]any {
	atts, _ := content["attachments"].([]any)
	if len(atts) == 0 {
		return map[string]any{}
	}
	return asMap(asMap(atts[0])["extension"])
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

func fileAttached(content, rowExt map[string]any, attRaw string) bool {
	ext := firstAttachmentExt(content)
	if firstNonEmpty(sqlitex.Str(ext["f_name"]), sqlitex.Str(rowExt["sp_fName"])) != "" {
		return true
	}
	att := primaryAttachment(content, attRaw)
	aext := asMap(att["extension"])
	return firstNonEmpty(sqlitex.Str(aext["f_name"]), sqlitex.Str(att["filename"])) != ""
}

func contentText(ct int64, content, rowExt map[string]any, attRaw string) (string, *workCard) {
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

func parseInteractiveCard(ct int64, content, rowExt map[string]any) *workCard {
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
	return &workCard{Kind: contentTypeNames[ct], Title: title, Body: body, URL: url}
}

func parseMedia(ct int64, content map[string]any, attRaw string) *mediaLink {
	if ct != CTMedia {
		return nil
	}
	att := primaryAttachment(content, attRaw)
	ext := asMap(att["extension"])
	media := &mediaLink{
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

func parseContact(ct int64, content map[string]any) *contact {
	if ct != CTContact {
		return nil
	}
	ext := firstAttachmentExt(content)
	c := &contact{Name: sqlitex.Str(ext["name"]), Phone: sqlitex.Str(ext["phone"]), UID: sqlitex.Str(ext["uid"])}
	if c.Name == "" && c.Phone == "" && c.UID == "" {
		return nil
	}
	return c
}

func parseDing(ct int64, content map[string]any) *ding {
	if ct != CTSchedule {
		return nil
	}
	ext := firstAttachmentExt(content)
	d := &ding{Content: normalizeNewlines(sqlitex.Str(ext["dingContent"])), BizType: sqlitex.Str(ext["dingBizType"])}
	if d.Content == "" && d.BizType == "" {
		return nil
	}
	return d
}

func parseReactions(rowExt map[string]any) *reactions {
	inter := asMap(rowExt["interaction"])
	if len(inter) == 0 {
		return nil
	}
	count := sqlitex.Int(inter["emotionCount"])
	var list []emotion
	for _, raw := range asSlice(inter["sampleEmotions"]) {
		e := asMap(raw)
		name := sqlitex.Str(e["name"])
		n := sqlitex.Int(e["count"])
		if name == "" || n <= 0 {
			continue
		}
		list = append(list, emotion{Name: name, Count: n})
	}
	if count <= 0 && len(list) == 0 {
		return nil
	}
	return &reactions{EmotionCount: count, SampleEmotions: list}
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

func reactionsLine(r *reactions) string {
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

func quoteLine(q *quote) string {
	if q == nil {
		return ""
	}
	if q.SenderName != "" {
		return "[引用 " + q.SenderName + ": " + q.Text + "]"
	}
	return "[引用: " + q.Text + "]"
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

func approvalText(content map[string]any) string {
	ext := firstAttachmentExt(content)
	if md := sqlitex.Str(ext["markdown"]); md != "" {
		return md
	}
	return sqlitex.Str(ext["title"])
}

func parseWorkCard(content map[string]any) *workCard {
	ext := firstAttachmentExt(content)
	c := &workCard{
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
				c.Fields = append(c.Fields, cardField{Name: strings.TrimSpace(f.K), Value: v})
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

func resolveLocal(a *attachment, candidates ...string) {
	list := collectCandidates(candidates...)
	a.candidates = list
	if len(list) > 0 {
		a.LocalPath = list[0]
	}
	for _, p := range list {
		if fileExists(p) {
			a.LocalPath = p
			a.LocalAvailable = new(true)
			return
		}
	}
	a.LocalAvailable = new(false)
}

func collectCandidates(candidates ...string) []string {
	var list []string
	seen := map[string]bool{}
	for _, p := range candidates {
		if p == "" || strings.HasPrefix(p, `\\`) || seen[p] {
			continue
		}
		seen[p] = true
		list = append(list, p)
	}
	return list
}

func decodeAttachment(att, ext, rowExt map[string]any, fromColumn bool, byName map[string]string, matchedContent map[string]any) attachment {
	a := attachment{Type: sqlitex.Int(att["type"]), URL: sqlitex.Str(att["url"]), Size: sqlitex.Int(att["size"])}
	a.Filename = firstNonEmpty(sqlitex.Str(ext["f_name"]), sqlitex.Str(rowExt["sp_fName"]))
	if a.Filename != "" || (fromColumn && (a.Type == CTFile || a.Type == CTFileCard || a.Type == CTCloudFile)) {
		a.FileSize = sqlitex.Int(ext["f_size"])
		if a.FileSize == 0 {
			a.FileSize = sqlitex.Int(rowExt["sp_fSize"])
		}
		a.FileType = firstNonEmpty(sqlitex.Str(ext["f_type"]), sqlitex.Str(ext["content_type"]), sqlitex.Str(ext["type"]))
		candidates := []string{sqlitex.Str(ext["path"]), sqlitex.Str(att["filepath"])}
		if matchedContent != nil {
			cext := asMap(matchedContent["extension"])
			candidates = append(candidates, sqlitex.Str(cext["path"]), sqlitex.Str(matchedContent["filepath"]))
		}
		candidates = append(candidates, byName[a.Filename])
		resolveLocal(&a, candidates...)
	}
	if md := sqlitex.Str(ext["markdown"]); md != "" {
		a.Markdown = md
	}
	if d := sqlitex.Str(ext["desc"]); d != "" {
		a.Description = d
	}
	return a
}

func contentAttachmentName(cam map[string]any) string {
	cext := asMap(cam["extension"])
	return firstNonEmpty(sqlitex.Str(cext["f_name"]), sqlitex.Str(cam["filename"]))
}

func attachmentURLConflict(rawURL, camURL string) bool {
	return rawURL != "" && camURL != "" && rawURL != camURL
}

func attachmentNameConflict(rawName, camName string) bool {
	return rawName != "" && camName != "" && rawName != camName
}

func matchContentAttachment(att, ext map[string]any, index int, contentAtts []any) map[string]any {
	if len(contentAtts) == 0 {
		return nil
	}
	url := sqlitex.Str(att["url"])
	name := firstNonEmpty(sqlitex.Str(ext["f_name"]), sqlitex.Str(att["filename"]))
	if url != "" {
		for _, item := range contentAtts {
			cam := asMap(item)
			if sqlitex.Str(cam["url"]) == url {
				return cam
			}
		}
	}
	if name != "" {
		var matches []map[string]any
		for _, item := range contentAtts {
			cam := asMap(item)
			if contentAttachmentName(cam) != name || attachmentURLConflict(url, sqlitex.Str(cam["url"])) {
				continue
			}
			matches = append(matches, cam)
		}
		if len(matches) == 1 {
			return matches[0]
		}
		if len(matches) > 1 {
			return nil
		}
	}
	if index >= 0 && index < len(contentAtts) {
		cam := asMap(contentAtts[index])
		if attachmentURLConflict(url, sqlitex.Str(cam["url"])) ||
			attachmentNameConflict(name, contentAttachmentName(cam)) {
			return nil
		}
		return cam
	}
	return nil
}

func parseAttachments(raw string, content, rowExt map[string]any) []attachment {
	out := []attachment{}
	contentAtts, _ := content["attachments"].([]any)
	byName := map[string]string{}
	ambiguousNames := map[string]bool{}
	for _, ca := range contentAtts {
		cam := asMap(ca)
		ext := asMap(cam["extension"])
		name := sqlitex.Str(ext["f_name"])
		if name == "" {
			name = sqlitex.Str(cam["filename"])
		}
		if fp := sqlitex.Str(cam["filepath"]); name != "" && fp != "" {
			if old, ok := byName[name]; ok && old != fp {
				ambiguousNames[name] = true
			} else {
				byName[name] = fp
			}
		}
	}
	for name := range ambiguousNames {
		delete(byName, name)
	}

	if raw != "" {
		var list []any
		if json.Unmarshal([]byte(raw), &list) == nil {
			for i, item := range list {
				att := asMap(item)
				ext := asMap(att["extension"])
				matched := matchContentAttachment(att, ext, i, contentAtts)
				if matched != nil {
					cext := asMap(matched["extension"])
					if sqlitex.Str(ext["markdown"]) == "" {
						ext["markdown"] = sqlitex.Str(cext["markdown"])
					}
					if sqlitex.Str(ext["desc"]) == "" {
						ext["desc"] = sqlitex.Str(cext["desc"])
					}
				}
				out = append(out, decodeAttachment(att, ext, rowExt, true, byName, matched))
			}
		}
	}

	if len(out) == 0 {
		for _, item := range contentAtts {
			att := asMap(item)
			ext := asMap(att["extension"])
			out = append(out, decodeAttachment(att, ext, rowExt, false, nil, nil))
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

func buildSearchText(content, rowExt map[string]any, attRaw, text string, card *workCard, skipMarkdown bool) string {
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

func cleanText(s string) string {
	return strings.ToValidUTF8(s, "")
}

func formatMS(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
}

func contentKind(ct int64, isSystem bool) string {
	if isSystem {
		return "system"
	}
	switch ct {
	case CTText:
		return "text"
	case CTImage:
		return "image"
	case CTRichText:
		return "rich"
	case 4, CTCloudFile, CTFile, CTFileCard:
		return "file"
	case CTWorkCard, CTInteractiveCard, CTMiniAppCard, 1201, CTApproval:
		return "card"
	case CTQuote:
		return "quote"
	case CTForward:
		return "forward"
	case CTMedia:
		return "media"
	case CTContact:
		return "contact"
	case CTSchedule:
		return "schedule"
	}
	return "other"
}

func queryRowMap(db *sql.DB, query string, args ...any) (map[string]any, bool) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, false
	}
	if !rows.Next() {
		return nil, false
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if rows.Scan(ptrs...) != nil {
		return nil, false
	}
	row := make(map[string]any, len(cols))
	for i, c := range cols {
		row[strings.ToLower(c)] = vals[i]
	}
	return row, true
}
