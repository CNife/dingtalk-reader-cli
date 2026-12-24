package reader

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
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
	AwaitingSince   string
	IncludeArchived bool
	Limit           int
	Offset          int
}

var ErrInvalidQuery = errors.New("参数错误")

var ErrNotFound = errors.New("未找到")

type Query struct {
	Date            string
	From            string
	To              string
	CID             string
	CIDs            []string
	Sender          string
	MentionsMe      bool
	MentionsAll     bool
	NoBots          bool
	Type            string
	IncludeRecalled bool
	Limit           int
	Offset          int
	ContentKinds    []string
	MatchAny        bool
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

func ValidateQuery(q Query) error {
	if err := validateQuery(q); err != nil {
		return err
	}
	_, _, _, _, err := parseRange(q)
	return err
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
	awaitingSinceMS, awaitingHasSince, err := awaitingSinceCutoff(q.AwaitingSince)
	if err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	kw := strings.ToLower(strings.TrimSpace(q.Keyword))
	var awaiting map[string]*Awaiting
	if q.AwaitingReply {
		list, err := r.awaitingRepliesSince(awaitingSinceMS, awaitingHasSince)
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

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

func (r *Reader) messageConds(cids []string, from, to int64, hasFrom, hasTo bool, q Query, senders []int64) (string, []any) {
	conds := []string{"1 = 1"}
	var args []any
	if !q.IncludeRecalled {
		conds = append(conds, "is_recalled = 0")
	}
	if len(q.CIDs) == 1 {
		conds = append(conds, "cid = ?")
		args = append(args, q.CIDs[0])
	} else if len(q.CIDs) > 1 {
		conds = append(conds, "cid IN ("+placeholders(len(q.CIDs))+")")
		for _, cid := range q.CIDs {
			args = append(args, cid)
		}
	}
	if hasFrom {
		conds = append(conds, "created_at >= ?")
		args = append(args, from)
	}
	if hasTo {
		conds = append(conds, "created_at < ?")
		args = append(args, to)
	}
	if len(senders) > 0 {
		conds = append(conds, "sender_id IN ("+placeholders(len(senders))+")")
		for _, id := range senders {
			args = append(args, id)
		}
	}
	if q.NoBots {
		conds = append(conds, "is_bot_sender = 0")
		if len(q.CIDs) != 1 {
			conds = append(conds, "is_bot_conv = 0")
		}
	}
	if q.MentionsMe || q.MentionsAll {
		switch {
		case q.MentionsMe && q.MentionsAll:
			conds = append(conds, "(mentions_me = 1 OR mentions_all = 1)")
		case q.MentionsMe:
			conds = append(conds, "mentions_me = 1")
		default:
			conds = append(conds, "mentions_all = 1")
		}
	}
	if len(q.ContentKinds) > 0 {
		conds = append(conds, "content_kind IN ("+placeholders(len(q.ContentKinds))+")")
		for _, kind := range q.ContentKinds {
			args = append(args, kind)
		}
	}
	return strings.Join(conds, " AND "), args
}

func (r *Reader) countMessages(where string, args []any) (int, error) {
	var total int
	err := r.db.QueryRow(`SELECT count(*) FROM messages WHERE `+where, args...).Scan(&total)
	return total, err
}

func (r *Reader) collectMessages(where string, args []any, order string, limit, offset int) ([]Message, error) {
	query := `SELECT ` + messageCols + ` FROM messages WHERE ` + where + ` ORDER BY ` + order
	qargs := append([]any{}, args...)
	if limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		qargs = append(qargs, limit, offset)
	} else if offset > 0 {
		query += ` LIMIT -1 OFFSET ?`
		qargs = append(qargs, offset)
	}
	rows, err := r.db.Query(query, qargs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := r.scanMessages(rows)
	if msgs == nil {
		msgs = []Message{}
	}
	return msgs, err
}

func (r *Reader) newMessageWhere(cid string, q Query) (string, []any, bool, error) {
	if err := validateQuery(q); err != nil {
		return "", nil, false, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	from, to, hasFrom, hasTo, err := parseRange(q)
	if err != nil {
		return "", nil, false, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	var senders []int64
	if q.Sender != "" {
		senders = r.ResolveSenders(q.Sender)
		if len(senders) == 0 {
			return "", nil, false, nil
		}
	}
	cids := append([]string{}, q.CIDs...)
	if cid != "" {
		cids = append([]string{cid}, cids...)
	}
	q.CIDs = cids
	if len(cids) == 1 {
		if q.NoBots {
			if c := r.convByID[cids[0]]; c != nil && c.IsBot {
				return "", nil, false, nil
			}
		}
		if c := r.convByID[cids[0]]; c == nil {
			var one int
			if err := r.db.QueryRow(`SELECT 1 FROM messages WHERE cid = ? LIMIT 1`, cids[0]).Scan(&one); err != nil {
				return "", nil, false, nil
			}
		}
	}
	where, args := r.messageConds(cids, from, to, hasFrom, hasTo, q, senders)
	return where, args, true, nil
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

func (r *Reader) Messages(cid string, q Query) (int, []Message, error) {
	cids := append([]string{}, q.CIDs...)
	if cid != "" {
		cids = append([]string{cid}, cids...)
	}
	q.CIDs = cids
	where, args, ok, err := r.newMessageWhere("", q)
	if err != nil {
		return 0, nil, err
	}
	if !ok {
		return 0, []Message{}, nil
	}
	total, err := r.countMessages(where, args)
	if err != nil {
		return 0, nil, err
	}
	if total == 0 {
		return 0, []Message{}, nil
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	if len(cids) == 1 {
		start, n := pageBounds(total, offset, q.Limit)
		if n == 0 {
			return total, []Message{}, nil
		}
		msgs, err := r.collectMessages(where, args, "created_at ASC, mid ASC", n, start)
		if err != nil {
			return 0, nil, err
		}
		return total, msgs, nil
	}
	if offset >= total {
		return total, []Message{}, nil
	}
	limit := q.Limit
	if limit <= 0 || limit > total-offset {
		limit = total - offset
	}
	msgs, err := r.collectMessages(where, args, "created_at DESC, mid DESC", limit, offset)
	if err != nil {
		return 0, nil, err
	}
	return total, msgs, nil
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
	where, args, ok, err := r.newMessageWhere(q.CID, q)
	if err != nil {
		return 0, nil, err
	}
	if !ok {
		return 0, []Message{}, nil
	}
	termConds := make([]string, 0, len(cleaned))
	for _, term := range cleaned {
		termConds = append(termConds, "instr(search_text, ?) > 0")
		args = append(args, term)
	}
	if q.MatchAny {
		where += " AND (" + strings.Join(termConds, " OR ") + ")"
	} else {
		where += " AND " + strings.Join(termConds, " AND ")
	}
	if q.Type != "" {
		where += " AND cid IN (SELECT cid FROM conversations WHERE type = ?)"
		args = append(args, q.Type)
	}
	total, err := r.countMessages(where, args)
	if err != nil {
		return 0, nil, err
	}
	if total == 0 {
		return 0, []Message{}, nil
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return total, []Message{}, nil
	}
	limit := q.Limit
	if limit <= 0 || limit > total-offset {
		limit = total - offset
	}
	msgs, err := r.collectMessages(where, args, "created_at DESC, mid DESC", limit, offset)
	if err != nil {
		return 0, nil, err
	}
	return total, msgs, nil
}

func (r *Reader) AroundWindow(cid string, mid int64, before, after int, noBots bool, includeRecalled bool, contentKinds []string) (int, []Message, error) {
	if before < 0 {
		before = 0
	}
	if after < 0 {
		after = 0
	}
	recallCond := "is_recalled = 0"
	if includeRecalled {
		recallCond = "1 = 1"
	}
	target, err := r.queryOne(`SELECT `+messageCols+` FROM messages WHERE cid = ? AND mid = ? AND `+recallCond, cid, mid)
	if err != nil {
		return 0, nil, err
	}
	if target == nil {
		return 0, nil, fmt.Errorf("%w：未找到指定消息", ErrNotFound)
	}
	beforeMsgs, afterMsgs, err := r.neighborSides(cid, target.CreatedAt, mid, before, after, noBots, includeRecalled, contentKinds)
	if err != nil {
		return 0, nil, err
	}
	out := make([]Message, 0, len(beforeMsgs)+1+len(afterMsgs))
	out = append(out, beforeMsgs...)
	out = append(out, *target)
	out = append(out, afterMsgs...)
	return len(out), out, nil
}

func (r *Reader) Neighbors(cid string, created, mid int64, before, after int, noBots bool, includeRecalled bool, contentKinds []string) ([]Message, error) {
	beforeMsgs, afterMsgs, err := r.neighborSides(cid, created, mid, before, after, noBots, includeRecalled, contentKinds)
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(beforeMsgs)+len(afterMsgs))
	out = append(out, beforeMsgs...)
	out = append(out, afterMsgs...)
	return out, nil
}

func (r *Reader) neighborSides(cid string, created, mid int64, before, after int, noBots bool, includeRecalled bool, contentKinds []string) ([]Message, []Message, error) {
	neighbor := "is_recalled = 0"
	if includeRecalled {
		neighbor = "1 = 1"
	}
	var args []any
	if noBots {
		neighbor += " AND is_bot_sender = 0"
	}
	if len(contentKinds) > 0 {
		neighbor += " AND content_kind IN (" + placeholders(len(contentKinds)) + ")"
		for _, kind := range contentKinds {
			args = append(args, kind)
		}
	}
	beforeMsgs := []Message{}
	if before > 0 {
		qargs := append([]any{cid}, args...)
		qargs = append(qargs, created, created, mid, before)
		beforeQuery := `SELECT ` + messageCols + ` FROM messages WHERE cid = ? AND ` + neighbor + `
			AND (created_at < ? OR (created_at = ? AND mid < ?)) ORDER BY created_at DESC, mid DESC LIMIT ?`
		var err error
		beforeMsgs, err = r.collectMessagesRaw(beforeQuery, qargs...)
		if err != nil {
			return nil, nil, err
		}
		for i, j := 0, len(beforeMsgs)-1; i < j; i, j = i+1, j-1 {
			beforeMsgs[i], beforeMsgs[j] = beforeMsgs[j], beforeMsgs[i]
		}
	}
	afterMsgs := []Message{}
	if after > 0 {
		qargs := append([]any{cid}, args...)
		qargs = append(qargs, created, created, mid, after)
		afterQuery := `SELECT ` + messageCols + ` FROM messages WHERE cid = ? AND ` + neighbor + `
			AND (created_at > ? OR (created_at = ? AND mid > ?)) ORDER BY created_at ASC, mid ASC LIMIT ?`
		var err error
		afterMsgs, err = r.collectMessagesRaw(afterQuery, qargs...)
		if err != nil {
			return nil, nil, err
		}
	}
	return beforeMsgs, afterMsgs, nil
}

func (r *Reader) QuoteChain(cid string, mid int64, maxDepth int) ([]Message, error) {
	if maxDepth <= 0 {
		maxDepth = 10
	}
	visited := map[string]bool{}
	visited[quoteKey(cid, mid)] = true
	chain := []Message{}
	currentCID, currentMID := cid, mid
	for range maxDepth {
		var quoteCID sql.NullString
		var quoteMID sql.NullInt64
		err := r.db.QueryRow(`SELECT quote_cid, quote_mid FROM messages WHERE cid = ? AND mid = ?`, currentCID, currentMID).Scan(&quoteCID, &quoteMID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
			return nil, err
		}
		if !quoteMID.Valid || quoteMID.Int64 == 0 || quoteCID.String == "" {
			break
		}
		key := quoteKey(quoteCID.String, quoteMID.Int64)
		if visited[key] {
			break
		}
		visited[key] = true
		m, err := r.queryOne(`SELECT `+messageCols+` FROM messages WHERE cid = ? AND mid = ?`, quoteCID.String, quoteMID.Int64)
		if err != nil {
			return nil, err
		}
		if m == nil {
			break
		}
		chain = append(chain, *m)
		currentCID, currentMID = quoteCID.String, quoteMID.Int64
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain, nil
}

func quoteKey(cid string, mid int64) string {
	return cid + "\x00" + strconv.FormatInt(mid, 10)
}

func (r *Reader) collectMessagesRaw(query string, args ...any) ([]Message, error) {
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := r.scanMessages(rows)
	if msgs == nil {
		msgs = []Message{}
	}
	return msgs, err
}

func (r *Reader) queryOne(query string, args ...any) (*Message, error) {
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	m, err := r.scanMessage(rows)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func defaultAwaitingSince() int64 {
	return dayStart(time.Now()).AddDate(0, 0, -7).UnixMilli()
}

func (r *Reader) awaitingRepliesSince(sinceMS int64, hasSince bool) ([]Awaiting, error) {
	out := []Awaiting{}
	for i := range r.convs {
		c := &r.convs[i]
		if c.IsBot {
			continue
		}
		var m *Message
		var err error
		reason := ""
		switch c.Type {
		case "single":
			m, err = r.newestVisible(c.CID)
			reason = "单聊未回复"
		case "group":
			m, err = r.newestMention(c.CID)
			reason = "群里@我未回复"
		default:
			continue
		}
		if err != nil {
			return nil, err
		}
		if m == nil || m.IsMine || isNoReplyContent(m) || r.isBotSender(m.SenderID) || m.myReaction {
			continue
		}
		if hasSince && m.CreatedAt < sinceMS {
			continue
		}
		if c.Type == "group" {
			lastMineAt, lastMineMID := r.latestMine(c.CID)
			if lastMineAt > m.CreatedAt || (lastMineAt == m.CreatedAt && lastMineMID > m.ID) {
				continue
			}
		}
		out = append(out, awaitingOf(c, m, reason))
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
	return Awaiting{
		CID: c.CID, Title: c.Title, Type: c.Type, Reason: reason,
		LastSender: m.SenderName, LastSenderID: m.SenderID, LastMID: m.ID,
		LastTime: m.CreatedAt, LastAt: m.CreatedAtStr, LastText: m.Text,
	}
}

func (r *Reader) Message(cid string, mid int64) (*Message, error) {
	m, err := r.queryOne(`SELECT `+messageCols+` FROM messages WHERE cid = ? AND mid = ?`, cid, mid)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, ErrNotFound
	}
	return m, nil
}

func (r *Reader) MessagesByMID(mid int64) ([]Message, error) {
	return r.collectMessagesRaw(`SELECT `+messageCols+` FROM messages WHERE mid = ? ORDER BY created_at DESC, cid ASC`, mid)
}

func (r *Reader) UnreadSummary() (int, int64) {
	convs := 0
	var msgs int64
	for i := range r.convs {
		c := &r.convs[i]
		if c.IsArchived || c.UnreadCount <= 0 {
			continue
		}
		convs++
		msgs += c.UnreadCount
	}
	return convs, msgs
}

const noReplyCond = `NOT (content_type IN (1600, 2900, 2950, 1201) OR (content_type = 300 AND card_json IS NOT NULL AND card_json != ''))`

func (r *Reader) newestVisible(cid string) (*Message, error) {
	return r.queryOne(`SELECT `+messageCols+` FROM messages WHERE cid = ? AND is_recalled = 0 AND is_system = 0
		AND (is_mine = 1 OR (is_bot_sender = 0 AND my_reaction = 0 AND `+noReplyCond+`))
		ORDER BY created_at DESC, mid DESC LIMIT 1`, cid)
}

func (r *Reader) newestMention(cid string) (*Message, error) {
	return r.queryOne(`SELECT `+messageCols+` FROM messages WHERE cid = ? AND is_recalled = 0
		AND is_mine = 0 AND is_system = 0 AND mentions_me = 1 AND mentions_all = 0
		AND is_bot_sender = 0 AND my_reaction = 0 AND `+noReplyCond+`
		ORDER BY created_at DESC, mid DESC LIMIT 1`, cid)
}

func (r *Reader) latestMine(cid string) (int64, int64) {
	var created, mid int64
	err := r.db.QueryRow(`SELECT created_at, mid FROM messages WHERE cid = ? AND is_mine = 1
		AND is_recalled = 0 AND is_system = 0 ORDER BY created_at DESC, mid DESC LIMIT 1`, cid).Scan(&created, &mid)
	if err != nil {
		return 0, 0
	}
	return created, mid
}
