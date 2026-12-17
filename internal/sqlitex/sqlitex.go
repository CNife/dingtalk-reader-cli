package sqlitex

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"modernc.org/sqlite"
)

func URI(path, query string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	r := strings.NewReplacer("%", "%25", " ", "%20", "#", "%23", "?", "%3f")
	u := "file://" + r.Replace(p)
	if query != "" {
		u += "?" + query
	}
	return u
}

func Open(path, query string) (*sql.DB, error) {
	return sql.Open("sqlite", URI(path, query))
}

func InstallReadOnlyAuthorizer(conn *sql.Conn) error {
	return conn.Raw(func(driverConn any) error {
		registerer, ok := driverConn.(sqlite.AuthorizerRegisterer)
		if !ok {
			return fmt.Errorf("SQLite 驱动不支持 Authorizer")
		}
		return registerer.RegisterAuthorizer(readOnlyAuthorizer)
	})
}

func readOnlyAuthorizer(action sqlite.AuthorizerActionCode, _, _, _, _ string) sqlite.AuthorizerReturnCode {
	switch action {
	case sqlite.AuthInsert,
		sqlite.AuthUpdate,
		sqlite.AuthDelete,
		sqlite.AuthCreateIndex,
		sqlite.AuthCreateTable,
		sqlite.AuthCreateTempIndex,
		sqlite.AuthCreateTempTable,
		sqlite.AuthCreateTempTrigger,
		sqlite.AuthCreateTempView,
		sqlite.AuthCreateTrigger,
		sqlite.AuthCreateView,
		sqlite.AuthDropIndex,
		sqlite.AuthDropTable,
		sqlite.AuthDropTempIndex,
		sqlite.AuthDropTempTable,
		sqlite.AuthDropTempTrigger,
		sqlite.AuthDropTempView,
		sqlite.AuthDropTrigger,
		sqlite.AuthDropView,
		sqlite.AuthAlterTable,
		sqlite.AuthAttach,
		sqlite.AuthDetach,
		sqlite.AuthReindex,
		sqlite.AuthAnalyze,
		sqlite.AuthSavepoint,
		sqlite.AuthCreateVTable,
		sqlite.AuthDropVTable:
		return sqlite.AuthorizerDeny
	}
	return sqlite.AuthorizerOK
}

func Int(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case []byte:
		n, _ := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

func Str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}
