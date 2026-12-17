package reader

import (
	"database/sql"
	"encoding/json"
	"os"
	"strings"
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

var ValidContentKinds = []string{
	"text", "rich", "image", "file", "card", "quote",
	"forward", "media", "contact", "schedule", "system", "other",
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

	contentKind  string
	searchText   string
	ownText      string
	blurredPath  string
	quoteCid     string
	quoteMid     int64
	actionURL    string
	myReaction   bool
	isBotSender  bool
	threadParent string
}

const messageCols = `cid, mid, sender_id, sender_name, created_at, created_at_str, content_type, content_type_name, content_kind,
	text, own_text, search_text, is_mine, is_bot_sender, is_bot_conv, is_system, is_recalled, mentions_me, mentions_all,
	my_reaction, quote_cid, quote_mid, thread_parent_id, action_url, blurred_path, card_json, attachments_json, quote_json,
	reactions_json, media_json, contact_json, ding_json, at_ids_json`

type rowsScanner interface {
	Next() bool
	Scan(...any) error
	Err() error
}

type storedAttachment struct {
	Kind           string `json:"kind,omitempty"`
	Type           int64  `json:"type,omitempty"`
	URL            string `json:"url,omitempty"`
	Size           int64  `json:"size,omitempty"`
	Filename       string `json:"filename,omitempty"`
	FileSize       int64  `json:"file_size,omitempty"`
	FileType       string `json:"file_type,omitempty"`
	LocalAvailable *bool  `json:"local_available,omitempty"`
	LocalPath      string `json:"local_path,omitempty"`
	Markdown       string `json:"markdown,omitempty"`
	Description    string `json:"description,omitempty"`
	Cached         bool   `json:"cached,omitempty"`
	IsOriginal     bool   `json:"is_original,omitempty"`
}

func (m Message) OwnText() string {
	return m.ownText
}

func (m Message) SearchText() string {
	return m.searchText
}

func (m Message) ActionURL() string {
	return m.actionURL
}

func (r *Reader) scanMessage(rows rowsScanner) (Message, error) {
	var m Message
	var contentKind, text, ownText, searchText string
	var id, sender, created, ct int64
	var cid, senderName, createdStr, ctName string
	var isMine, isBotSender, isBotConv, isSystem, isRecalled, mentionsMe, mentionsAll, myReaction int64
	var quoteCID sql.NullString
	var quoteMID sql.NullInt64
	var threadParent, actionURL, blurredPath, cardJSON, attachmentsJSON, quoteJSON sql.NullString
	var reactionsJSON, mediaJSON, contactJSON, dingJSON, atIDsJSON sql.NullString
	if err := rows.Scan(&cid, &id, &sender, &senderName, &created, &createdStr, &ct, &ctName, &contentKind,
		&text, &ownText, &searchText, &isMine, &isBotSender, &isBotConv, &isSystem, &isRecalled, &mentionsMe, &mentionsAll,
		&myReaction, &quoteCID, &quoteMID, &threadParent, &actionURL, &blurredPath, &cardJSON, &attachmentsJSON, &quoteJSON,
		&reactionsJSON, &mediaJSON, &contactJSON, &dingJSON, &atIDsJSON); err != nil {
		return Message{}, err
	}
	m = Message{
		ID: id, CID: cid, ConversationTitle: r.ConvTitle(cid), SenderID: sender, SenderName: senderName,
		ContentType: ct, ContentTypeName: ctName, Text: text, CreatedAt: created, CreatedAtStr: createdStr,
		IsMine: isMine != 0, IsSystem: isSystem != 0, MentionsMe: mentionsMe != 0, MentionsAll: mentionsAll != 0,
		AtIDs: map[string]string{}, contentKind: contentKind, searchText: searchText, ownText: ownText,
		blurredPath: blurredPath.String, actionURL: actionURL.String, myReaction: myReaction != 0,
		isBotSender: isBotSender != 0, threadParent: threadParent.String,
		quoteCid: quoteCID.String, quoteMid: quoteMID.Int64,
	}
	if isRecalled != 0 {
		m.RecallStatus = 1
	}
	if atIDsJSON.Valid && atIDsJSON.String != "" {
		json.Unmarshal([]byte(atIDsJSON.String), &m.AtIDs)
		if m.AtIDs == nil {
			m.AtIDs = map[string]string{}
		}
	}
	if cardJSON.Valid && cardJSON.String != "" {
		var card WorkCard
		if json.Unmarshal([]byte(cardJSON.String), &card) == nil {
			m.Card = &card
		}
	}
	if quoteJSON.Valid && quoteJSON.String != "" {
		var q Quote
		if json.Unmarshal([]byte(quoteJSON.String), &q) == nil {
			m.Quote = &q
		}
	}
	if reactionsJSON.Valid && reactionsJSON.String != "" {
		var rx Reactions
		if json.Unmarshal([]byte(reactionsJSON.String), &rx) == nil {
			m.Reactions = &rx
		}
	}
	if mediaJSON.Valid && mediaJSON.String != "" {
		var media MediaLink
		if json.Unmarshal([]byte(mediaJSON.String), &media) == nil {
			m.Media = &media
		}
	}
	if contactJSON.Valid && contactJSON.String != "" {
		var c Contact
		if json.Unmarshal([]byte(contactJSON.String), &c) == nil {
			m.Contact = &c
		}
	}
	if dingJSON.Valid && dingJSON.String != "" {
		var d Ding
		if json.Unmarshal([]byte(dingJSON.String), &d) == nil {
			m.Ding = &d
		}
	}
	m.Attachments = []Attachment{}
	if attachmentsJSON.Valid && attachmentsJSON.String != "" {
		var stored []storedAttachment
		if json.Unmarshal([]byte(attachmentsJSON.String), &stored) == nil {
			var info *ImageInfo
			for _, s := range stored {
				switch s.Kind {
				case "image_info":
					if info == nil {
						info = &ImageInfo{Images: []Image{}}
					}
				case "image":
					if info == nil {
						info = &ImageInfo{Images: []Image{}}
					}
					info.Images = append(info.Images, Image{
						FileSize: s.FileSize, URL: s.URL, Cached: s.Cached, LocalPath: s.LocalPath, IsOriginal: s.IsOriginal,
					})
				default:
					m.Attachments = append(m.Attachments, Attachment{
						Type: s.Type, URL: s.URL, Size: s.Size, Filename: s.Filename, FileSize: s.FileSize,
						FileType: s.FileType, LocalAvailable: s.LocalAvailable, LocalPath: s.LocalPath,
						Markdown: s.Markdown, Description: s.Description,
					})
				}
			}
			if info != nil {
				m.ImageInfo = info
			}
		}
	}
	refreshLocalState(&m)
	return m, nil
}

func localFileSize(p string) (int64, bool) {
	if p == "" || strings.HasPrefix(p, `\\`) {
		return 0, false
	}
	st, err := os.Stat(p)
	if err != nil {
		return 0, false
	}
	return st.Size(), true
}

func refreshLocalState(m *Message) {
	for i := range m.Attachments {
		a := &m.Attachments[i]
		if a.LocalAvailable == nil && a.LocalPath == "" {
			continue
		}
		_, ok := localFileSize(a.LocalPath)
		avail := ok
		a.LocalAvailable = &avail
	}
	if m.ImageInfo == nil {
		return
	}
	if len(m.ImageInfo.Images) == 0 && m.blurredPath != "" {
		if size, ok := localFileSize(m.blurredPath); ok && size > 500 {
			m.ImageInfo.Images = append(m.ImageInfo.Images, Image{FileSize: size, Cached: true, LocalPath: m.blurredPath})
		}
	}
	for i := range m.ImageInfo.Images {
		img := &m.ImageInfo.Images[i]
		img.Cached = false
		img.FileSize = 0
		if size, ok := localFileSize(img.LocalPath); ok && size > 500 {
			img.Cached = true
			img.FileSize = size
		}
	}
	m.ImageInfo.FileSize = 0
	m.ImageInfo.URL = ""
	m.ImageInfo.Cached = false
	m.ImageInfo.LocalPath = ""
	m.ImageInfo.IsOriginal = false
	if len(m.ImageInfo.Images) > 0 {
		p := m.ImageInfo.Images[0]
		m.ImageInfo.FileSize, m.ImageInfo.URL, m.ImageInfo.Cached, m.ImageInfo.LocalPath, m.ImageInfo.IsOriginal = p.FileSize, p.URL, p.Cached, p.LocalPath, p.IsOriginal
	}
}

func (r *Reader) scanMessages(rows rowsScanner) ([]Message, error) {
	out := []Message{}
	for rows.Next() {
		m, err := r.scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func isNoReplyContent(m *Message) bool {
	switch m.ContentType {
	case CTSchedule, CTInteractiveCard, CTMiniAppCard, 1201:
		return true
	case CTWorkCard:
		return m.Card != nil
	}
	return false
}
