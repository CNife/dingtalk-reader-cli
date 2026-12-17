package reader

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

const (
	SQLDefaultLimit = 200
	SQLMaxLimit     = 1000
	SQLTimeout      = 15 * time.Second
)

type tableMeta struct {
	name     string
	purpose  string
	examples [2]string
}

var publicTables = []tableMeta{
	{
		name:    "meta",
		purpose: "快照元数据键值（schema_version、uid、同步时间与来源指纹等）",
		examples: [2]string{
			"SELECT key, value FROM meta ORDER BY key",
			"SELECT value FROM meta WHERE key = 'schema_version'",
		},
	},
	{
		name:    "conversations",
		purpose: "会话目录（单聊、群聊、项目群与机器人会话）",
		examples: [2]string{
			"SELECT cid, title, type, last_modify FROM conversations ORDER BY last_modify DESC LIMIT 20",
			"SELECT type, count(*) AS n FROM conversations GROUP BY type ORDER BY n DESC",
		},
	},
	{
		name:    "users",
		purpose: "联系人用户资料与检索字段",
		examples: [2]string{
			"SELECT uid, name, real_name, is_bot FROM users ORDER BY uid LIMIT 20",
			"SELECT uid, name, single_cid FROM users WHERE search_text LIKE '%关键词%' LIMIT 20",
		},
	},
	{
		name:    "group_members",
		purpose: "群成员、群昵称、角色与发言统计",
		examples: [2]string{
			"SELECT cid, uid, group_nick, role, message_count FROM group_members ORDER BY message_count DESC LIMIT 20",
			"SELECT cid, count(*) AS members FROM group_members GROUP BY cid ORDER BY members DESC LIMIT 20",
		},
	},
	{
		name:    "messages",
		purpose: "规范化消息记录与引用、卡片、附件等元数据",
		examples: [2]string{
			"SELECT mid, cid, created_at_str, sender_name, text FROM messages ORDER BY created_at DESC, mid DESC LIMIT 20",
			"SELECT cid, count(*) AS n FROM messages WHERE created_at >= ? GROUP BY cid ORDER BY n DESC LIMIT 20",
		},
	},
	{
		name:    "message_mentions",
		purpose: "消息中的逐条 @ 提及关系",
		examples: [2]string{
			"SELECT cid, mid, uid, name FROM message_mentions ORDER BY mid DESC LIMIT 20",
			"SELECT uid, name, count(*) AS n FROM message_mentions GROUP BY uid ORDER BY n DESC LIMIT 20",
		},
	},
	{
		name:    "message_links",
		purpose: "从消息提取的卡片、操作与附件链接",
		examples: [2]string{
			"SELECT cid, mid, kind, title, url FROM message_links ORDER BY created_at DESC LIMIT 20",
			"SELECT kind, count(*) AS n FROM message_links GROUP BY kind ORDER BY n DESC LIMIT 20",
		},
	},
}

type TableSummary struct {
	Name    string
	Purpose string
	Rows    int64
}

type TableColumn struct {
	Name       string
	Type       string
	NotNull    bool
	Default    string
	PrimaryKey bool
}

type TableIndex struct {
	Name    string
	Unique  bool
	Columns []string
}

type TableDetail struct {
	Name     string
	Purpose  string
	Rows     int64
	Columns  []TableColumn
	Indexes  []TableIndex
	Examples []string
}

type RawQueryResult struct {
	Columns   []string
	Rows      [][]any
	Truncated bool
}

func PublicTableNames() []string {
	names := make([]string, 0, len(publicTables))
	for _, t := range publicTables {
		names = append(names, t.name)
	}
	return names
}

func IsPublicTable(name string) bool {
	for _, t := range publicTables {
		if t.name == name {
			return true
		}
	}
	return false
}

func (r *Reader) SchemaTables() ([]TableSummary, error) {
	out := make([]TableSummary, 0, len(publicTables))
	for _, t := range publicTables {
		rows, err := r.tableCount(t.name)
		if err != nil {
			return nil, err
		}
		out = append(out, TableSummary{Name: t.name, Purpose: t.purpose, Rows: rows})
	}
	return out, nil
}

