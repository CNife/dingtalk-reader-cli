package reader

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

type ConvQuery struct {
	Keyword         string
	Type            string
	UnreadOnly      bool
	AwaitingReply   bool
	NoTop           bool
	NoBots          bool
	ProjectOnly     bool
	ActiveSince     string
	IncludeArchived bool
	Limit           int
	Offset          int
}

var ErrInvalidQuery = errors.New("参数错误")

type Query struct {
	Date        string
	From        string
	To          string
	CID         string
	Sender      string
	MentionsMe  bool
	MentionsAll bool
	NoBots      bool
	Type        string
	Limit       int
	Offset      int
}

type Awaiting struct {
	CID          string `json:"cid"`
	Title        string `json:"title"`
	Type         string `json:"type"`
	Reason       string `json:"reason"`
	LastSender   string `json:"last_sender"`
	LastSenderID int64  `json:"last_sender_id"`
	LastMID      int64  `json:"last_mid"`
	LastTime     int64  `json:"last_time"`
	LastAt       string `json:"last_at"`
	LastText     string `json:"last_text"`
}

func validateQuery(q Query) error {
	if q.Date != "" && (q.From != "" || q.To != "") {
		return errors.New("--date 与 --from/--to 不能同时使用")
	}
	return nil
}

func (r *Reader) Conversations(q ConvQuery) (int, []Conversation, error) {
	var since int64
	hasSince := false
	if q.ActiveSince != "" {
		v, err := parseInstant(q.ActiveSince)
		if err != nil {
			return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
		}
		since, hasSince = v, true
	}
	kw := strings.ToLower(strings.TrimSpace(q.Keyword))
	var awaiting map[string]*Awaiting
	if q.AwaitingReply {
		list, err := r.AwaitingReplies()
		if err != nil {
			return 0, nil, err
		}
		awaiting = map[string]*Awaiting{}
		for i := range list {
			awaiting[list[i].CID] = &list[i]
		}
	}
	var hits []Conversation
	for _, c := range r.convs {
		if !q.IncludeArchived && c.IsArchived {
			continue
		}
		if q.Type != "" && c.Type != q.Type {
			continue
		}
		if q.ProjectOnly && !c.IsProject {
			continue
		}
		if q.NoBots && c.IsBot {
			continue
		}
		if q.UnreadOnly && c.UnreadCount <= 0 {
			continue
		}
		if hasSince && c.LastModify < since {
			continue
		}
		if kw != "" && !strings.Contains(c.search, kw) {
			continue
		}
		if awaiting != nil {
			a, ok := awaiting[c.CID]
			if !ok {
				continue
			}
			c.Awaiting = a
		}
		hits = append(hits, c)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.IsArchived != b.IsArchived {
			return !a.IsArchived
		}
		if !q.NoTop && a.IsTop != b.IsTop {
			return a.IsTop
		}
		return a.LastModify > b.LastModify
	})
	total := len(hits)
	if q.Offset >= total || total == 0 {
		return total, []Conversation{}, nil
	}
	end := total
	if q.Limit > 0 && q.Limit < total-q.Offset {
		end = q.Offset + q.Limit
	}
	return total, hits[q.Offset:end], nil
}

func (r *Reader) botSenderCond() (string, []any) {
	if len(r.botIDs) == 0 {
		return "", nil
	}
	args := make([]any, len(r.botIDs))
	for i, id := range r.botIDs {
		args[i] = id
	}
	return "senderId NOT IN (" + placeholders(len(r.botIDs)) + ")", args
}

