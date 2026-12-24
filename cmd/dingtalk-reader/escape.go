package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/CNife/dingtalk-reader-cli/internal/reader"
	"github.com/spf13/pflag"
	"github.com/toon-format/toon-go"
)

func commandSchema(args []string) int {
	a := currentApp
	fs, positionals, code, done := parseCommand("schema", schemaUsage, args, func(fs *pflag.FlagSet) {})
	if done {
		return code
	}
	if len(positionals) > 1 {
		return emitError(codeValidation, "schema 最多接受一个表名", subErrorHelp("schema", fs))
	}
	table := ""
	if len(positionals) == 1 {
		table = strings.TrimSpace(positionals[0])
		if !reader.IsPublicTable(table) {
			return emitError(codeValidation, fmt.Sprintf("未知表 %q；可用表: %s", table, strings.Join(reader.PublicTableNames(), ", ")), subErrorHelp("schema", fs))
		}
	}
	s, code, done := a.openSession()
	if done {
		return code
	}
	defer s.r.Close()

	if table == "" {
		list, err := s.r.SchemaTables()
		if err != nil {
			return a.runtimeError(err, subErrorHelp("schema", fs))
		}
		tables := make([]toon.Object, 0, len(list))
		for _, t := range list {
			tables = append(tables, obj(
				field("name", t.Name),
				field("purpose", t.Purpose),
				field("rows", t.Rows),
			))
		}
		o := obj(
			field("tables", tables),
			field("help", []string{
				a.cmd("schema messages"),
				a.cmd(`sql "SELECT * FROM messages LIMIT 5"`),
			}),
		)
		return emitTOON(o)
	}
	detail, err := s.r.SchemaTable(table)
	if err != nil {
		return a.runtimeError(err, subErrorHelp("schema", fs))
	}
	columns := make([]toon.Object, 0, len(detail.Columns))
	for _, c := range detail.Columns {
		columns = append(columns, obj(
			field("name", c.Name),
			field("type", c.Type),
			field("not_null", c.NotNull),
			field("default", c.Default),
			field("primary_key", c.PrimaryKey),
		))
	}
	indexes := make([]toon.Object, 0, len(detail.Indexes))
	for _, idx := range detail.Indexes {
		indexes = append(indexes, obj(
			field("name", idx.Name),
			field("unique", idx.Unique),
			field("columns", idx.Columns),
		))
	}
	o := obj(
		field("table", detail.Name),
		field("purpose", detail.Purpose),
		field("rows", detail.Rows),
		field("columns", columns),
		field("indexes", indexes),
		field("examples", detail.Examples),
		field("help", []string{
			a.cmd(fmt.Sprintf(`sql "SELECT * FROM %s LIMIT 5"`, detail.Name)),
			a.cmd("schema"),
		}),
	)
	return emitTOON(o)
}

