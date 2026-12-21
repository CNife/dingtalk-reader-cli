package snapshot

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

type BuildResult struct {
	Conversations   int
	Users           int
	LatestMessageMS int64
	SyncedAtMS      int64
}

type userInfo struct {
	UID      int64
	Nick     string
	RealName string
	Pinyin   string
	Alias    string
	Aliases  []string
	IsBot    bool
}

func (u userInfo) Name() string {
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

func (u userInfo) matchFields() []string {
	fields := []string{u.Nick, u.RealName, u.Pinyin, u.Alias}
	fields = append(fields, u.Aliases...)
	return fields
}

type seatInfo struct {
	nick string
	role string
}

type convInfo struct {
	CID            string
	Kind           string
	Type           string
	Title          string
	MemberCount    int64
	UnreadCount    int64
	IsTop          bool
	TopOrder       int64
	IsProject      bool
	IsBot          bool
	IsArchived     bool
	IsNotification bool
	OwnerID        int64
	OtherUID       string
	CreateAt       int64
	LastModify     int64
	SearchText     string
}

type projector struct {
	raw          *sql.DB
	uid          int64
	myUID        string
	users        map[int64]userInfo
	seats        map[string]map[int64]seatInfo
	convs        []convInfo
	convByID     map[string]*convInfo
	cidTable     map[string]string
	botIDs       map[int64]bool
	botCIDs      map[string]bool
	quoteCache   map[string]*qHit
	quoteLookups int
	imageInfos   map[messageKey][]rawImageInfo
	singleByUID  map[int64]string
	rawMsgTables []string
}

type groupMember struct {
	CID           string
	UID           int64
	GroupNick     string
	Role          string
	IsOwner       bool
	MessageCount  int64
	LastMessageAt int64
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

func rowRaw(row map[string]any, names ...string) string {
	return sqlitex.Str(rowValue(row, names...))
}

func rowInt(row map[string]any, names ...string) int64 {
	return sqlitex.Int(rowValue(row, names...))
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

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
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

var aliasColumns = []string{"aliasname", "alias_name", "alias", "name", "remarkname", "remark_name", "remark", "nick"}

func (p *projector) loadUsers() error {
	p.users = map[int64]userInfo{}
	p.botIDs = map[int64]bool{}
	rows, err := scanAll(p.raw, `SELECT * FROM tbuser_profile_v2`)
	if err == nil {
		for _, row := range rows {
			u := userInfo{
				UID:      rowInt(row, "uid"),
				Nick:     rowStr(row, "nick"),
				RealName: rowStr(row, "realName", "real_name", "name"),
				Pinyin:   rowStr(row, "nickPinyin", "nick_pinyin", "pinyin"),
				Alias:    rowStr(row, "alias"),
				IsBot:    rowInt(row, "userType", "user_type") != 0,
			}
			p.users[u.UID] = u
		}
	}
	aliasRows, err := scanAll(p.raw, `SELECT * FROM tbuser_alias_name`)
	if err == nil {
		aliases := map[int64][]string{}
		for _, row := range aliasRows {
			uid := rowInt(row, "uid", "userid", "user_id")
			if uid == 0 {
				continue
			}
			name := rowStr(row, aliasColumns...)
			if name == "" {
				continue
			}
			aliases[uid] = appendUnique(aliases[uid], name)
		}
		for uid, list := range aliases {
			u := p.users[uid]
			u.UID = uid
			u.Aliases = list
			if u.Alias == "" {
				u.Alias = list[0]
			}
			p.users[uid] = u
		}
	}
	for uid, u := range p.users {
		if u.IsBot {
			p.botIDs[uid] = true
		}
	}
	return nil
}

func (p *projector) loadSeats() error {
	p.seats = map[string]map[int64]seatInfo{}
	rows, err := scanAll(p.raw, `SELECT * FROM tbuser_group_nick`)
	if err != nil {
		return nil
	}
	for _, row := range rows {
		cid := rowStr(row, "cid")
		uid := rowInt(row, "uid")
		if cid == "" || uid == 0 {
			continue
		}
		nick := rowStr(row, "groupnick", "group_nick", "nickname", "nick")
		ext := rowStr(row, "memberextension", "member_extension", "extension", "ext")
		extNick, extRole := parseSeatExtension(ext)
		if nick == "" {
			nick = extNick
		}
		if p.seats[cid] == nil {
			p.seats[cid] = map[int64]seatInfo{}
		}
		p.seats[cid][uid] = seatInfo{nick: nick, role: extRole}
	}
	return nil
}

func (p *projector) loadConversations() error {
	p.convByID = map[string]*convInfo{}
	p.botCIDs = map[string]bool{}
	rows, err := scanAll(p.raw, `SELECT * FROM tbconversation`)
	if err != nil {
		return err
	}
	for _, row := range rows {
		cid := rowStr(row, "cid")
		if cid == "" {
			continue
		}
		c := convInfo{
			CID:            cid,
			Title:          rowStr(row, "title"),
			MemberCount:    rowInt(row, "memberCount", "member_count"),
			CreateAt:       rowInt(row, "createAt", "create_at"),
			LastModify:     rowInt(row, "lastModify", "last_modify"),
			UnreadCount:    rowInt(row, "unreadCount", "unread_count"),
			TopOrder:       rowInt(row, "top"),
			OwnerID:        rowInt(row, "ownerId", "owner_id", "owner"),
			IsNotification: rowInt(row, "isNotification", "is_notification") != 0,
		}
		if _, ok := row["status"]; ok {
			c.IsArchived = rowInt(row, "status") != 1
		}
		c.IsTop = c.TopOrder > 0
		if rowInt(row, "type") == 1 {
			c.Type = "single"
			other := ""
			for _, part := range strings.Split(c.CID, ":") {
				if part != "" && part != p.myUID {
					other = part
					break
				}
			}
			c.OtherUID = other
			if id, err := strconv.ParseInt(other, 10, 64); err == nil {
				if u, ok := p.users[id]; ok {
					if name := u.Name(); name != "" {
						c.Title = name
					}
					c.IsBot = u.IsBot
				} else if c.Title == "" {
					c.Title = other
				}
			}
			parts := []string{c.Title, c.CID, c.OtherUID}
			if id, err := strconv.ParseInt(c.OtherUID, 10, 64); err == nil {
				if u, ok := p.users[id]; ok {
					parts = append(parts, u.matchFields()...)
				}
			}
			c.SearchText = strings.ToLower(strings.Join(parts, " "))
		} else {
			c.Type = "group"
			c.IsProject = isProjectGroup(rowStr(row, "extension"))
			c.SearchText = strings.ToLower(c.Title + " " + c.CID)
		}
		switch {
		case c.IsBot:
			c.Kind = "bot"
		case c.Type == "single":
			c.Kind = "single"
		case c.IsProject:
			c.Kind = "project"
		default:
			c.Kind = "group"
		}
		p.convs = append(p.convs, c)
	}
	for i := range p.convs {
		p.convByID[p.convs[i].CID] = &p.convs[i]
		if p.convs[i].Type == "single" && p.convs[i].IsBot {
			p.botCIDs[p.convs[i].CID] = true
		}
	}
	p.singleByUID = map[int64]string{}
	best := map[int64]int64{}
	for i := range p.convs {
		c := &p.convs[i]
		if c.Type != "single" || c.IsArchived {
			continue
		}
		id, err := strconv.ParseInt(c.OtherUID, 10, 64)
		if err != nil {
			continue
		}
		if old, ok := best[id]; !ok || c.LastModify > old {
			best[id] = c.LastModify
			p.singleByUID[id] = c.CID
		}
	}
	return nil
}

func (p *projector) userName(cid string, uid int64) string {
	if cid != "" {
		if s, ok := p.seats[cid][uid]; ok && s.nick != "" {
			return s.nick
		}
	}
	if u, ok := p.users[uid]; ok && u.Name() != "" {
		return u.Name()
	}
	if uid == 0 {
		return ""
	}
	return strconv.FormatInt(uid, 10)
}

func (p *projector) loadMessageTables() ([]string, error) {
	rows, err := p.raw.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name LIKE 'tbmsg\_%' ESCAPE '\'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil && len(n) == len("tbmsg_000") {
			tables = append(tables, n)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(tables)
	return tables, nil
}

func (p *projector) buildCIDTable(tables []string) {
	p.cidTable = map[string]string{}
	for _, t := range tables {
		rows, err := p.raw.Query(`SELECT DISTINCT cid FROM "` + t + `"`)
		if err != nil {
			continue
		}
		for rows.Next() {
			var cid any
			rows.Scan(&cid)
			p.cidTable[sqlitex.Str(cid)] = t
		}
		rows.Close()
	}
}

func (p *projector) quoteSource(cid string, rowExt map[string]any) (string, string, int64) {
	sourceMid := sqlitex.Int(rowExt["topicSourceMsgId"])
	if sourceMid == 0 {
		return "", "", 0
	}
	sourceCID := sqlitex.Str(rowExt["topicSourceCid"])
	if sourceCID == "" {
		sourceCID = cid
	}
	table := p.cidTable[sourceCID]
	if table == "" {
		table = p.cidTable[cid]
	}
	return table, sourceCID, sourceMid
}

func (p *projector) resolveQuote(ct int64, cid string, rowExt map[string]any) *quote {
	if ct != CTQuote {
		return nil
	}
	table, sourceCID, sourceMid := p.quoteSource(cid, rowExt)
	if table == "" {
		return nil
	}
	hit := p.quoteHit(table, sourceCID, sourceMid, nil)
	if hit == nil || hit.quote == nil {
		return nil
	}
	return hit.quote
}

func (p *projector) lookupQuoteCached(table, sourceCID string, sourceMid int64) *quote {
	hit := p.quoteHit(table, sourceCID, sourceMid, nil)
	if hit == nil {
		return nil
	}
	return hit.quote
}

func (p *projector) lookupOriginalCached(table, sourceCID string, sourceMid int64, visiting map[string]bool) string {
	hit := p.quoteHit(table, sourceCID, sourceMid, visiting)
	if hit == nil {
		return ""
	}
	return hit.full
}

func (p *projector) quoteHit(table, sourceCID string, sourceMid int64, visiting map[string]bool) *qHit {
	key := table + "/" + sourceCID + "/" + strconv.FormatInt(sourceMid, 10)
	if hit, ok := p.quoteCache[key]; ok {
		return hit
	}
	if visiting == nil {
		visiting = map[string]bool{}
	}
	if visiting[key] {
		return &qHit{}
	}
	visiting[key] = true
	q, full, images, refs, resultCID := p.lookupQuote(table, sourceMid, sourceCID, visiting)
	delete(visiting, key)
	hit := &qHit{quote: q, full: full, images: images, refs: refs, cid: resultCID, mid: sourceMid}
	p.quoteCache[key] = hit
	return hit
}

func (p *projector) lookupQuote(table string, mid int64, sourceCID string, visiting map[string]bool) (*quote, string, *imageGroupBuilder, []imageRef, string) {
	p.quoteLookups++
	row, ok := queryRowMap(p.raw, `SELECT * FROM "`+table+`" WHERE mid = ? AND cid = ? LIMIT 1`, mid, sourceCID)
	if !ok {
		return nil, "", nil, nil, ""
	}
	if rowInt(row, "recallStatus") != 0 {
		return nil, "", nil, nil, ""
	}
	resultCID := rowRaw(row, "cid")
	if resultCID == "" {
		resultCID = sourceCID
	}
	sender := rowInt(row, "senderId")
	created := rowInt(row, "createdAt")
	ctInt := rowInt(row, "contentType")
	attRaw := rowRaw(row, "attachments")
	contentMap := jsonObject(rowRaw(row, "content"))
	rowExt := jsonObject(rowRaw(row, "extension"))
	images, refs := p.collectRowImages(resultCID, mid, ctInt, contentMap, rowExt, attRaw)
	text, _ := contentText(ctInt, contentMap, rowExt, attRaw)
	full := text
	if ctInt == CTRichText {
		text = p.richTextText(resultCID, contentMap, text, visiting)
		full = text
	} else if ctInt == CTQuote {
		if qTable, qCID, qMid := p.quoteSource(resultCID, rowExt); qTable != "" {
			if inner := p.quoteHit(qTable, qCID, qMid, visiting); inner != nil && inner.quote != nil {
				text = quoteLine(inner.quote) + "\n" + text
				full = quoteLine(&quote{SenderName: inner.quote.SenderName, Text: inner.full}) + "\n" + full
			}
		}
	}
	text = cleanText(text)
	full = cleanText(full)
	if full == "" {
		full = text
	}
	if full == "" {
		full = "[" + typeName(ctInt, contentMap, rowExt, attRaw) + "]"
	}
	text = full
	return &quote{
		Mid: mid, CID: resultCID, SenderID: sender,
		SenderName:   cleanText(p.userName(resultCID, sender)),
		CreatedAtStr: formatMS(created),
		Text:         text,
	}, full, images, refs, resultCID
}

func (p *projector) richTextText(cid string, content map[string]any, fallback string, visiting map[string]bool) string {
	ext := firstAttachmentExt(content)
	md := sqlitex.Str(ext["markdown"])
	origMid := sqlitex.Int(ext["md_original_mid"])
	if md == "" || origMid == 0 {
		return fallback
	}
	origCID := sqlitex.Str(ext["md_original_cid"])
	if origCID == "" {
		origCID = cid
	}
	table := p.cidTable[origCID]
	if table == "" {
		table = p.cidTable[cid]
	}
	if table == "" {
		return fallback
	}
	full := p.lookupOriginalCached(table, origCID, origMid, visiting)
	if strings.TrimSpace(full) == "" {
		return fallback
	}
	if replaced := richTextWithOriginal(md, full); replaced != "" {
		return replaced
	}
	return fallback
}

func (p *projector) loadImageInfo() {
	p.imageInfos = map[messageKey][]rawImageInfo{}
	rows, err := p.raw.Query(`SELECT cid, mid, url, local_path, image_type FROM im_image_info ORDER BY primary_key`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var cid, mid, url, localPath, typ any
		if rows.Scan(&cid, &mid, &url, &localPath, &typ) != nil {
			continue
		}
		cidStr := sqlitex.Str(cid)
		midInt := sqlitex.Int(mid)
		if cidStr == "" || midInt == 0 {
			continue
		}
		u := sqlitex.Str(url)
		lp := sqlitex.Str(localPath)
		if u == "" && lp == "" {
			continue
		}
		t := sqlitex.Int(typ)
		isThumb := t == 1 || (t != 2 && urlIsThumb(u))
		key := messageKey{CID: cidStr, MID: midInt}
		p.imageInfos[key] = append(p.imageInfos[key], rawImageInfo{URL: u, LocalPath: lp, IsThumb: isThumb})
	}
}

func (p *projector) collectRowImages(cid string, mid int64, ct int64, content, rowExt map[string]any, attRaw string) (*imageGroupBuilder, []imageRef) {
	b := newImageGroupBuilder()
	var refs []imageRef
	rowKey := ""
	if ct == CTImage {
		rowKey = "row:" + cid + "/" + strconv.FormatInt(mid, 10)
	}
	collectMessageImageSources(b, &refs, cid, ct, content, rowExt, attRaw, rowKey)
	for _, row := range p.imageInfos[messageKey{CID: cid, MID: mid}] {
		keys := []string{}
		if rowKey != "" {
			keys = append(keys, rowKey)
		}
		b.addCandidate(imageCandidate{URL: row.URL, LocalPath: row.LocalPath, IsOriginal: !row.IsThumb}, keys...)
	}
	return b, dedupeImageRefs(refs)
}

func dedupeImageRefs(refs []imageRef) []imageRef {
	out := make([]imageRef, 0, len(refs))
	seen := map[imageRef]bool{}
	for _, ref := range refs {
		if ref.MID == 0 || ref.CID == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

func (p *projector) traceImageRefs(b *imageGroupBuilder, refs []imageRef, fallbackCID string, depth int, visited map[string]bool) {
	if depth >= 10 {
		return
	}
	for _, ref := range refs {
		rcid := ref.CID
		if rcid == "" {
			rcid = fallbackCID
		}
		if rcid == "" || ref.MID == 0 {
			continue
		}
		key := rcid + "/" + strconv.FormatInt(ref.MID, 10)
		if visited[key] {
			continue
		}
		visited[key] = true
		table := p.cidTable[rcid]
		if table == "" {
			table = p.cidTable[fallbackCID]
		}
		if table == "" {
			continue
		}
		hit := p.quoteHit(table, rcid, ref.MID, nil)
		if hit == nil {
			continue
		}
		if hit.images != nil {
			b.merge(hit.images)
		}
		childCID := hit.cid
		if childCID == "" {
			childCID = rcid
		}
		p.traceImageRefs(b, hit.refs, childCID, depth+1, visited)
	}
}

func imageLocalSize(path string) (int64, bool) {
	if path == "" || strings.HasPrefix(path, `\\`) {
		return 0, false
	}
	st, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	return st.Size(), true
}

func selectImageCandidate(cands []storedCandidate) image {
	if len(cands) == 0 {
		return image{}
	}
	type candidateState struct {
		candidate storedCandidate
		cached    bool
		size      int64
	}
	states := make([]candidateState, 0, len(cands))
	for _, c := range cands {
		size, ok := imageLocalSize(c.LocalPath)
		cached := ok && size > 500
		states = append(states, candidateState{candidate: c, cached: cached, size: size})
	}
	chosen := 0
	firstOrig, cachedOrig, cachedThumb := -1, -1, -1
	for idx, st := range states {
		if st.candidate.IsOriginal {
			if firstOrig < 0 {
				firstOrig = idx
			}
			if st.cached && cachedOrig < 0 {
				cachedOrig = idx
			}
		} else if st.cached && cachedThumb < 0 {
			cachedThumb = idx
		}
	}
	switch {
	case cachedOrig >= 0:
		chosen = cachedOrig
	case cachedThumb >= 0:
		chosen = cachedThumb
	case firstOrig >= 0:
		chosen = firstOrig
	}
	picked := states[chosen]
	img := image{URL: picked.candidate.URL, LocalPath: picked.candidate.LocalPath, IsOriginal: picked.candidate.IsOriginal, Cached: picked.cached}
	if picked.cached {
		img.FileSize = picked.size
	}
	return img
}

func (p *projector) imageInfoForRow(cid string, mid int64, ct int64, content, rowExt map[string]any, attRaw, ownText string) *imageInfo {
	b, refs := p.collectRowImages(cid, mid, ct, content, rowExt, attRaw)
	visited := map[string]bool{cid + "/" + strconv.FormatInt(mid, 10): true}
	p.traceImageRefs(b, refs, cid, 0, visited)
	groups := b.result()
	if len(groups) == 0 {
		if ct == CTImage || strings.Contains(ownText, "[图片]") {
			return &imageInfo{Images: []image{}}
		}
		return nil
	}
	info := &imageInfo{Images: make([]image, 0, len(groups))}
	for _, group := range groups {
		if len(group) == 0 {
			info.Images = append(info.Images, image{})
			continue
		}
		cands := make([]storedCandidate, 0, len(group))
		for _, c := range group {
			cands = append(cands, storedCandidate{URL: c.URL, LocalPath: c.LocalPath, IsOriginal: c.IsOriginal})
		}
		img := selectImageCandidate(cands)
		img.candidates = cands
		info.Images = append(info.Images, img)
	}
	first := info.Images[0]
	info.FileSize, info.URL, info.Cached, info.LocalPath, info.IsOriginal = first.FileSize, first.URL, first.Cached, first.LocalPath, first.IsOriginal
	return info
}

func (p *projector) projectRow(row map[string]any) *projectedMessage {
	mid := rowInt(row, "mid")
	cid := rowStr(row, "cid")
	sender := rowInt(row, "senderId")
	created := rowInt(row, "createdAt")
	ct := rowInt(row, "contentType")
	contentRaw := rowRaw(row, "content")
	attRaw := rowRaw(row, "attachments")
	extRaw := rowRaw(row, "extension")
	atRaw := rowRaw(row, "atIds")
	creator := rowInt(row, "creatorType")
	recall := rowInt(row, "recallStatus")

	content := jsonObject(contentRaw)
	rowExt := jsonObject(extRaw)

	text, card := contentText(ct, content, rowExt, attRaw)
	mentionText := text
	if ct == CTRichText {
		mentionText = richTextMentionText(content)
		text = p.richTextText(cid, content, text, nil)
	}
	ownText := text
	var q *quote
	if ct == CTQuote {
		q = p.resolveQuote(ct, cid, rowExt)
		if q != nil {
			text = quoteLine(q) + "\n" + text
		}
	}
	rx := parseReactions(rowExt)
	if line := reactionsLine(rx); line != "" {
		if text != "" {
			text += "\n" + line
		} else {
			text = line
		}
	}
	actionURL := ""
	if ct == 1201 {
		actionURL = interactiveActionURL(content)
	}
	m := &projectedMessage{
		CID: cid, MID: mid, SenderID: sender, SenderName: cleanText(p.userName(cid, sender)),
		CreatedAt: created, CreatedAtStr: formatMS(created), ContentType: ct,
		Text: cleanText(text), OwnText: cleanText(ownText), AtIDs: map[string]string{},
		Card: card, Quote: q, Reactions: rx,
		Media: parseMedia(ct, content, attRaw), Contact: parseContact(ct, content), Ding: parseDing(ct, content),
		ActionURL: actionURL, MyReaction: reactedByMe(rowExt, p.uid),
		BlurredPath: sqlitex.Str(content["blurredPath"]),
		IsBotSender: p.botIDs[sender],
		IsRecalled:  recall != 0,
	}
	if c := p.convByID[cid]; c != nil {
		m.IsBotConv = c.IsBot
	}
	m.ContentTypeName = typeName(ct, content, rowExt, attRaw)
	if ct == CTWorkCard && card == nil {
		m.ContentTypeName = "语音"
	}
	m.IsMine = p.uid != 0 && sender == p.uid

	if atRaw != "" {
		var at map[string]any
		if json.Unmarshal([]byte(atRaw), &at) == nil {
			me := strconv.FormatInt(p.uid, 10)
			for k, v := range at {
				name := sqlitex.Str(v)
				m.AtIDs[k] = name
				if k == me {
					m.MentionsMe = true
				}
				if name == "所有人" || name == "all" || k == "-1" {
					m.MentionsAll = true
				}
			}
		}
	}
	if strings.Contains(mentionText, "@所有人") {
		m.MentionsAll = true
	}

	m.Attachments = parseAttachments(attRaw, content, rowExt)
	skipMarkdownSearch := ct == CTRichText && sqlitex.Int(firstAttachmentExt(content)["md_original_mid"]) != 0
	m.SearchText = strings.ToLower(buildSearchText(content, rowExt, attRaw, m.Text, card, skipMarkdownSearch))
	if ct == CTQuote {
		_, qcid, qmid := p.quoteSource(cid, rowExt)
		m.QuoteCID, m.QuoteMID = qcid, qmid
	}
	m.ThreadParentID = firstNonEmpty(sqlitex.Str(rowExt["threadParentId"]), sqlitex.Str(content["threadParentId"]))
	if creator == 2 || ct == 102 || ct == 104 || ct == 1202 {
		m.IsSystem = true
		m.IsMine = false
		m.MentionsMe = false
	}
	m.ContentKind = contentKind(ct, m.IsSystem)
	m.ImageInfo = p.imageInfoForRow(cid, mid, ct, content, rowExt, attRaw, m.OwnText)
	imageURLs := map[string]bool{}
	if m.ImageInfo != nil {
		for _, img := range m.ImageInfo.Images {
			if img.URL != "" {
				imageURLs[img.URL] = true
			}
			for _, candidate := range img.candidates {
				if candidate.URL != "" {
					imageURLs[candidate.URL] = true
				}
			}
		}
	}
	addLink := func(l linkRow) {
		if l.URL != "" && !imageURLs[l.URL] {
			m.Links = append(m.Links, l)
		}
	}
	if card != nil && card.URL != "" {
		addLink(linkRow{Kind: "card", Title: card.Title, URL: card.URL})
	}
	if actionURL != "" {
		title := ""
		if card != nil {
			title = card.Title
		}
		addLink(linkRow{Kind: "action", Title: title, URL: actionURL})
	}
	for _, a := range m.Attachments {
		if a.URL != "" {
			addLink(linkRow{Kind: "attachment", Title: a.Description, URL: a.URL, Filename: a.Filename})
		}
	}
	if m.Media != nil && m.Media.URL != "" {
		addLink(linkRow{Kind: "media", URL: m.Media.URL})
	}
	return m
}

func createPrivate(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func marshalNullable(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Ptr && rv.IsNil() {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return string(b)
}

func nullableText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func storedAttachments(m *projectedMessage) any {
	var list []storedAttachment
	for _, a := range m.Attachments {
		sa := storedAttachment{
			Type: a.Type, URL: a.URL, Size: a.Size, Filename: a.Filename,
			FileSize: a.FileSize, FileType: a.FileType, LocalAvailable: a.LocalAvailable,
			LocalPath: a.LocalPath, Markdown: a.Markdown, Description: a.Description,
		}
		for _, p := range a.candidates {
			sa.Candidates = append(sa.Candidates, storedCandidate{LocalPath: p})
		}
		list = append(list, sa)
	}
	if m.ImageInfo != nil {
		if len(m.ImageInfo.Images) == 0 {
			list = append(list, storedAttachment{Kind: "image_info"})
		}
		for _, img := range m.ImageInfo.Images {
			sa := storedAttachment{
				Kind: "image", URL: img.URL, FileSize: img.FileSize,
				Cached: img.Cached, LocalPath: img.LocalPath, IsOriginal: img.IsOriginal,
			}
			sa.Candidates = append(sa.Candidates, img.candidates...)
			list = append(list, sa)
		}
	}
	if len(list) == 0 {
		return nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return nil
	}
	return string(b)
}

func Build(rawPath, outPath, uid, sourceDir, fingerprint string) (*BuildResult, error) {
	raw, err := sqlitex.Open(rawPath, "mode=ro")
	if err != nil {
		return nil, err
	}
	defer raw.Close()

	p := &projector{
		raw:        raw,
		myUID:      uid,
		quoteCache: map[string]*qHit{},
	}
	p.uid, _ = strconv.ParseInt(uid, 10, 64)
	if err := p.loadUsers(); err != nil {
		return nil, err
	}
	if err := p.loadSeats(); err != nil {
		return nil, err
	}
	if err := p.loadConversations(); err != nil {
		return nil, fmt.Errorf("无法读取会话表")
	}
	tables, err := p.loadMessageTables()
	if err != nil {
		return nil, fmt.Errorf("无法读取消息表")
	}
	p.rawMsgTables = tables
	p.buildCIDTable(tables)
	p.loadImageInfo()

	cleanup := true
	defer func() {
		if cleanup {
			removeDBFiles(outPath)
		}
	}()

	if err := createPrivate(outPath); err != nil {
		return nil, err
	}
	db, err := sqlitex.Open(outPath, "")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=MEMORY`); err != nil {
		db.Close()
		return nil, err
	}
	for _, stmt := range schemaStatements {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			return nil, err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		return nil, err
	}
	rollback := func() {
		tx.Rollback()
		db.Close()
	}
	if err := p.writeUsers(tx); err != nil {
		rollback()
		return nil, err
	}
	if err := p.writeConversations(tx); err != nil {
		rollback()
		return nil, err
	}
	groupMembers := map[string]*groupMember{}
	addMember := func(cid string, uid int64, nick, role string, owner bool) *groupMember {
		if uid == 0 {
			return nil
		}
		key := cid + "\x00" + strconv.FormatInt(uid, 10)
		gm := groupMembers[key]
		if gm == nil {
			gm = &groupMember{CID: cid, UID: uid}
			groupMembers[key] = gm
		}
		if gm.GroupNick != "" {
			nick = gm.GroupNick
		}
		if gm.Role != "" {
			role = gm.Role
		}
		gm.GroupNick = nick
		gm.Role = role
		gm.IsOwner = gm.IsOwner || owner
		return gm
	}
	for i := range p.convs {
		c := &p.convs[i]
		if c.Type != "group" {
			continue
		}
		for uid, s := range p.seats[c.CID] {
			addMember(c.CID, uid, s.nick, s.role, uid == c.OwnerID)
		}
		addMember(c.CID, c.OwnerID, "", "", true)
	}

	latestAll := int64(0)
	msgCount := 0
	stmtMsg, err := tx.Prepare(`INSERT INTO messages (
		cid, mid, sender_id, sender_name, created_at, created_at_str, content_type, content_type_name,
		content_kind, text, own_text, search_text, is_mine, is_bot_sender, is_bot_conv, is_system,
		is_recalled, mentions_me, mentions_all, my_reaction, quote_cid, quote_mid, thread_parent_id,
		action_url, blurred_path, card_json, attachments_json, quote_json, reactions_json, media_json,
		contact_json, ding_json, at_ids_json
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		rollback()
		return nil, err
	}
	defer stmtMsg.Close()
	stmtMention, err := tx.Prepare(`INSERT OR IGNORE INTO message_mentions (cid, mid, uid, name) VALUES (?,?,?,?)`)
	if err != nil {
		rollback()
		return nil, err
	}
	defer stmtMention.Close()
	stmtLink, err := tx.Prepare(`INSERT INTO message_links (cid, mid, created_at, kind, title, url, filename) VALUES (?,?,?,?,?,?,?)`)
	if err != nil {
		rollback()
		return nil, err
	}
	defer stmtLink.Close()

	for _, table := range p.rawMsgTables {
		rows, err := p.raw.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			rollback()
			return nil, err
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			rollback()
			return nil, err
		}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				rollback()
				return nil, err
			}
			row := make(map[string]any, len(cols))
			for i, c := range cols {
				row[strings.ToLower(c)] = vals[i]
			}
			m := p.projectRow(row)
			if !m.IsRecalled && m.CreatedAt > latestAll {
				latestAll = m.CreatedAt
			}
			if _, err := stmtMsg.Exec(
				m.CID, m.MID, m.SenderID, m.SenderName, m.CreatedAt, m.CreatedAtStr,
				m.ContentType, m.ContentTypeName, m.ContentKind, m.Text, m.OwnText, m.SearchText,
				boolInt(m.IsMine), boolInt(m.IsBotSender), boolInt(m.IsBotConv), boolInt(m.IsSystem),
				boolInt(m.IsRecalled), boolInt(m.MentionsMe), boolInt(m.MentionsAll), boolInt(m.MyReaction),
				nullableText(m.QuoteCID), quoteMidValue(m), nullableText(m.ThreadParentID),
				nullableText(m.ActionURL), nullableText(m.BlurredPath),
				marshalNullable(m.Card), storedAttachments(m), marshalNullable(m.Quote), marshalNullable(m.Reactions),
				marshalNullable(m.Media), marshalNullable(m.Contact), marshalNullable(m.Ding), marshalNullable(m.AtIDs),
			); err != nil {
				rows.Close()
				rollback()
				return nil, err
			}
			msgCount++
			keys := make([]string, 0, len(m.AtIDs))
			for k := range m.AtIDs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if _, err := stmtMention.Exec(m.CID, m.MID, k, nullableText(m.AtIDs[k])); err != nil {
					rows.Close()
					rollback()
					return nil, err
				}
			}
			for _, ln := range m.Links {
				if _, err := stmtLink.Exec(m.CID, m.MID, m.CreatedAt, ln.Kind, nullableText(ln.Title), nullableText(ln.URL), nullableText(ln.Filename)); err != nil {
					rows.Close()
					rollback()
					return nil, err
				}
			}
			if !m.IsRecalled && !m.IsSystem {
				if c := p.convByID[m.CID]; c != nil && c.Type == "group" && m.SenderID != 0 {
					key := m.CID + "\x00" + strconv.FormatInt(m.SenderID, 10)
					if gm := groupMembers[key]; gm != nil {
						gm.MessageCount++
						if m.CreatedAt > gm.LastMessageAt {
							gm.LastMessageAt = m.CreatedAt
						}
					}
				}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			rollback()
			return nil, err
		}
		rows.Close()
	}

	stmtGM, err := tx.Prepare(`INSERT INTO group_members
		(cid, uid, group_nick, role, is_owner, message_count, last_message_at)
		VALUES (?,?,?,?,?,?,?)`)
	if err != nil {
		rollback()
		return nil, err
	}
	defer stmtGM.Close()
	keys := make([]string, 0, len(groupMembers))
	for k := range groupMembers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		gm := groupMembers[k]
		if _, err := stmtGM.Exec(gm.CID, gm.UID, nullableText(gm.GroupNick), nullableText(gm.Role),
			boolInt(gm.IsOwner), gm.MessageCount, gm.LastMessageAt); err != nil {
			rollback()
			return nil, err
		}
	}

	syncedAt := time.Now().UnixMilli()
	meta := map[string]string{
		MetaSchemaVersion:     SchemaVersion,
		MetaProjectionVersion: ProjectionVersion,
		MetaUID:               uid,
		MetaSourceFingerprint: fingerprint,
		MetaSourceDir:         sourceDir,
		MetaSyncedAtMS:        strconv.FormatInt(syncedAt, 10),
		MetaLatestMessageMS:   strconv.FormatInt(latestAll, 10),
	}
	for k, v := range meta {
		if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, k, v); err != nil {
			rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		db.Close()
		return nil, err
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	if err := os.Chmod(outPath, 0o600); err != nil {
		return nil, err
	}
	if err := verifySnapshot(outPath, msgCount); err != nil {
		return nil, err
	}
	convCount := 0
	for i := range p.convs {
		if !p.convs[i].IsArchived {
			convCount++
		}
	}
	cleanup = false
	return &BuildResult{
		Conversations:   convCount,
		Users:           len(p.users),
		LatestMessageMS: latestAll,
		SyncedAtMS:      syncedAt,
	}, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func quoteMidValue(m *projectedMessage) any {
	if m.QuoteMID == 0 {
		return nil
	}
	return m.QuoteMID
}

func removeDBFiles(path string) {
	for _, s := range []string{"", "-wal", "-shm", "-journal"} {
		os.Remove(path + s)
	}
}

func verifySnapshot(path string, expectedMessages int) error {
	db, err := sqlitex.Open(path, "mode=ro&immutable=1")
	if err != nil {
		return fmt.Errorf("无法读取生成的快照")
	}
	defer db.Close()
	var check string
	if err := db.QueryRow(`PRAGMA quick_check(1)`).Scan(&check); err != nil {
		return fmt.Errorf("快照完整性校验失败")
	}
	if check != "ok" {
		return fmt.Errorf("快照完整性校验失败：%s", check)
	}
	meta := map[string]string{}
	rows, err := db.Query(`SELECT key, value FROM meta`)
	if err != nil {
		return ErrLegacySnapshot
	}
	for rows.Next() {
		var k, v sql.NullString
		if rows.Scan(&k, &v) != nil {
			rows.Close()
			return errors.New("快照元数据读取失败")
		}
		meta[k.String] = v.String
	}
	rows.Close()
	if err := ValidateMeta(meta); err != nil {
		return err
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM messages`).Scan(&n); err != nil {
		return errors.New("快照消息表损坏")
	}
	if n != expectedMessages {
		return errors.New("快照消息计数不一致")
	}
	return nil
}

func (p *projector) writeUsers(tx *sql.Tx) error {
	stmt, err := tx.Prepare(`INSERT INTO users
		(uid, name, real_name, nick, pinyin, alias, aliases_json, is_bot, single_cid, search_text)
		VALUES (?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	uids := make([]int64, 0, len(p.users))
	for uid := range p.users {
		uids = append(uids, uid)
	}
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	for _, uid := range uids {
		u := p.users[uid]
		aliases := u.Aliases
		if aliases == nil {
			aliases = []string{}
		}
		aliasesJSON, _ := json.Marshal(aliases)
		fields := append(u.matchFields(), strconv.FormatInt(uid, 10))
		search := strings.ToLower(strings.Join(fields, " "))
		if _, err := stmt.Exec(uid, u.Name(), nullableText(u.RealName), nullableText(u.Nick),
			nullableText(u.Pinyin), nullableText(u.Alias), string(aliasesJSON), boolInt(u.IsBot),
			nullableText(p.singleByUID[uid]), search); err != nil {
			return err
		}
	}
	return nil
}

func (p *projector) writeConversations(tx *sql.Tx) error {
	stmt, err := tx.Prepare(`INSERT INTO conversations
		(cid, kind, type, title, member_count, unread_count, is_top, top_order, is_project,
		 is_bot, is_archived, is_notification, owner_id, other_uid, create_at, last_modify, search_text)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i := range p.convs {
		c := &p.convs[i]
		if _, err := stmt.Exec(c.CID, c.Kind, c.Type, c.Title, c.MemberCount, c.UnreadCount,
			boolInt(c.IsTop), c.TopOrder, boolInt(c.IsProject), boolInt(c.IsBot), boolInt(c.IsArchived),
			boolInt(c.IsNotification), c.OwnerID, nullableText(c.OtherUID), c.CreateAt, c.LastModify, c.SearchText); err != nil {
			return err
		}
	}
	return nil
}