func (r *Reader) SchemaTable(name string) (*TableDetail, error) {
	var meta *tableMeta
	for i := range publicTables {
		if publicTables[i].name == name {
			meta = &publicTables[i]
			break
		}
	}
	if meta == nil {
		return nil, fmt.Errorf("%w：未知表 %s；可用表: %s", ErrInvalidQuery, name, strings.Join(PublicTableNames(), ", "))
	}
	rows, err := r.tableCount(name)
	if err != nil {
		return nil, err
	}
	cols, err := r.tableColumns(name)
	if err != nil {
		return nil, err
	}
	indexes, err := r.tableIndexes(name)
	if err != nil {
		return nil, err
	}
	return &TableDetail{
		Name:     meta.name,
		Purpose:  meta.purpose,
		Rows:     rows,
		Columns:  cols,
		Indexes:  indexes,
		Examples: []string{meta.examples[0], meta.examples[1]},
	}, nil
}

func (r *Reader) tableCount(name string) (int64, error) {
	var n int64
	if err := r.db.QueryRow(`SELECT count(*) FROM "` + name + `"`).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

func (r *Reader) tableColumns(name string) ([]TableColumn, error) {
	rows, err := r.db.Query(`SELECT name, COALESCE(type, ''), COALESCE("notnull", 0), COALESCE(dflt_value, ''), COALESCE(pk, 0)
		FROM pragma_table_info(?) ORDER BY cid`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TableColumn{}
	for rows.Next() {
		var c TableColumn
		var notNull, pk int64
		if err := rows.Scan(&c.Name, &c.Type, &notNull, &c.Default, &pk); err != nil {
			return nil, err
		}
		c.NotNull = notNull != 0
		c.PrimaryKey = pk != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *Reader) tableIndexes(name string) ([]TableIndex, error) {
	rows, err := r.db.Query(`SELECT name, COALESCE("unique", 0) FROM pragma_index_list(?) ORDER BY name`, name)
	if err != nil {
		return nil, err
	}
	type idxRow struct {
		name   string
		unique bool
	}
	var list []idxRow
	for rows.Next() {
		var idx idxRow
		var unique int64
		if err := rows.Scan(&idx.name, &unique); err != nil {
			rows.Close()
			return nil, err
		}
		idx.unique = unique != 0
		list = append(list, idx)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]TableIndex, 0, len(list))
	for _, item := range list {
		cols, err := r.indexColumns(item.name)
		if err != nil {
			return nil, err
		}
		out = append(out, TableIndex{Name: item.name, Unique: item.unique, Columns: cols})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r *Reader) indexColumns(index string) ([]string, error) {
	rows, err := r.db.Query(`SELECT COALESCE(name, '') FROM pragma_index_info(?) ORDER BY seqno`, index)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			return nil, err
		}
		out = append(out, col)
	}
	return out, rows.Err()
}

func ValidateSQL(query string) error {
	i := skipSQLSpaceAndComments(query, 0)
	if i >= len(query) {
		return errors.New("SQL 不能为空")
	}
	start := i
	for i < len(query) && isSQLIdentChar(query[i]) {
		i++
	}
	keyword := strings.ToUpper(query[start:i])
	if keyword != "SELECT" && keyword != "WITH" {
		return errors.New("SQL 只支持单条只读 SELECT/WITH 查询（拒绝语句级 PRAGMA）")
	}
	for i < len(query) {
		c := query[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			next, err := skipSQLQuoted(query, i, c)
			if err != nil {
				return err
			}
			i = next
		case c == '[':
			end := strings.IndexByte(query[i+1:], ']')
			if end < 0 {
				return errors.New("SQL 语法错误：方括号标识符未闭合")
			}
			i = i + 1 + end + 1
		case c == '-' && i+1 < len(query) && query[i+1] == '-':
			i = skipSQLLineComment(query, i)
		case c == '/' && i+1 < len(query) && query[i+1] == '*':
			end := strings.Index(query[i+2:], "*/")
			if end < 0 {
				return errors.New("SQL 语法错误：块注释未闭合")
			}
			i = i + 2 + end + 2
		case c == ';':
			if !onlySQLSpaceAndComments(query, i+1) {
				return errors.New("SQL 只支持单条语句，分号后不能再写第二条语句")
			}
			return nil
		default:
			i++
		}
	}
	return nil
}

func skipSQLSpaceAndComments(s string, i int) int {
	for i < len(s) {
		switch {
		case s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n' || s[i] == '\f':
			i++
		case s[i] == '-' && i+1 < len(s) && s[i+1] == '-':
			i = skipSQLLineComment(s, i)
		case s[i] == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return len(s)
			}
			i = i + 2 + end + 2
		default:
			return i
		}
	}
	return i
}