func commandSQL(args []string) int {
	a := currentApp
	var params []string
	full := false
	limit := reader.SQLDefaultLimit
	fs, positionals, code, done := parseCommand("sql", sqlUsage, args, func(fs *pflag.FlagSet) {
		fs.StringArrayVar(&params, "param", nil, "")
		fs.IntVar(&limit, "limit", reader.SQLDefaultLimit, "")
		fs.BoolVar(&full, "full", false, "")
	})
	if done {
		return code
	}
	if len(positionals) != 1 {
		return emitError(codeValidation, "sql 需要一个 <SELECT/WITH> 语句", subErrorHelp("sql", fs))
	}
	query := positionals[0]
	if err := reader.ValidateSQL(query); err != nil {
		help := subErrorHelp("sql", fs)
		if sqlStartsWithPragma(query) {
			help = append([]string{a.cmd("schema <table>")}, help...)
		}
		return emitError(codeValidation, err.Error(), help)
	}
	if limit < 1 || limit > reader.SQLMaxLimit {
		return emitError(codeValidation, fmt.Sprintf("--limit 必须在 1 到 %d 之间", reader.SQLMaxLimit), subErrorHelp("sql", fs))
	}
	if n := reader.SQLPlaceholderCount(query); n != len(params) {
		return emitError(codeValidation, fmt.Sprintf("SQL 占位符数量 (%d) 与 --param 数量 (%d) 不匹配", n, len(params)), subErrorHelp("sql", fs))
	}
	s, code, done := a.openSession()
	if done {
		return code
	}
	defer s.r.Close()

	result, err := s.r.QuerySQL(query, params, limit)
	if err != nil {
		return a.runtimeError(err, a.sqlErrorHelp(err, fs))
	}
	rows := make([]toon.Object, 0, len(result.Rows))
	truncated := result.Truncated
	cellTruncated := false
	for _, values := range result.Rows {
		fields := make([]toon.Field, 0, len(result.Columns))
		for i, col := range result.Columns {
			v := values[i]
			if text, ok := v.(string); ok && !full {
				if cut, t := truncateRunes(text, listTextLimit); t {
					v = cut
					truncated = true
					cellTruncated = true
				}
			}
			fields = append(fields, field(col, v))
		}
		rows = append(rows, toon.Object{Fields: fields})
	}
	o := obj(
		field("count", len(rows)),
		field("columns", result.Columns),
		field("rows", rows),
		field("truncated", truncated),
	)
	help := []string{}
	if cellTruncated {
		help = append(help, a.sqlCommand(query, params, limit, true))
	}
	if result.Truncated && limit < reader.SQLMaxLimit {
		next := limit * 2
		if next > reader.SQLMaxLimit {
			next = reader.SQLMaxLimit
		}
		help = append(help, a.sqlCommand(query, params, next, full))
	}
	if len(help) == 0 {
		help = append(help, a.cmd("schema"))
	}
	o.Fields = append(o.Fields, field("help", help))
	return emitTOON(o)
}

var sqlColumnAliases = map[string]string{
	"at":      "created_at_str",
	"sender":  "sender_name",
	"content": "text",
}

func sqlStartsWithPragma(query string) bool {
	i := 0
	for i < len(query) {
		switch {
		case query[i] == ' ' || query[i] == '\t' || query[i] == '\r' || query[i] == '\n':
			i++
		case strings.HasPrefix(query[i:], "--"):
			j := strings.IndexByte(query[i:], '\n')
			if j < 0 {
				return false
			}
			i += j + 1
		case strings.HasPrefix(query[i:], "/*"):
			j := strings.Index(query[i+2:], "*/")
			if j < 0 {
				return false
			}
			i += j + 4
		default:
			rest := query[i:]
			return len(rest) >= 6 && strings.EqualFold(rest[:6], "PRAGMA") && (len(rest) == 6 || rest[6] == ' ' || rest[6] == '\t' || rest[6] == '\r' || rest[6] == '\n' || rest[6] == '(' || rest[6] == ';')
		}
	}
	return false
}

func sqlMissingColumn(msg string) string {
	lower := strings.ToLower(msg)
	idx := strings.Index(lower, "no such column:")
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(msg[idx+len("no such column:"):])
	if i := strings.IndexAny(rest, " \t\r\n,;:)"); i >= 0 {
		rest = rest[:i]
	}
	rest = strings.Trim(rest, "\"`'")
	if i := strings.LastIndex(rest, "."); i >= 0 {
		rest = rest[i+1:]
	}
	return strings.ToLower(strings.Trim(rest, "\"`'"))
}

func (a *app) sqlErrorHelp(err error, fs *pflag.FlagSet) []string {
	help := subErrorHelp("sql", fs)
	col := sqlMissingColumn(err.Error())
	if target, ok := sqlColumnAliases[col]; ok {
		return append([]string{
			a.cmd("schema messages"),
			fmt.Sprintf("列名映射: at→created_at_str, sender→sender_name, content→text（%s 对应 %s）", col, target),
		}, help...)
	}
	return help
}

func (a *app) sqlCommand(query string, params []string, limit int, full bool) string {
	parts := []string{"sql", shellQuote(query)}
	for _, p := range params {
		parts = append(parts, "--param", shellQuote(p))
	}
	if limit != reader.SQLDefaultLimit {
		parts = append(parts, "--limit", strconv.Itoa(limit))
	}
	if full {
		parts = append(parts, "--full")
	}
	return a.cmd(strings.Join(parts, " "))
}
