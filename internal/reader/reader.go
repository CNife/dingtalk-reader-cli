package reader

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/snapshot"
	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

type Reader struct {
	path       string
	db         *sql.DB
	myUID      int64
	uid        string
	meta       map[string]string
	users      map[int64]User
	singleCID  map[int64]string
	seats      map[string]map[int64]seat
	convs      []Conversation
	convByID   map[string]*Conversation
	botIDs     []int64
	botCIDs    []string
	membership map[int64][]string
	spoken     map[string]bool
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
	r := &Reader{
		path:      filepath.Clean(path),
		db:        db,
		spoken:    map[string]bool{},
		meta:      map[string]string{},
		singleCID: map[int64]string{},
	}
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

func (r *Reader) Meta(key string) string {
	return r.meta[key]
}

func (r *Reader) load() error {
	rows, err := r.db.Query(`SELECT key, COALESCE(value, '') FROM meta`)
	if err != nil {
		return snapshot.ErrLegacySnapshot
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return err
		}
		r.meta[k] = v
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if err := snapshot.ValidateMeta(r.meta); err != nil {
		return err
	}
	if uid := strings.TrimSpace(r.meta[snapshot.MetaUID]); uid != "" && r.uid == "" {
		r.uid = uid
	}
	if err := r.loadUsers(); err != nil {
		return err
	}
	if err := r.loadSeats(); err != nil {
		return err
	}
	if err := r.loadConversations(); err != nil {
		return err
	}
	return nil
}

func (r *Reader) loadUsers() error {
	r.users = map[int64]User{}
	r.singleCID = map[int64]string{}
	rows, err := r.db.Query(`SELECT uid, COALESCE(name, ''), COALESCE(real_name, ''), COALESCE(nick, ''),
		COALESCE(pinyin, ''), COALESCE(alias, ''), COALESCE(aliases_json, ''), COALESCE(is_bot, 0),
		COALESCE(single_cid, '') FROM users`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var uid, isBot int64
		var name, realName, nick, pinyin, alias, aliasesJSON, single string
		if err := rows.Scan(&uid, &name, &realName, &nick, &pinyin, &alias, &aliasesJSON, &isBot, &single); err != nil {
			rows.Close()
			return err
		}
		var aliases []string
		if aliasesJSON != "" {
			json.Unmarshal([]byte(aliasesJSON), &aliases)
		}
		u := User{
			UID: uid, Nick: nick, RealName: realName, Pinyin: pinyin,
			Alias: alias, Aliases: aliases,
		}
		if isBot != 0 {
			u.UserType = 2
			r.botIDs = append(r.botIDs, uid)
		}
		if u.Name() == "" {
			u.Alias = name
		}
		r.users[uid] = u
		if single != "" {
			r.singleCID[uid] = single
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	sort.Slice(r.botIDs, func(i, j int) bool { return r.botIDs[i] < r.botIDs[j] })
	return nil
}

func (r *Reader) loadSeats() error {
	r.seats = map[string]map[int64]seat{}
	rows, err := r.db.Query(`SELECT cid, uid, COALESCE(group_nick, ''), COALESCE(role, '') FROM group_members`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cid, nick, role string
		var uid int64
		if err := rows.Scan(&cid, &uid, &nick, &role); err != nil {
			rows.Close()
			return err
		}
		if r.seats[cid] == nil {
			r.seats[cid] = map[int64]seat{}
		}
		r.seats[cid][uid] = seat{nick: nick, role: role}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	return nil
}

func (r *Reader) loadConversations() error {
	r.convByID = map[string]*Conversation{}
	rows, err := r.db.Query(`SELECT cid, COALESCE(kind, ''), COALESCE(type, ''), COALESCE(title, ''),
		COALESCE(member_count, 0), COALESCE(unread_count, 0), COALESCE(is_top, 0), COALESCE(top_order, 0),
		COALESCE(is_project, 0), COALESCE(is_bot, 0), COALESCE(is_archived, 0), COALESCE(is_notification, 0),
		COALESCE(owner_id, 0), COALESCE(other_uid, ''), COALESCE(create_at, 0), COALESCE(last_modify, 0),
		COALESCE(search_text, '') FROM conversations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c Conversation
		var memberCount, unread, isTop, topOrder, isProject, isBot, isArchived, isNotif, ownerID, createAt, lastModify int64
		var otherUID, search string
		if err := rows.Scan(&c.CID, new(string), &c.Type, &c.Title, &memberCount, &unread, &isTop, &topOrder,
			&isProject, &isBot, &isArchived, &isNotif, &ownerID, &otherUID, &createAt, &lastModify, &search); err != nil {
			rows.Close()
			return err
		}
		c.MemberCount, c.UnreadCount, c.top = memberCount, unread, topOrder
		c.IsTop, c.IsProject, c.IsBot, c.IsArchived, c.IsNotification = isTop != 0, isProject != 0, isBot != 0, isArchived != 0, isNotif != 0
		c.OwnerID, c.OtherUID, c.CreateAt, c.LastModify = ownerID, otherUID, createAt, lastModify
		c.LastModifyAt = formatMS(c.LastModify)
		c.search = search
		if c.CID == "" {
			continue
		}
		r.convs = append(r.convs, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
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
	var one int
	err := r.db.QueryRow(`SELECT 1 FROM messages WHERE cid = ? AND sender_id = ? AND is_recalled = 0 AND is_system = 0 LIMIT 1`,
		cid, r.myUID).Scan(&one)
	found = err == nil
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

func (r *Reader) groupMembership() map[int64][]string {
	if r.membership != nil {
		return r.membership
	}
	r.membership = map[int64][]string{}
	for i := range r.convs {
		c := &r.convs[i]
		if c.Type != "group" {
			continue
		}
		seats := r.seats[c.CID]
		if len(seats) == 0 {
			continue
		}
		uids := make([]int64, 0, len(seats))
		for uid := range seats {
			uids = append(uids, uid)
		}
		sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
		for _, uid := range uids {
			if uid == 0 || uid == r.myUID {
				continue
			}
			r.membership[uid] = append(r.membership[uid], c.CID)
		}
	}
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
	st := Stats{}
	if err := r.db.QueryRow(`SELECT count(*) FROM conversations WHERE is_archived = 0`).Scan(&st.Conversations); err != nil {
		st.Conversations = 0
	}
	if err := r.db.QueryRow(`SELECT count(*) FROM users`).Scan(&st.Users); err != nil {
		st.Users = 0
	}
	var lx any
	if err := r.db.QueryRow(`SELECT count(*), MAX(created_at) FROM messages WHERE is_recalled = 0`).Scan(&st.Messages, &lx); err != nil {
		st.Messages = 0
	}
	st.LatestMessageTime = sqlitex.Int(lx)
	st.LatestMessageAt = formatMS(st.LatestMessageTime)
	return st
}

func formatMS(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
}
