package reader

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type ContactGroup struct {
	CID   string `json:"cid"`
	Title string `json:"title"`
}

type ContactItem struct {
	UID       int64          `json:"uid"`
	Name      string         `json:"name"`
	Alias     string         `json:"alias,omitempty"`
	Aliases   []string       `json:"aliases,omitempty"`
	SingleCID string         `json:"single_cid,omitempty"`
	Groups    []ContactGroup `json:"groups,omitempty"`
	last      int64
}

func (r *Reader) Contacts(query string, noBots bool, limit, offset int) (int, []ContactItem) {
	return r.contacts([]string{query}, noBots, limit, offset)
}

func (r *Reader) ContactsMulti(queries []string, noBots bool, limit, offset int) (int, []ContactItem) {
	return r.contacts(queries, noBots, limit, offset)
}

func (r *Reader) contacts(queries []string, noBots bool, limit, offset int) (int, []ContactItem) {
	membership := r.groupMembership()
	kws := make([]string, 0, len(queries))
	for _, q := range queries {
		if q = strings.ToLower(strings.TrimSpace(q)); q != "" {
			kws = append(kws, q)
		}
	}

	out := []ContactItem{}
	for uid, u := range r.users {
		if uid == r.myUID {
			continue
		}
		if noBots && u.IsBot() {
			continue
		}
		name := u.Name()
		if name == "" {
			continue
		}
		fields := append(u.matchFields(), strconv.FormatInt(uid, 10))
		if len(kws) > 0 && !matchAnyQuery(fields, kws) {
			continue
		}
		item := ContactItem{
			UID: uid, Name: name, Alias: u.Alias, Aliases: u.Aliases,
		}
		if cid := r.singleCID[uid]; cid != "" {
			if c := r.convByID[cid]; c != nil && c.Type == "single" && !c.IsArchived {
				item.SingleCID = c.CID
				item.last = c.LastModify
			}
		}
		for _, cid := range membership[uid] {
			if c := r.convByID[cid]; c != nil && c.Type == "group" && !c.IsArchived {
				item.Groups = append(item.Groups, ContactGroup{CID: cid, Title: c.Title})
				if c.LastModify > item.last {
					item.last = c.LastModify
				}
			}
		}
		out = append(out, item)
	}
	namePrefix := func(c ContactItem) bool {
		for _, kw := range kws {
			if strings.HasPrefix(strings.ToLower(c.Name), kw) {
				return true
			}
		}
		return false
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.SingleCID != "") != (b.SingleCID != "") {
			return a.SingleCID != ""
		}
		if namePrefix(a) != namePrefix(b) {
			return namePrefix(a)
		}
		if a.last != b.last {
			return a.last > b.last
		}
		if len([]rune(a.Name)) != len([]rune(b.Name)) {
			return len([]rune(a.Name)) < len([]rune(b.Name))
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.UID < b.UID
	})
	total := len(out)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return total, []ContactItem{}
	}
	end := total
	if limit > 0 && limit < total-offset {
		end = offset + limit
	}
	return total, out[offset:end]
}

func matchAnyField(fields []string, q string) bool {
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

func matchAnyQuery(fields []string, queries []string) bool {
	for _, q := range queries {
		if matchAnyField(fields, q) {
			return true
		}
	}
	return false
}

type Member struct {
	UID       int64    `json:"uid"`
	Name      string   `json:"name"`
	GroupNick string   `json:"group_nick,omitempty"`
	Role      string   `json:"role,omitempty"`
	Alias     string   `json:"alias,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
	IsOwner   bool     `json:"is_owner"`
	IsBot     bool     `json:"is_bot"`
	Messages  int64    `json:"messages"`
}

type memberRow struct {
	nick     string
	role     string
	isOwner  bool
	messages int64
}

func (r *Reader) Members(cid, keyword string, limit, offset int) (int, []Member, error) {
	c := r.convByID[cid]
	if c == nil {
		return 0, []Member{}, nil
	}
	if c.Type != "group" {
		return 0, nil, fmt.Errorf("%w：members 仅支持群聊会话", ErrInvalidQuery)
	}
	rows, err := r.db.Query(`SELECT uid, COALESCE(group_nick, ''), COALESCE(role, ''),
		COALESCE(is_owner, 0), COALESCE(message_count, 0) FROM group_members WHERE cid = ?`, cid)
	if err != nil {
		return 0, nil, err
	}
	byUID := map[int64]memberRow{}
	for rows.Next() {
		var uid, isOwner, messages int64
		var nick, role string
		if err := rows.Scan(&uid, &nick, &role, &isOwner, &messages); err != nil {
			rows.Close()
			return 0, nil, err
		}
		if uid == 0 {
			continue
		}
		byUID[uid] = memberRow{nick: nick, role: role, isOwner: isOwner != 0, messages: messages}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, nil, err
	}
	rows.Close()
	if c.OwnerID != 0 {
		if _, ok := byUID[c.OwnerID]; !ok {
			byUID[c.OwnerID] = memberRow{isOwner: true}
		}
	}
	rows, err = r.db.Query(`SELECT sender_id, count(*) FROM messages
		WHERE cid = ? AND is_recalled = 0 AND is_system = 0 AND sender_id != 0 GROUP BY sender_id`, cid)
	if err != nil {
		return 0, nil, err
	}
	for rows.Next() {
		var uid, messages int64
		if err := rows.Scan(&uid, &messages); err != nil {
			rows.Close()
			return 0, nil, err
		}
		if _, ok := byUID[uid]; !ok {
			byUID[uid] = memberRow{messages: messages}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, nil, err
	}
	rows.Close()
	uids := make([]int64, 0, len(byUID))
	for uid := range byUID {
		uids = append(uids, uid)
	}
	kw := strings.ToLower(strings.TrimSpace(keyword))
	out := []Member{}
	for _, uid := range uids {
		u := r.users[uid]
		mr := byUID[uid]
		name := u.Name()
		if name == "" {
			name = mr.nick
		}
		if name == "" {
			name = strconv.FormatInt(uid, 10)
		}
		fields := append(u.matchFields(), name, mr.nick, strconv.FormatInt(uid, 10))
		if kw != "" && !matchAnyField(fields, kw) {
			continue
		}
		out = append(out, Member{
			UID: uid, Name: name, GroupNick: mr.nick, Role: mr.role,
			Alias: u.Alias, Aliases: u.Aliases, IsOwner: mr.isOwner || uid == c.OwnerID,
			IsBot: u.IsBot(), Messages: mr.messages,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.IsOwner != b.IsOwner {
			return a.IsOwner
		}
		if a.Messages != b.Messages {
			return a.Messages > b.Messages
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.UID < b.UID
	})
	total := len(out)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return total, []Member{}, nil
	}
	end := total
	if limit > 0 && limit < total-offset {
		end = offset + limit
	}
	return total, out[offset:end], nil
}
