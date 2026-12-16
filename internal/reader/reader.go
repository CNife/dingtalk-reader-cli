package reader

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

type Reader struct {
	path         string
	db           *sql.DB
	myUID        int64
	users        map[int64]User
	aliases      map[int64][]string
	seats        map[string]map[int64]seat
	convs        []Conversation
	convByID     map[string]*Conversation
	cidTable     map[string]string
	tables       []string
	quoteCache   map[string]*quoteHit
	quoteLookups int
	hasExt       map[string]bool
	botIDs       []int64
	botCIDs      []string
	memberOnce   sync.Once
	membership   map[int64][]string
	spoken       map[string]bool
}

type quoteHit struct {
	quote *Quote
	full  string
}

type User struct {
	UID      int64    `json:"uid"`
	Nick     string   `json:"nick"`
	RealName string   `json:"real_name"`
	Pinyin   string   `json:"pinyin,omitempty"`
	Alias    string   `json:"alias,omitempty"`
	Aliases  []string `json:"aliases,omitempty"`
	Mobile   string   `json:"mobile,omitempty"`
	Email    string   `json:"email,omitempty"`
	UserType int64    `json:"user_type"`
}

func (u User) Name() string {
	if u.RealName != "" {
		return u.RealName
	}
	if u.Nick != "" {
		return u.Nick
	}
	if u.Alias != "" {
		return u.Alias
	}
	if len(u.Aliases) > 0 {
		return u.Aliases[0]
	}
	return ""
}

func (u User) IsBot() bool {
	return u.UserType != 0
}

func (u User) matchFields() []string {
	fields := []string{u.Nick, u.RealName, u.Pinyin, u.Alias}
	fields = append(fields, u.Aliases...)
	return fields
}

type seat struct {
	nick string
	role string
}

type Conversation struct {
	CID            string    `json:"cid"`
	Type           string    `json:"type"`
	Title          string    `json:"title"`
	MemberCount    int64     `json:"member_count"`
	CreateAt       int64     `json:"create_at"`
	LastModify     int64     `json:"last_modify"`
	LastModifyAt   string    `json:"last_modify_at"`
	UnreadCount    int64     `json:"unread_count"`
	IsTop          bool      `json:"is_top"`
	IsProject      bool      `json:"is_project"`
	IsNotification bool      `json:"is_notification"`
	IsBot          bool      `json:"is_bot"`
	IsArchived     bool      `json:"is_archived"`
	OwnerID        int64     `json:"owner_id,omitempty"`
	OtherUID       string    `json:"other_uid,omitempty"`
	Awaiting       *Awaiting `json:"awaiting,omitempty"`
	top            int64
	search         string
}