func (r *Reader) botCIDCond() (string, []any) {
	if len(r.botCIDs) == 0 {
		return "", nil
	}
	args := make([]any, len(r.botCIDs))
	for i, id := range r.botCIDs {
		args[i] = id
	}
	return "cid NOT IN (" + placeholders(len(r.botCIDs)) + ")", args
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func (r *Reader) mentionKeyCond() (string, []any) {
	return `(json_valid(atIds) AND EXISTS (SELECT 1 FROM json_each(atIds) WHERE json_each.key = ?))`,
		[]any{strconv.FormatInt(r.myUID, 10)}
}

func mentionsMatch(m Message, q Query) bool {
	if !q.MentionsMe && !q.MentionsAll {
		return true
	}
	return (q.MentionsMe && m.MentionsMe) || (q.MentionsAll && m.MentionsAll)
}

func (r *Reader) messageConds(cid string, from, to int64, hasFrom, hasTo bool, q Query, senders []int64) (string, []any) {
	conds := []string{"recallStatus = 0"}
	var args []any
	if cid != "" {
		conds = append(conds, "cid = ?")
		args = append(args, cid)
	}
	if hasFrom {
		conds = append(conds, "createdAt >= ?")
		args = append(args, from)
	}
	if hasTo {
		conds = append(conds, "createdAt < ?")
		args = append(args, to)
	}
	if len(senders) > 0 {
		conds = append(conds, "senderId IN ("+placeholders(len(senders))+")")
		for _, id := range senders {
			args = append(args, id)
		}
	}
	if q.NoBots {
		if cond, a := r.botSenderCond(); cond != "" {
			conds = append(conds, cond)
			args = append(args, a...)
		}
		if cid == "" {
			if cond, a := r.botCIDCond(); cond != "" {
				conds = append(conds, cond)
				args = append(args, a...)
			}
		}
	}
	return strings.Join(conds, " AND "), args
}

func (r *Reader) selectMessages(tables []string, where string, order string, limit, offset int, args []any) ([]Message, error) {
	var parts []string
	var queryArgs []any
	for _, t := range tables {
		parts = append(parts, `SELECT `+r.columns(t)+` FROM "`+t+`" WHERE `+where)
		queryArgs = append(queryArgs, args...)
	}
	union := strings.Join(parts, " UNION ALL ")
	sqlText := `SELECT * FROM (` + union + `) ORDER BY ` + order
	if limit > 0 || offset > 0 {
		sqlText += ` LIMIT ? OFFSET ?`
		queryArgs = append(queryArgs, limit, offset)
	}
	rows, err := r.db.Query(sqlText, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return r.scanMessages(rows, true, true)
}

func (r *Reader) Messages(cid string, q Query) (int, []Message, error) {
	if err := validateQuery(q); err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	from, to, hasFrom, hasTo, err := parseRange(q)
	if err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	var senders []int64
	if q.Sender != "" {
		senders = r.ResolveSenders(q.Sender)
		if len(senders) == 0 {
			return 0, []Message{}, nil
		}
	}
	if cid != "" {
		table := r.cidTable[cid]
		if table == "" {
			return 0, []Message{}, nil
		}
		if q.NoBots {
			if c := r.convByID[cid]; c != nil && c.IsBot {
				return 0, []Message{}, nil
			}
		}
		where, args := r.messageConds(cid, from, to, hasFrom, hasTo, q, senders)
		if q.MentionsMe || q.MentionsAll {
			sqlText := `SELECT ` + r.columns(table) + ` FROM "` + table + `" WHERE ` + where + ` ORDER BY createdAt DESC, mid DESC`
			return r.scanMentionPage(sqlText, args, q, true)
		}
		var total int
		if err := r.db.QueryRow(`SELECT COUNT(*) FROM "`+table+`" WHERE `+where, args...).Scan(&total); err != nil {
			return 0, nil, err
		}
		if total == 0 {
			return 0, []Message{}, nil
		}
		query := `SELECT ` + r.columns(table) + ` FROM "` + table + `" WHERE ` + where + ` ORDER BY createdAt ASC, mid ASC`
		queryArgs := append([]any{}, args...)
		if q.Limit > 0 || q.Offset > 0 {
			start, n := pageBounds(total, q.Offset, q.Limit)
			if n == 0 {
				return total, []Message{}, nil
			}
			query += ` LIMIT ? OFFSET ?`
			queryArgs = append(queryArgs, n, start)
		}
		rows, err := r.db.Query(query, queryArgs...)
		if err != nil {
			return 0, nil, err
		}
		defer rows.Close()
		msgs, err := r.scanMessages(rows, true, true)
		if msgs == nil {
			msgs = []Message{}
		}
		return total, msgs, err
	}

	if len(r.tables) == 0 {
		return 0, []Message{}, nil
	}
	where, args := r.messageConds("", from, to, hasFrom, hasTo, q, senders)
	if q.MentionsMe || q.MentionsAll {
		var parts []string
		var queryArgs []any
		for _, t := range r.tables {
			parts = append(parts, `SELECT `+r.columns(t)+` FROM "`+t+`" WHERE `+where)
			queryArgs = append(queryArgs, args...)
		}
		sqlText := `SELECT * FROM (` + strings.Join(parts, " UNION ALL ") + `) ORDER BY createdAt DESC, mid DESC`
		return r.scanMentionPage(sqlText, queryArgs, q, false)
	}
	var parts []string
	var countArgs []any
	for _, t := range r.tables {
		parts = append(parts, `SELECT `+r.columns(t)+` FROM "`+t+`" WHERE `+where)
		countArgs = append(countArgs, args...)
	}
	union := strings.Join(parts, " UNION ALL ")
	var total int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM (`+union+`)`, countArgs...).Scan(&total); err != nil {
		return 0, nil, err
	}
	if total == 0 {
		return 0, []Message{}, nil
	}
	offset := max(0, q.Offset)
	if offset >= total {
		return total, []Message{}, nil
	}
	limit := q.Limit
	if limit <= 0 || limit > total-offset {
		limit = total - offset
	}
	msgs, err := r.selectMessages(r.tables, where, "createdAt DESC, mid DESC", limit, offset, args)
	if msgs == nil {
		msgs = []Message{}
	}
	return total, msgs, err
}

func pageBounds(total, offset, limit int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return 0, 0
	}
	n := limit
	if n <= 0 || total-offset < n {
		n = total - offset
	}
	start := total - offset - n
	if start < 0 {
		start = 0
	}
	return start, n
}

func (r *Reader) scanMentionPage(sqlText string, args []any, q Query, ascending bool) (int, []Message, error) {
	rows, err := r.db.Query(sqlText, args...)
	if err != nil {
		return 0, nil, err
	}
	offset := max(0, q.Offset)
	total := 0
	hits := []Message{}
	for rows.Next() {
		m, err := r.scanMessage(rows, false, false)
		if err != nil {
			rows.Close()
			return 0, nil, err
		}
		if !mentionsMatch(m, q) {
			continue
		}
		idx := total
		total++
		if idx < offset {
			continue
		}
		if q.Limit > 0 && len(hits) >= q.Limit {
			continue
		}
		hits = append(hits, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, nil, err
	}
	rows.Close()
	if ascending {
		for i, j := 0, len(hits)-1; i < j; i, j = i+1, j-1 {
			hits[i], hits[j] = hits[j], hits[i]
		}
	}
	for i := range hits {
		r.resolveMessageQuote(&hits[i])
		r.attachImage(&hits[i])
	}
	return total, hits, nil
}

func parseSearchTerms(query string) []string {
	query = strings.TrimSpace(query)
	var terms []string
	for len(query) > 0 {
		if query[0] == '"' {
			if j := strings.IndexByte(query[1:], '"'); j >= 0 {
				if text := strings.TrimSpace(query[1 : 1+j]); text != "" {
					terms = append(terms, strings.ToLower(text))
				}
				query = strings.TrimSpace(query[1+j+1:])
				continue
			}
			if text := strings.TrimSpace(query[1:]); text != "" {
				terms = append(terms, strings.ToLower(text))
			}
			break
		}
		j := strings.IndexAny(query, " \t\r\n")
		if j < 0 {
			terms = append(terms, strings.ToLower(query))
			break
		}
		if word := strings.TrimSpace(query[:j]); word != "" {
			terms = append(terms, strings.ToLower(word))
		}
		query = strings.TrimSpace(query[j:])
	}
	return terms
}

func matchSearchText(text string, terms []string) bool {
	lower := strings.ToLower(text)
	for _, term := range terms {
		if !strings.Contains(lower, term) {
			return false
		}
	}
	return true
}

func (r *Reader) Search(keyword string, q Query) (int, []Message, error) {
	terms := parseSearchTerms(keyword)
	if len(terms) == 0 {
		return 0, nil, errors.New("搜索词不能为空")
	}
	return r.SearchTerms(terms, q)
}

func (r *Reader) SearchTerms(terms []string, q Query) (int, []Message, error) {
	cleaned := make([]string, 0, len(terms))
	for _, t := range terms {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	if len(cleaned) == 0 {
		return 0, nil, errors.New("搜索词不能为空")
	}
	if err := validateQuery(q); err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	from, to, hasFrom, hasTo, err := parseRange(q)
	if err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	var senders []int64
	if q.Sender != "" {
		senders = r.ResolveSenders(q.Sender)
		if len(senders) == 0 {
			return 0, []Message{}, nil
		}
	}
	tables := r.tables
	if q.CID != "" {
		if q.NoBots {
			if c := r.convByID[q.CID]; c != nil && c.IsBot {
				return 0, []Message{}, nil
			}
		}
		t := r.cidTable[q.CID]
		if t == "" {
			return 0, []Message{}, nil
		}
		tables = []string{t}
	}
	if len(tables) == 0 {
		return 0, []Message{}, nil
	}
	where, args := r.messageConds(q.CID, from, to, hasFrom, hasTo, q, senders)
	var parts []string
	var queryArgs []any
	for _, t := range tables {
		parts = append(parts, `SELECT `+r.columns(t)+` FROM "`+t+`" WHERE `+where)
		queryArgs = append(queryArgs, args...)
	}
	sqlText := `SELECT * FROM (` + strings.Join(parts, " UNION ALL ") + `) ORDER BY createdAt DESC, mid DESC`
	rows, err := r.db.Query(sqlText, queryArgs...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()

	offset := max(0, q.Offset)
	hits := []Message{}
	total := 0
	for rows.Next() {
		m, err := r.scanMessage(rows, true, false)
		if err != nil {
			return 0, nil, err
		}
		if q.Type != "" {
			c := r.convByID[m.CID]
			if c == nil || c.Type != q.Type {
				continue
			}
		}
		if !mentionsMatch(m, q) {
			continue
		}
		if !matchSearchText(m.searchText, cleaned) {
			continue
		}
		idx := total
		total++
		if idx < offset {
			continue
		}
		if q.Limit > 0 && len(hits) >= q.Limit {
			continue
		}
		hits = append(hits, m)
	}
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	if len(hits) == 0 {
		return total, []Message{}, nil
	}
	rows.Close()
	for i := range hits {
		r.attachImage(&hits[i])
	}
	return total, hits, nil
}

func (r *Reader) Around(cid string, mid int64, context int, noBots bool) (int, []Message, error) {
	if context < 0 {
		context = 0
	}
	table := r.cidTable[cid]
	if table == "" {
		return 0, nil, fmt.Errorf("未找到会话 %s", cid)
	}
	if noBots {
		if c := r.convByID[cid]; c != nil && c.IsBot {
			return 0, []Message{}, nil
		}
	}
	cols := r.columns(table)
	var target Message
	found := false
	rows, err := r.db.Query(`SELECT `+cols+` FROM "`+table+`" WHERE cid = ? AND mid = ? AND recallStatus = 0`, cid, mid)
	if err != nil {
		return 0, nil, err
	}
	if rows.Next() {
		target, err = r.scanMessage(rows, true, true)
		if err != nil {
			rows.Close()
			return 0, nil, err
		}
		found = true
	}
	rows.Close()
	if !found {
		return 0, nil, fmt.Errorf("未找到消息 mid=%d", mid)
	}
	if noBots && r.isBotSender(target.SenderID) {
		return 0, []Message{}, nil
	}

	botCond := ""
	var botArgs []any
	if noBots {
		botCond, botArgs = r.botSenderCond()
		if botCond != "" {
			botCond = " AND " + botCond
		}
	}
	beforeQuery := `SELECT ` + cols + ` FROM "` + table + `" WHERE cid = ? AND recallStatus = 0
		AND (createdAt < ? OR (createdAt = ? AND mid < ?))` + botCond + ` ORDER BY createdAt DESC, mid DESC LIMIT ?`
	beforeArgs := append([]any{cid, target.CreatedAt, target.CreatedAt, mid}, botArgs...)
	beforeArgs = append(beforeArgs, context)
	before, err := r.collect(beforeQuery, beforeArgs...)
	if err != nil {
		return 0, nil, err
	}
	for i, j := 0, len(before)-1; i < j; i, j = i+1, j-1 {
		before[i], before[j] = before[j], before[i]
	}
	afterQuery := `SELECT ` + cols + ` FROM "` + table + `" WHERE cid = ? AND recallStatus = 0
		AND (createdAt > ? OR (createdAt = ? AND mid > ?))` + botCond + ` ORDER BY createdAt ASC, mid ASC LIMIT ?`
	afterArgs := append([]any{cid, target.CreatedAt, target.CreatedAt, mid}, botArgs...)
	afterArgs = append(afterArgs, context)
	after, err := r.collect(afterQuery, afterArgs...)
	if err != nil {
		return 0, nil, err
	}
	out := append(before, target)
	out = append(out, after...)
	return len(out), out, nil
}

func (r *Reader) collect(query string, args ...any) ([]Message, error) {
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := r.scanMessages(rows, true, true)
	if msgs == nil {
		msgs = []Message{}
	}
	return msgs, err
}

func (r *Reader) AwaitingReplies() ([]Awaiting, error) {
	out := []Awaiting{}
	for i := range r.convs {
		c := &r.convs[i]
		table := r.cidTable[c.CID]
		if table == "" {
			continue
		}
		switch c.Type {
		case "single":
			m, err := r.newestVisible(table, c.CID)
			if err != nil {
				return nil, err
			}
			if m == nil || m.IsMine {
				continue
			}
			out = append(out, awaitingOf(c, m, "单聊未回复"))
		case "group":
			m, err := r.newestMention(table, c.CID)
			if err != nil {
				return nil, err
			}
			if m == nil {
				continue
			}
			lastMineAt, lastMineMID := r.latestMine(table, c.CID)
			if lastMineAt > m.CreatedAt || (lastMineAt == m.CreatedAt && lastMineMID > m.ID) {
				continue
			}
			out = append(out, awaitingOf(c, m, "群里@我未回复"))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LastTime != out[j].LastTime {
			return out[i].LastTime > out[j].LastTime
		}
		return out[i].CID < out[j].CID
	})
	return out, nil
}

func awaitingOf(c *Conversation, m *Message, reason string) Awaiting {
	text := strings.Join(strings.Fields(m.Text), " ")
	return Awaiting{
		CID: c.CID, Title: c.Title, Type: c.Type, Reason: reason,
		LastSender: m.SenderName, LastSenderID: m.SenderID, LastMID: m.ID,
		LastTime: m.CreatedAt, LastAt: m.CreatedAtStr, LastText: truncRunes(text, 200),
	}
}

func (r *Reader) newestVisible(table, cid string) (*Message, error) {
	rows, err := r.db.Query(`SELECT `+r.columns(table)+` FROM "`+table+`" WHERE cid = ? AND recallStatus = 0
		ORDER BY createdAt DESC, mid DESC`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := r.scanMessage(rows, false, false)
		if err != nil {
			return nil, err
		}
		if m.IsSystem {
			continue
		}
		r.resolveMessageQuote(&m)
		return &m, nil
	}
	return nil, rows.Err()
}

func (r *Reader) newestMention(table, cid string) (*Message, error) {
	cond, condArgs := r.mentionKeyCond()
	args := append([]any{cid}, condArgs...)
	rows, err := r.db.Query(`SELECT `+r.columns(table)+` FROM "`+table+`" WHERE cid = ? AND recallStatus = 0
		AND `+cond+` ORDER BY createdAt DESC, mid DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := r.scanMessage(rows, false, false)
		if err != nil {
			return nil, err
		}
		if m.IsMine || m.IsSystem || !m.MentionsMe || m.MentionsAll {
			continue
		}
		r.resolveMessageQuote(&m)
		return &m, nil
	}
	return nil, rows.Err()
}

func (r *Reader) latestMine(table, cid string) (int64, int64) {
	var created, mid any
	err := r.db.QueryRow(`SELECT createdAt, mid FROM "`+table+`" WHERE cid = ? AND senderId = ? AND recallStatus = 0
		AND NOT (`+systemMsgCond+`) ORDER BY createdAt DESC, mid DESC LIMIT 1`, cid, r.myUID).Scan(&created, &mid)
	if err != nil {
		return 0, 0
	}
	return sqlitex.Int(created), sqlitex.Int(mid)
}
