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
	if q.Limit > 0 && q.Limit < total-q.Offset {
		end = q.Offset + q.Limit
	}
	return total, hits[q.Offset:end], nil
}

func (r *Reader) Messages(cid string, q Query) (int, []Message, error) {
	if err := validateQuery(q); err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	table := r.cidTable[cid]
	from, to, hasFrom, hasTo, err := parseRange(q)
	if err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	if table == "" {
		return 0, []Message{}, nil
	}
	where := `WHERE cid = ? AND recallStatus = 0`
	args := []any{cid}
	if hasFrom {
		where += ` AND createdAt >= ?`
		args = append(args, from)
	}
	if hasTo {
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
	query := `SELECT ` + r.columns(table) + ` FROM "` + table + `" ` + where + ` ORDER BY createdAt ASC, mid ASC`
	queryArgs := args
	if q.Limit > 0 || q.Offset > 0 {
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
	if n <= 0 || total-offset < n {
		n = total - offset
	}
	start := total - offset - n
	if start < 0 {
		start = 0
	}
	return start, n
}

func (r *Reader) Search(keyword string, q Query) (int, []Message, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return 0, nil, errors.New("搜索词不能为空")
	}
	if err := validateQuery(q); err != nil {
		return 0, nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	from, to, hasFrom, hasTo, err := parseRange(q)
	if err != nil {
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
	conds := []string{"recallStatus = 0"}
	args := []any{}
	if hasFrom {
		conds = append(conds, "createdAt >= ?")
		args = append(args, from)
	}
	if hasTo {
		conds = append(conds, "createdAt < ?")
		args = append(args, to)
	}
	if q.CID != "" {
		conds = append(conds, "cid = ?")
		args = append(args, q.CID)
	}
	where := " WHERE " + strings.Join(conds, " AND ")

	var parts []string
	var rowArgs []any
	for _, t := range tables {
		parts = append(parts, `SELECT `+r.columns(t)+` FROM "`+t+`"`+where)
		rowArgs = append(rowArgs, args...)
	}
	sqlText := `SELECT * FROM (` + strings.Join(parts, " UNION ALL ") + `) ORDER BY createdAt DESC, mid DESC`
	rows, err := r.db.Query(sqlText, rowArgs...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()

	needle := strings.ToLower(keyword)
	offset := max(0, q.Offset)
	hits := []Message{}
	total := 0
	for rows.Next() {
		m, err := r.scanMessage(rows, false)
		if err != nil {
			return 0, nil, err
		}
		if !strings.Contains(strings.ToLower(m.searchText), needle) {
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