func Open(path, myUID string) (*Reader, error) {
	db, err := sqlitex.Open(path, "mode=ro&immutable=1")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	r := &Reader{path: filepath.Clean(path), db: db, quoteCache: map[string]*quoteHit{}, spoken: map[string]bool{}}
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

func (r *Reader) Path() string {
	return r.path
}

func (r *Reader) MyUID() string {
	if r.myUID == 0 {
		return ""
	}
	return strconv.FormatInt(r.myUID, 10)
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

	r.loadUsers()
	r.loadAliases()
	r.loadSeats()
	if err := r.loadConversations(); err != nil {
		return err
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

func scanAll(db *sql.DB, query string) ([]map[string]any, error) {
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			row[strings.ToLower(c)] = vals[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func rowValue(row map[string]any, names ...string) any {
	for _, n := range names {
		if v, ok := row[strings.ToLower(n)]; ok {
			return v
		}
	}
	return nil
}

func rowStr(row map[string]any, names ...string) string {
	return cleanText(sqlitex.Str(rowValue(row, names...)))
}

func rowInt(row map[string]any, names ...string) int64 {
	return sqlitex.Int(rowValue(row, names...))
}

func (r *Reader) loadUsers() {
	r.users = map[int64]User{}
	rows, err := scanAll(r.db, `SELECT * FROM tbuser_profile_v2`)
	if err != nil {
		return
	}
	for _, row := range rows {
		u := User{
			UID:      rowInt(row, "uid"),
			Nick:     rowStr(row, "nick"),
			RealName: rowStr(row, "realName", "real_name", "name"),
			Pinyin:   rowStr(row, "nickPinyin", "nick_pinyin", "pinyin"),
			Alias:    rowStr(row, "alias"),
			Mobile:   rowStr(row, "mobile", "phone"),
			Email:    rowStr(row, "email"),
			UserType: rowInt(row, "userType", "user_type"),
		}
		r.users[u.UID] = u
	}
	for uid, u := range r.users {
		if u.IsBot() {
			r.botIDs = append(r.botIDs, uid)
		}
	}
	sort.Slice(r.botIDs, func(i, j int) bool { return r.botIDs[i] < r.botIDs[j] })
}

var aliasColumns = []string{"aliasname", "alias_name", "alias", "name", "remarkname", "remark_name", "remark", "nick"}

func (r *Reader) loadAliases() {
	r.aliases = map[int64][]string{}
	rows, err := scanAll(r.db, `SELECT * FROM tbuser_alias_name`)
	if err != nil {
		return
	}
	for _, row := range rows {
		uid := rowInt(row, "uid", "userid", "user_id")
		if uid == 0 {
			continue
		}
		name := rowStr(row, aliasColumns...)
		if name == "" {
			continue
		}
		r.aliases[uid] = appendUnique(r.aliases[uid], name)
	}
	for uid, list := range r.aliases {
		u := r.users[uid]
		u.UID = uid
		u.Aliases = list
		if u.Alias == "" {
			u.Alias = list[0]
		}
		r.users[uid] = u
	}
}

func parseSeatExtension(raw string) (nick, role string) {
	if raw == "" {
		return "", ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return "", ""
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			for mk, mv := range m {
				if strings.EqualFold(mk, k) {
					if v := cleanText(sqlitex.Str(mv)); v != "" {
						return v
					}
				}
			}
		}
		return ""
	}
	nick = get("groupNick", "nickName", "nick", "realName")
	role = get("role", "roleName", "memberRole", "memberTag")
	return nick, role
}

func (r *Reader) loadSeats() {
	r.seats = map[string]map[int64]seat{}
	rows, err := scanAll(r.db, `SELECT * FROM tbuser_group_nick`)
	if err != nil {
		return
	}
	for _, row := range rows {
		cid := rowStr(row, "cid")
		uid := rowInt(row, "uid")
		if cid == "" || uid == 0 {
			continue
		}
		nick := rowStr(row, "groupnick", "group_nick", "nickname", "nick")
		role := ""
		ext := rowStr(row, "memberextension", "member_extension", "extension", "ext")
		extNick, extRole := parseSeatExtension(ext)
		if nick == "" {
			nick = extNick
		}
		if role == "" {
			role = extRole
		}
		if r.seats[cid] == nil {
			r.seats[cid] = map[int64]seat{}
		}
		r.seats[cid][uid] = seat{nick: nick, role: role}
	}
}

func (r *Reader) loadConversations() error {
	r.convByID = map[string]*Conversation{}
	rows, err := scanAll(r.db, `SELECT * FROM tbconversation`)
	if err != nil {
		return err
	}
	myUID := strconv.FormatInt(r.myUID, 10)
	for _, row := range rows {
		c := Conversation{
			CID:            rowStr(row, "cid"),
			Title:          rowStr(row, "title"),
			MemberCount:    rowInt(row, "memberCount", "member_count"),
			CreateAt:       rowInt(row, "createAt", "create_at"),
			LastModify:     rowInt(row, "lastModify", "last_modify"),
			UnreadCount:    rowInt(row, "unreadCount", "unread_count"),
			top:            rowInt(row, "top"),
			OwnerID:        rowInt(row, "ownerId", "owner_id", "owner"),
			IsNotification: rowInt(row, "isNotification", "is_notification") != 0,
		}
		if c.CID == "" {
			continue
		}
		if _, ok := row["status"]; ok {
			c.IsArchived = rowInt(row, "status") != 1
		}
		c.IsTop = c.top > 0
		c.LastModifyAt = formatMS(c.LastModify)
		if rowInt(row, "type") == 1 {
			c.Type = "single"
			other := ""
			for _, part := range strings.Split(c.CID, ":") {
				if part != "" && part != myUID {
					other = part
					break
				}
			}
			c.OtherUID = other
			if id, err := strconv.ParseInt(other, 10, 64); err == nil {
				if u, ok := r.users[id]; ok {
					if name := u.Name(); name != "" {
						c.Title = name
					}
					c.IsBot = u.IsBot()
				} else if c.Title == "" {
					c.Title = other
				}
			}
			c.search = r.singleSearchText(&c)
		} else {
			c.Type = "group"
			c.IsProject = isProjectGroup(rowStr(row, "extension"))
			c.search = strings.ToLower(c.Title + " " + c.CID)
		}
		r.convs = append(r.convs, c)
	}
	sort.SliceStable(r.convs, func(i, j int) bool {
		a, b := r.convs[i], r.convs[j]
		if a.IsArchived != b.IsArchived {
			return !a.IsArchived
		}
		if a.top != b.top {
			return a.top > b.top
		}
		return a.LastModify > b.LastModify
	})
	for i := range r.convs {
		r.convByID[r.convs[i].CID] = &r.convs[i]
		if r.convs[i].Type == "single" && r.convs[i].IsBot {
			r.botCIDs = append(r.botCIDs, r.convs[i].CID)
		}
	}
	sort.Strings(r.botCIDs)
	return nil
}

func (r *Reader) singleSearchText(c *Conversation) string {
	parts := []string{c.Title, c.CID, c.OtherUID}
	if id, err := strconv.ParseInt(c.OtherUID, 10, 64); err == nil {
		if u, ok := r.users[id]; ok {
			parts = append(parts, u.matchFields()...)
		}
	}
	return strings.ToLower(strings.Join(parts, " "))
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

func (r *Reader) GroupNick(cid string, uid int64) string {
	if s, ok := r.seats[cid][uid]; ok {
		return s.nick
	}
	return ""
}

func (r *Reader) UserName(cid string, uid int64) string {
	if cid != "" {
		if n := r.GroupNick(cid, uid); n != "" {
			return n
		}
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

func (r *Reader) Conversation(cid string) *Conversation {
	return r.convByID[cid]
}

func (r *Reader) isBotSender(uid int64) bool {
	for _, id := range r.botIDs {
		if id == uid {
			return true
		}
	}
	return false
}

func (r *Reader) HasSpoken(cid string) bool {
	if v, ok := r.spoken[cid]; ok {
		return v
	}
	found := false
	if table := r.cidTable[cid]; table != "" {
		var one any
		err := r.db.QueryRow(`SELECT 1 FROM "`+table+`" WHERE cid = ? AND senderId = ? AND recallStatus = 0
			AND NOT (`+systemMsgCond+`) LIMIT 1`,
			cid, r.myUID).Scan(&one)
		found = err == nil
	}
	r.spoken[cid] = found
	return found
}

func (r *Reader) ResolveSenders(s string) []int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if uid, err := strconv.ParseInt(s, 10, 64); err == nil {
		return []int64{uid}
	}
	q := strings.ToLower(s)
	exact := map[int64]bool{}
	partial := map[int64]bool{}
	match := func(uid int64, fields []string) {
		for _, f := range fields {
			lf := strings.ToLower(strings.TrimSpace(f))
			if lf == "" {
				continue
			}
			if lf == q {
				exact[uid] = true
			} else if strings.Contains(lf, q) {
				partial[uid] = true
			}
		}
	}
	for uid, u := range r.users {
		match(uid, append(u.matchFields(), strconv.FormatInt(uid, 10)))
	}
	for _, seats := range r.seats {
		for uid, s := range seats {
			match(uid, []string{s.nick})
		}
	}
	pick := exact
	if len(pick) == 0 {
		pick = partial
	}
	out := make([]int64, 0, len(pick))
	for uid := range pick {
		out = append(out, uid)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

var systemMsgCond = `COALESCE(creatorType, 0) = 2 OR COALESCE(contentType, 0) IN (102, 104, 1202)`

func (r *Reader) groupMembership() map[int64][]string {
	r.memberOnce.Do(func() {
		r.membership = map[int64][]string{}
		for i := range r.convs {
			c := &r.convs[i]
			if c.Type != "group" {
				continue
			}
			seen := map[int64]bool{}
			add := func(uid int64) {
				if uid == 0 || uid == r.myUID || seen[uid] {
					return
				}
				seen[uid] = true
				r.membership[uid] = append(r.membership[uid], c.CID)
			}
			add(c.OwnerID)
			for uid := range r.seats[c.CID] {
				add(uid)
			}
			if t := r.cidTable[c.CID]; t != "" {
				rows, err := r.db.Query(`SELECT senderId, COUNT(*) FROM "`+t+`" WHERE cid = ? AND recallStatus = 0 AND NOT (`+systemMsgCond+`) GROUP BY senderId`, c.CID)
				if err == nil {
					for rows.Next() {
						var uid, n any
						rows.Scan(&uid, &n)
						add(sqlitex.Int(uid))
					}
					rows.Close()
				}
			}
		}
	})
	return r.membership
}

type Stats struct {
	Conversations     int    `json:"conversations"`
	Users             int    `json:"users"`
	Messages          int64  `json:"messages"`
	LatestMessageTime int64  `json:"latest_message_time"`
	LatestMessageAt   string `json:"latest_message_at,omitempty"`
}

func (r *Reader) Stats() Stats {
	st := Stats{Users: len(r.users)}
	for i := range r.convs {
		if !r.convs[i].IsArchived {
			st.Conversations++
		}
	}
	for _, t := range r.tables {
		var n, mx any
		r.db.QueryRow(`SELECT COUNT(*), MAX(createdAt) FROM "`+t+`" WHERE recallStatus = 0`).Scan(&n, &mx)
		st.Messages += sqlitex.Int(n)
		if v := sqlitex.Int(mx); v > st.LatestMessageTime {
			st.LatestMessageTime = v
		}
	}
	st.LatestMessageAt = formatMS(st.LatestMessageTime)
	return st
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func formatMS(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
}
