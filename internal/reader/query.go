package reader

import (
	"errors"
	"fmt"
	"strings"
)

type ConvQuery struct {
	Keyword    string
	Type       string
	UnreadOnly bool
	Limit      int
	Offset     int
}

var ErrInvalidQuery = errors.New("参数错误")

type Query struct {
	Date   string
	From   string
	To     string
	CID    string
	Limit  int
	Offset int
}

func validateQuery(q Query) error {
	if q.Date != "" && (q.From != "" || q.To != "") {
		return errors.New("--date 与 --from/--to 不能同时使用")
	}
	return nil
}

func (r *Reader) Conversations(q ConvQuery) (int, []Conversation, error) {
	kw := strings.ToLower(strings.TrimSpace(q.Keyword))
	var hits []Conversation
	for _, c := range r.convs {
		if q.Type != "" && c.Type != q.Type {
			continue
		}
		if q.UnreadOnly && c.UnreadCount <= 0 {
			continue
		}
		if kw != "" && !strings.Contains(strings.ToLower(c.Title), kw) && !strings.Contains(c.CID, kw) {
			continue
		}
		hits = append(hits, c)
	}
	total := len(hits)
	if q.Offset >= total || total == 0 {
		return total, []Conversation{}, nil
	}
	end := total
	if q.Limit > 0 {
		end = min(q.Offset+q.Limit, total)
	}
	return total, hits[q.Offset:end], nil
}

func (r *Reader) Messages(cid string, q Query) (int, []Message, error) {
	if err := validateQuery(q); err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	table := r.cidTable[cid]
	if table == "" {
		return 0, []Message{}, nil
	}
	from, to, err := parseRange(q)
	if err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	where := `WHERE cid = ? AND recallStatus = 0`
	args := []any{cid}
	if from > 0 {
		where += ` AND createdAt >= ?`
		args = append(args, from)
	}
	if to > 0 {
		where += ` AND createdAt < ?`
		args = append(args, to)
	}
	var total int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM "`+table+`" `+where, args...).Scan(&total); err != nil {
		return 0, nil, err
	}
	if total == 0 {
		return 0, []Message{}, nil
	}
	query := `SELECT ` + msgCols + ` FROM "` + table + `" ` + where + ` ORDER BY createdAt ASC, mid ASC`
	queryArgs := args
	if q.Limit > 0 {
		start, n := pageBounds(total, q.Offset, q.Limit)
		if n == 0 {
			return total, []Message{}, nil
		}
		query += ` LIMIT ? OFFSET ?`
		queryArgs = append(append([]any{}, args...), n, start)
	}
	rows, err := r.db.Query(query, queryArgs...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	msgs, err := r.scanMessages(rows, true)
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
	if total-offset < n {
		n = total - offset
	}
	start := total - offset - n
	if start < 0 {
		start = 0
	}
	return start, n
}

func likePattern(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return "%" + s + "%"
}

func (r *Reader) Search(keyword string, q Query) (int, []Message, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return 0, nil, errors.New("搜索词不能为空")
	}
	if err := validateQuery(q); err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	tables := r.tables
	if q.CID != "" {
		t := r.cidTable[q.CID]
		if t == "" {
			return 0, []Message{}, nil
		}
		tables = []string{t}
	}
	if len(tables) == 0 {
		return 0, []Message{}, nil
	}
	from, to, err := parseRange(q)
	if err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	conds := []string{"recallStatus = 0", `content LIKE ? ESCAPE '\'`}
	args := []any{likePattern(keyword)}
	if from > 0 {
		conds = append(conds, "createdAt >= ?")
		args = append(args, from)
	}
	if to > 0 {
		conds = append(conds, "createdAt < ?")
		args = append(args, to)
	}
	if q.CID != "" {
		conds = append(conds, "cid = ?")
		args = append(args, q.CID)
	}
	where := " WHERE " + strings.Join(conds, " AND ")

	var countParts []string
	var countArgs []any
	for _, t := range tables {
		countParts = append(countParts, `SELECT 1 FROM "`+t+`"`+where)
		countArgs = append(countArgs, args...)
	}
	var total int
	if err := r.db.QueryRow(`SELECT count(*) FROM (`+strings.Join(countParts, " UNION ALL ")+`)`, countArgs...).Scan(&total); err != nil {
		return 0, nil, err
	}
	if total == 0 {
		return 0, []Message{}, nil
	}

	var parts []string
	var rowArgs []any
	for _, t := range tables {
		parts = append(parts, `SELECT `+msgCols+` FROM "`+t+`"`+where)
		rowArgs = append(rowArgs, args...)
	}
	sqlText := `SELECT * FROM (` + strings.Join(parts, " UNION ALL ") + `) ORDER BY createdAt DESC, mid DESC`
	if q.Limit > 0 {
		sqlText += fmt.Sprintf(" LIMIT %d OFFSET %d", q.Limit, max(0, q.Offset))
	}
	rows, err := r.db.Query(sqlText, rowArgs...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	msgs, err := r.scanMessages(rows, true)
	if msgs == nil {
		msgs = []Message{}
	}
	return total, msgs, err
}
