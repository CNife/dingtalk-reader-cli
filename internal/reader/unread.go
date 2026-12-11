package reader

import (
	"sort"
)

type UnreadConversation struct {
	CID         string    `json:"cid"`
	Title       string    `json:"title"`
	Type        string    `json:"type"`
	IsProject   bool      `json:"is_project"`
	IsBot       bool      `json:"is_bot"`
	Unread      int64     `json:"unread"`
	MentionsMe  bool      `json:"mentions_me"`
	MentionsAll bool      `json:"mentions_all"`
	LastTime    int64     `json:"last_time"`
	LastAt      string    `json:"last_at"`
	Messages    []Message `json:"messages"`
}

func (r *Reader) Unread(maxMessages int, noBots bool) ([]UnreadConversation, error) {
	if maxMessages <= 0 {
		maxMessages = 5
	}
	out := []UnreadConversation{}
	for i := range r.convs {
		c := &r.convs[i]
		if c.IsArchived || c.UnreadCount <= 0 {
			continue
		}
		if noBots && c.IsBot {
			continue
		}
		recent := []Message{}
		if table := r.cidTable[c.CID]; table != "" {
			var err error
			recent, err = r.recentMessages(table, c.CID, int(c.UnreadCount))
			if err != nil {
				return nil, err
			}
		}
		for j, k := 0, len(recent)-1; j < k; j, k = j+1, k-1 {
			recent[j], recent[k] = recent[k], recent[j]
		}
		u := UnreadConversation{
			CID: c.CID, Title: c.Title, Type: c.Type, IsProject: c.IsProject,
			IsBot: c.IsBot, Unread: c.UnreadCount, LastTime: c.LastModify,
		}
		for _, m := range recent {
			if m.CreatedAt > u.LastTime {
				u.LastTime = m.CreatedAt
			}
			if m.IsMine || m.IsSystem {
				continue
			}
			u.MentionsMe = u.MentionsMe || m.MentionsMe
			u.MentionsAll = u.MentionsAll || m.MentionsAll
		}
		u.Messages = unreadTail(recent, maxMessages)
		u.LastAt = formatMS(u.LastTime)
		out = append(out, u)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := unreadRank(out[i]), unreadRank(out[j])
		if ri != rj {
			return ri < rj
		}
		if out[i].LastTime != out[j].LastTime {
			return out[i].LastTime > out[j].LastTime
		}
		return out[i].CID < out[j].CID
	})
	return out, nil
}

func unreadRank(c UnreadConversation) int {
	switch {
	case c.MentionsMe:
		return 0
	case c.IsBot:
		return 3
	case c.Type == "single":
		return 1
	default:
		return 2
	}
}

func unreadTail(msgs []Message, n int) []Message {
	out := []Message{}
	for i := len(msgs) - 1; i >= 0 && len(out) < n; i-- {
		if m := msgs[i]; !m.IsMine && !m.IsSystem {
			out = append(out, m)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (r *Reader) recentMessages(table, cid string, limit int) ([]Message, error) {
	rows, err := r.db.Query(`SELECT `+r.columns(table)+` FROM "`+table+`" WHERE cid = ? AND recallStatus = 0
		ORDER BY createdAt DESC, mid DESC LIMIT ?`, cid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := r.scanMessages(rows, true, true)
	if msgs == nil {
		msgs = []Message{}
	}
	return msgs, err
}