func onlySQLSpaceAndComments(s string, i int) bool {
	for i < len(s) {
		switch {
		case s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n' || s[i] == '\f':
			i++
		case s[i] == '-' && i+1 < len(s) && s[i+1] == '-':
			i = skipSQLLineComment(s, i)
		case s[i] == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return false
			}
			i = i + 2 + end + 2
		default:
			return false
		}
	}
	return true
}

func skipSQLLineComment(s string, i int) int {
	i += 2
	for i < len(s) && s[i] != '\n' {
		i++
	}
	return i
}

func skipSQLQuoted(s string, i int, quote byte) (int, error) {
	i++
	for i < len(s) {
		if s[i] == quote {
			if i+1 < len(s) && s[i+1] == quote {
				i += 2
				continue
			}
			return i + 1, nil
		}
		i++
	}
	return 0, errors.New("SQL 语法错误：引号未闭合")
}

func isSQLIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c >= 0x80
}

func SQLPlaceholderCount(query string) int {
	count := 0
	for i := 0; i < len(query); {
		c := query[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			next, err := skipSQLQuoted(query, i, c)
			if err != nil {
				return count
			}
			i = next
		case c == '[':
			end := strings.IndexByte(query[i+1:], ']')
			if end < 0 {
				return count
			}
			i = i + 1 + end + 1
		case c == '-' && i+1 < len(query) && query[i+1] == '-':
			i = skipSQLLineComment(query, i)
		case c == '/' && i+1 < len(query) && query[i+1] == '*':
			end := strings.Index(query[i+2:], "*/")
			if end < 0 {
				return count
			}
			i = i + 2 + end + 2
		case c == '?':
			count++
			i++
		default:
			i++
		}
	}
	return count
}

func (r *Reader) QuerySQL(query string, params []string, limit int) (*RawQueryResult, error) {
	if err := ValidateSQL(query); err != nil {
		return nil, fmt.Errorf("%w：%v", ErrInvalidQuery, err)
	}
	if limit <= 0 || limit > SQLMaxLimit {
		return nil, fmt.Errorf("%w：--limit 必须在 1 到 %d 之间", ErrInvalidQuery, SQLMaxLimit)
	}
	ctx, cancel := context.WithTimeout(context.Background(), SQLTimeout)
	defer cancel()
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := sqlitex.InstallReadOnlyAuthorizer(conn); err != nil {
		return nil, err
	}
	args := make([]any, len(params))
	for i, p := range params {
		args[i] = p
	}
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, classifySQLError(ctx, err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, classifySQLError(ctx, err)
	}
	seen := make(map[string]bool, len(columns))
	for _, col := range columns {
		if seen[col] {
			return nil, fmt.Errorf("%w：SQL 结果包含重复列名 %q，请为每一列设置唯一别名", ErrInvalidQuery, col)
		}
		seen[col] = true
	}
	result := &RawQueryResult{Columns: columns, Rows: [][]any{}}
	values := make([]any, len(columns))
	ptrs := make([]any, len(columns))
	for i := range values {
		ptrs[i] = &values[i]
	}
	for rows.Next() {
		if len(result.Rows) >= limit {
			result.Truncated = true
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, classifySQLError(ctx, err)
		}
		row := make([]any, len(columns))
		for i := range columns {
			row[i] = normalizeSQLValue(values[i])
		}
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, classifySQLError(ctx, err)
	}
	return result, nil
}

func normalizeSQLValue(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case int64, float64, string, nil:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	default:
		return sqlitex.Str(v)
	}
}

func classifySQLError(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("SQL 查询超时（超过 15 秒）")
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "not authorized") || strings.Contains(msg, "authorization denied") {
		return fmt.Errorf("%w：SQL 只允许只读 SELECT/WITH 查询", ErrInvalidQuery)
	}
	return fmt.Errorf("%w：SQL 执行失败：%v", ErrInvalidQuery, err)
}
