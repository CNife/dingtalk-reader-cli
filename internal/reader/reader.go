package reader

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

type Reader struct {
	path       string
	db         *sql.DB
	myUID      int64
	users      map[int64]User
	nicks      map[string]map[int64]string
	convs      []Conversation
	convByID   map[string]*Conversation
	cidTable   map[string]string
	tables     []string
	quoteCache map[string]*quoteHit
	hasExt     map[string]bool
}

type quoteHit struct {
	quote *Quote
}

type User struct {
	UID      int64  `json:"uid"`
	Nick     string `json:"nick"`
	RealName string `json:"real_name"`
	UserType int64  `json:"user_type"`
}

func (u User) Name() string {
	if u.RealName != "" {
		return u.RealName
	}
	return u.Nick
}

func (u User) IsBot() bool {
	return u.UserType != 0
}

type Conversation struct {
	CID            string `json:"cid"`
	Type           string `json:"type"`
	Title          string `json:"title"`
	MemberCount    int64  `json:"member_count"`
	CreateAt       int64  `json:"create_at"`
	LastModify     int64  `json:"last_modify"`
	LastModifyAt   string `json:"last_modify_at"`
	UnreadCount    int64  `json:"unread_count"`
	IsTop          bool   `json:"is_top"`
	IsProject      bool   `json:"is_project"`
	IsNotification bool   `json:"is_notification"`
	IsBot          bool   `json:"is_bot"`
	OtherUID       string `json:"other_uid,omitempty"`
	top            int64
}

func Open(path, myUID string) (*Reader, error) {
	db, err := sqlitex.Open(path, "mode=ro&immutable=1")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	r := &Reader{path: filepath.Clean(path), db: db, quoteCache: map[string]*quoteHit{}}
	r.myUID, _ = strconv.ParseInt(myUID, 10, 64)
	if err := r.load(); err != nil {
		db.Close()
		return nil, err
	}
	return r, nil
}

func (r *Reader) Close() error {
	if r == nil || r.db == nil {
		return nil
	}
	return r.db.Close()
}

func (r *Reader) load() error {
	rows, err := r.db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name LIKE 'tbmsg\_%' ESCAPE '\'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		rows.Scan(&n)
		if len(n) == len("tbmsg_000") {
			r.tables = append(r.tables, n)
		}
	}
	rows.Close()
	sort.Strings(r.tables)

	r.hasExt = map[string]bool{}
	for _, t := range r.tables {
		r.hasExt[t] = r.tableHasColumn(t, "extension")
	}

	r.users = map[int64]User{}
	if rows, err := r.db.Query(`SELECT uid, nick, realName, userType FROM tbuser_profile_v2`); err == nil {
		for rows.Next() {
			var uid, nick, real, ut any
			rows.Scan(&uid, &nick, &real, &ut)
			u := User{UID: sqlitex.Int(uid), Nick: cleanText(sqlitex.Str(nick)), RealName: cleanText(sqlitex.Str(real)), UserType: sqlitex.Int(ut)}
			r.users[u.UID] = u
		}
		rows.Close()
	}

	r.nicks = map[string]map[int64]string{}
	if rows, err := r.db.Query(`SELECT cid, uid, groupNick FROM tbuser_group_nick`); err == nil {
		for rows.Next() {
			var cid, uid, nick any
			rows.Scan(&cid, &uid, &nick)
			c := sqlitex.Str(cid)
			if r.nicks[c] == nil {
				r.nicks[c] = map[int64]string{}
			}
			r.nicks[c][sqlitex.Int(uid)] = sqlitex.Str(nick)
		}
		rows.Close()
	}

	r.convByID = map[string]*Conversation{}
	rows, err = r.db.Query(`SELECT cid, type, title, memberCount, createAt, lastModify,
		unreadCount, top, ownerId, isNotification, extension FROM tbconversation WHERE status = 1`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cid, typ, title, mc, ca, lm, uc, top, owner, notif, ext any
		if err := rows.Scan(&cid, &typ, &title, &mc, &ca, &lm, &uc, &top, &owner, &notif, &ext); err != nil {
			rows.Close()
			return err
		}
		c := Conversation{
			CID: sqlitex.Str(cid), Title: cleanText(sqlitex.Str(title)),
			MemberCount: sqlitex.Int(mc), CreateAt: sqlitex.Int(ca), LastModify: sqlitex.Int(lm),
			UnreadCount: sqlitex.Int(uc), top: sqlitex.Int(top),
			IsNotification: sqlitex.Int(notif) != 0,
		}
		c.IsTop = c.top > 0
		c.LastModifyAt = formatMS(c.LastModify)
		if sqlitex.Int(typ) == 1 {
			c.Type = "single"
			if a, b, ok := strings.Cut(c.CID, ":"); ok {
				other := b
				if b == strconv.FormatInt(r.myUID, 10) {
					other = a
				}
				c.OtherUID = other
				if id, err := strconv.ParseInt(other, 10, 64); err == nil {
					if u, ok := r.users[id]; ok {
						if u.Name() != "" {
							c.Title = u.Name()
						}
						c.IsBot = u.IsBot()
					}
				}
			}
		} else {
			c.Type = "group"
			c.IsProject = isProjectGroup(sqlitex.Str(ext))
		}
		r.convs = append(r.convs, c)
	}
	rows.Close()
	sort.SliceStable(r.convs, func(i, j int) bool {
		if r.convs[i].top != r.convs[j].top {
			return r.convs[i].top > r.convs[j].top
		}
		return r.convs[i].LastModify > r.convs[j].LastModify
	})
	for i := range r.convs {
		r.convByID[r.convs[i].CID] = &r.convs[i]
	}

	r.cidTable = map[string]string{}
	for _, t := range r.tables {
		rows, err := r.db.Query(`SELECT DISTINCT cid FROM "` + t + `"`)
		if err != nil {
			continue
		}
		for rows.Next() {
			var cid any
			rows.Scan(&cid)
			r.cidTable[sqlitex.Str(cid)] = t
		}
		rows.Close()
	}
	return nil
}

func (r *Reader) tableHasColumn(table, column string) bool {
	rows, err := r.db.Query(`PRAGMA table_info("` + table + `")`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid, name, typ, notNull, dflt, pk any
		if rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk) != nil {
			return false
		}
		if sqlitex.Str(name) == column {
			return true
		}
	}
	return false
}

func (r *Reader) columns(table string) string {
	if r.hasExt[table] {
		return msgCols
	}
	return msgColsLegacy
}

func isProjectGroup(ext string) bool {
	if ext == "" || !strings.Contains(ext, "project") {
		return false
	}
	var m map[string]any
	if json.Unmarshal([]byte(ext), &m) != nil {
		return false
	}
	if sqlitex.Str(m["sceneGroupCode"]) == "project" || sqlitex.Str(m["groupTagConfig"]) == "project" {
		return true
	}
	for _, t := range strings.Split(sqlitex.Str(m["tagCodes"]), ",") {
		if strings.TrimSpace(t) == "project" {
			return true
		}
	}
	return false
}

func (r *Reader) UserName(cid string, uid int64) string {
	if n := r.nicks[cid][uid]; n != "" {
		return n
	}
	if u, ok := r.users[uid]; ok && u.Name() != "" {
		return u.Name()
	}
	if uid == 0 {
		return ""
	}
	return strconv.FormatInt(uid, 10)
}

func (r *Reader) ConvTitle(cid string) string {
	if c := r.convByID[cid]; c != nil && c.Title != "" {
		return c.Title
	}
	return cid
}

func formatMS(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
}
