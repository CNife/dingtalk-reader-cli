package reader

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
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
	single := map[int64]*Conversation{}
	for i := range r.convs {
		c := &r.convs[i]
		if c.Type != "single" || c.IsArchived {
			continue
		}
		id, err := strconv.ParseInt(c.OtherUID, 10, 64)
		if err != nil {
			continue
		}
		if old := single[id]; old == nil || c.LastModify > old.LastModify {
			single[id] = c
		}
	}
	membership := r.groupMembership()
	kw := strings.ToLower(strings.TrimSpace(query))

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
		if kw != "" && !matchAnyField(fields, kw) {
			continue
		}
		item := ContactItem{
			UID: uid, Name: name, Alias: u.Alias, Aliases: u.Aliases,
		}
		if c := single[uid]; c != nil {
			item.SingleCID = c.CID
			item.last = c.LastModify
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
		return kw != "" && strings.HasPrefix(strings.ToLower(c.Name), kw)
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

func (r *Reader) Members(cid, keyword string, limit, offset int) (int, []Member, error) {
	c := r.convByID[cid]
	if c == nil {
		return 0, []Member{}, nil
	}
	if c.Type != "group" {
		return 0, nil, fmt.Errorf("%w：members 仅支持群聊会话", ErrInvalidQuery)
	}
	table := r.cidTable[cid]
	counts := map[int64]int64{}
	if table != "" {
		rows, err := r.db.Query(`SELECT senderId, COUNT(*) FROM "`+table+`" WHERE cid = ? AND recallStatus = 0 AND NOT (`+systemMsgCond+`) GROUP BY senderId`, cid)
		if err != nil {
			return 0, nil, err
		}
		for rows.Next() {
			var uid, n any
			rows.Scan(&uid, &n)
			counts[sqlitex.Int(uid)] = sqlitex.Int(n)
		}
		rows.Close()
	}
	seen := map[int64]bool{}
	var uids []int64
	add := func(uid int64) {
		if uid == 0 || seen[uid] {
			return
		}
		seen[uid] = true
		uids = append(uids, uid)
	}
	for uid := range r.seats[cid] {
		add(uid)
	}
	add(c.OwnerID)
	for uid := range counts {
		add(uid)
	}
	kw := strings.ToLower(strings.TrimSpace(keyword))
	out := []Member{}
	for _, uid := range uids {
		u := r.users[uid]
		seat := r.seats[cid][uid]
		name := u.Name()
		if name == "" {
			name = seat.nick
		}
		if name == "" {
			name = strconv.FormatInt(uid, 10)
		}
		fields := append(u.matchFields(), name, seat.nick, strconv.FormatInt(uid, 10))
		if kw != "" && !matchAnyField(fields, kw) {
			continue
		}
		out = append(out, Member{
			UID: uid, Name: name, GroupNick: seat.nick, Role: seat.role,
			Alias: u.Alias, Aliases: u.Aliases, IsOwner: uid == c.OwnerID,
			IsBot: u.IsBot(), Messages: counts[uid],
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
