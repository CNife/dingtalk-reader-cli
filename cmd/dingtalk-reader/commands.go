package main

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/CNife/dingtalk-reader-cli/internal/reader"
	"github.com/CNife/dingtalk-reader-cli/internal/vault"
	"github.com/spf13/pflag"
	"github.com/toon-format/toon-go"
)

var messageOptionalFields = []string{
	"sender_id", "content_type", "created_at", "quote", "card",
	"attachments", "images", "reactions", "at_ids", "flags",
}

var messageAllFields = []string{
	"mid", "cid", "conv", "at", "sender", "text",
	"sender_id", "content_type", "created_at", "quote", "card",
	"attachments", "images", "reactions", "at_ids", "flags",
}

var messageDetailBaseFields = []string{"mid", "cid", "conv", "at", "sender", "text", "flags"}

var messageDetailOptionalFields = []string{
	"sender_id", "content_type", "created_at", "quote", "card",
	"attachments", "images", "reactions", "media", "contact", "ding", "at_ids",
}

type querySession struct {
	a    *app
	v    *vault.Vault
	r    *reader.Reader
	snap *vault.Snapshot
}

var errSnapshotUIDMismatch = errors.New("指定的 UID 与现有快照不一致")

func acquireSnapshotReader(v *vault.Vault) (*vault.Snapshot, *reader.Reader, error) {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		snap, err := v.CurrentSnapshot()
		if err != nil {
			lastErr = err
			continue
		}
		if explicit := v.ExplicitUID(); explicit != "" && explicit != snap.UID {
			return nil, nil, errSnapshotUIDMismatch
		}
		r, err := reader.Open(snap.Path, snap.UID)
		if err == nil {
			return snap, r, nil
		}
		lastErr = err
	}
	return nil, nil, lastErr
}

func (a *app) openSnapshotReader(v *vault.Vault) (*vault.Snapshot, *reader.Reader, int, bool) {
	snap, r, err := acquireSnapshotReader(v)
	if err == nil {
		return snap, r, 0, false
	}
	if errors.Is(err, errSnapshotUIDMismatch) {
		return nil, nil, emitError(codeUIDMismatch, "指定的 UID 与现有快照不一致，请先运行 sync", []string{a.cmd("sync")}), true
	}
	if os.IsNotExist(err) {
		return nil, nil, a.noSnapshotError(), true
	}
	return nil, nil, a.runtimeError(err, []string{a.cmd("status"), a.cmd("sync")}), true
}

func (a *app) noSnapshotError() int {
	return emitError(codeNoSnapshot, "尚未同步：请先运行 dingtalk-reader sync", []string{a.cmd("sync")})
}

func (a *app) openSnapshotSession(v *vault.Vault) (*querySession, int, bool, bool) {
	snap, r, code, done := a.openSnapshotReader(v)
	if done {
		return nil, code, true, false
	}
	return &querySession{a: a, v: v, r: r, snap: snap}, 0, false, false
}

func (a *app) syncAndOpenSession() (*querySession, int, bool, bool) {
	w, err := openVaultMode(a.g, false)
	if err != nil {
		return nil, a.runtimeError(err, []string{a.cmd("--help")}), true, false
	}
	if _, err := w.Sync(false); err != nil {
		return nil, a.syncError(err), true, false
	}
	return a.openSnapshotSession(w)
}

func (a *app) prepareSession() (*querySession, int, bool, bool) {
	v, err := openVaultMode(a.g, true)
	if err != nil {
		return nil, a.runtimeError(err, []string{a.cmd("--help")}), true, false
	}
	if a.g.noSync {
		return a.openSnapshotSession(v)
	}
	snap, err := v.CurrentSnapshot()
	if err == nil {
		need := v.ExplicitUID() != "" && v.ExplicitUID() != snap.UID
		if !need {
			if changed, observed := v.SyncNeeded(snap); observed && changed {
				need = true
			}
		}
		if need {
			return a.syncAndOpenSession()
		}
		return a.openSnapshotSession(v)
	}
	if !os.IsNotExist(err) {
		return nil, a.runtimeError(err, []string{a.cmd("status"), a.cmd("sync")}), true, false
	}
	if !v.SourceReady() {
		return nil, 0, false, true
	}
	return a.syncAndOpenSession()
}

func (a *app) openSession() (*querySession, int, bool) {
	s, code, done, missing := a.prepareSession()
	if missing {
		return nil, a.noSnapshotError(), true
	}
	return s, code, done
}

func (a *app) openSessionReadOnly() (*querySession, int, bool) {
	v, err := openVaultMode(a.g, true)
	if err != nil {
		return nil, a.runtimeError(err, []string{a.cmd("--help")}), true
	}
	s, code, done, _ := a.openSnapshotSession(v)
	if done {
		return nil, code, true
	}
	return s, 0, false
}

func (a *app) syncError(err error) int {
	help := []string{a.cmd("sync --force")}
	switch {
	case errors.Is(err, vault.ErrBusy):
		return emitError(codeSyncBusy, "另一个同步正在进行，请稍后重试", help)
	case errors.Is(err, vault.ErrDecrypt):
		return emitError(codeDecryptError, messageOf(err), help)
	default:
		return emitError(codeRuntimeError, messageOf(err), help)
	}
}

func commandSync(args []string) int {
	a := currentApp
	force := false
	fs, positionals, code, done := parseCommand("sync", syncUsage, args, func(fs *pflag.FlagSet) {
		fs.BoolVar(&force, "force", false, "")
	})
	if done {
		return code
	}
	if len(positionals) > 0 {
		return emitError(codeValidation, "sync 不接受位置参数", subErrorHelp("sync", fs))
	}
	v, err := openVaultMode(a.g, false)
	if err != nil {
		return a.runtimeError(err, []string{a.cmd("--help")})
	}
	res, err := v.Sync(force)
	if err != nil {
		return a.syncError(err)
	}
	status := "synced"
	if res.Skipped {
		status = "unchanged"
	}
	o := obj(
		field("status", status),
		field("skipped", res.Skipped),
		field("duration_ms", res.DurationMS),
		field("wal_frames", res.WALFrames),
		field("latest_message_at", res.LatestMessageAt),
		field("conversations", res.Conversations),
		field("users", res.Users),
		field("help", []string{a.cmd("unread"), a.cmd("status")}),
	)
	return emitTOON(o)
}

func commandStatus(args []string) int {
	a := currentApp
	fieldsRaw := ""
	fs, positionals, code, done := parseCommand("status", statusUsage, args, func(fs *pflag.FlagSet) {
		fs.StringVar(&fieldsRaw, "fields", "", "")
	})
	if done {
		return code
	}
	if len(positionals) > 0 {
		return emitError(codeValidation, "status 不接受位置参数", subErrorHelp("status", fs))
	}
	base := []string{"snapshot", "uid", "synced_at", "latest_message_at", "conversations", "unread_conversations", "unread_messages", "users", "messages"}
	optional := []string{"synced_at_ms", "latest_message_time"}
	legal := append(append([]string{}, base...), optional...)
	sel, all, err := parseFieldSet(fieldsRaw, legal)
	if err != nil {
		return emitError(codeValidation, err.Error(), subErrorHelp("status", fs))
	}
	cols := append([]string{}, base...)
	for _, f := range optional {
		if all || sel[f] {
			cols = appendUniqueStr(cols, f)
		}
	}

	s, code, done := a.openSessionReadOnly()
	if done {
		return code
	}
	defer s.r.Close()

	st := s.r.Stats()
	unreadConvs, unreadMsgs := s.r.UnreadSummary()
	synced := s.v.SnapshotSyncedAt(s.snap)
	values := map[string]any{
		"snapshot":             s.snap.Path,
		"uid":                  s.snap.UID,
		"synced_at":            formatMS(synced),
		"latest_message_at":    st.LatestMessageAt,
		"conversations":        st.Conversations,
		"unread_conversations": unreadConvs,
		"unread_messages":      unreadMsgs,
		"users":                st.Users,
		"messages":             st.Messages,
		"synced_at_ms":         synced,
		"latest_message_time":  st.LatestMessageTime,
	}
	fields := make([]toon.Field, 0, len(cols)+2)
	for _, col := range cols {
		fields = append(fields, field(col, values[col]))
	}
	return emitTOON(toon.Object{Fields: fields})
}

func conversationValue(c reader.Conversation, col string, full bool) (any, bool) {
	truncated := false
	switch col {
	case "cid":
		return c.CID, false
	case "kind":
		return conversationKind(c), false
	case "title":
		return c.Title, false
	case "unread":
		return c.UnreadCount, false
	case "last_at":
		return c.LastModifyAt, false
	case "member_count":
		return c.MemberCount, false
	case "is_top":
		return c.IsTop, false
	case "is_archived":
		return c.IsArchived, false
	case "owner_id":
		return c.OwnerID, false
	case "other_uid":
		return c.OtherUID, false
	case "create_at":
		return formatMS(c.CreateAt), false
	case "last_modify":
		return formatMS(c.LastModify), false
	case "awaiting_sender":
		if c.Awaiting == nil {
			return "", false
		}
		return c.Awaiting.LastSender, false
	case "awaiting_at":
		if c.Awaiting == nil {
			return "", false
		}
		return c.Awaiting.LastAt, false
	case "awaiting_text":
		if c.Awaiting == nil {
			return "", false
		}
		text := c.Awaiting.LastText
		if !full {
			text, truncated = truncateRunes(text, listTextLimit)
		}
		return text, truncated
	}
	return "", false
}

type conversationFilter struct {
	keyword, typ                    string
	projectOnly, noBots, unreadOnly bool
	awaiting                        bool
	awaitingSince                   string
	awaitingSinceSet, noTop         bool
	activeSince                     string
	includeArchived                 bool
	fields                          string
}

func (a *app) conversationsCommand(f conversationFilter, limit, offset int, full bool) string {
	parts := []string{"conversations"}
	if f.keyword != "" {
		parts = append(parts, "--keyword", shellQuote(f.keyword))
	}
	if f.typ != "" {
		parts = append(parts, "--type", shellQuote(f.typ))
	}
	if f.projectOnly {
		parts = append(parts, "--project-only")
	}
	if f.noBots {
		parts = append(parts, "--no-bots")
	}
	if f.unreadOnly {
		parts = append(parts, "--unread-only")
	}
	if f.awaiting {
		parts = append(parts, "--awaiting-reply")
	}
	if f.awaitingSinceSet {
		parts = append(parts, "--awaiting-since", shellQuote(f.awaitingSince))
	}
	if f.noTop {
		parts = append(parts, "--no-top")
	}
	if f.activeSince != "" {
		parts = append(parts, "--active-since", shellQuote(f.activeSince))
	}
	if f.includeArchived {
		parts = append(parts, "--include-archived")
	}
	if f.fields != "" {
		parts = append(parts, "--fields", shellQuote(f.fields))
	}
	if full {
		parts = append(parts, "--full")
	}
	parts = append(parts, "--limit", strconv.Itoa(limit), "--offset", strconv.Itoa(offset))
	return a.cmd(strings.Join(parts, " "))
}

type messageFilter struct {
	cid, date, from, to, sender                  string
	mentionsMe, mentionsAll, noBots, groupByConv bool
	includeRecalled                              bool
	fields                                       string
	contentTypes                                 string
	around                                       int64
	context                                      int
}

func (a *app) messagesCommand(f messageFilter, limit, offset int, full bool) string {
	parts := []string{"messages"}
	if f.cid != "" {
		parts = append(parts, shellQuote(f.cid))
	}
	if f.around != 0 {
		parts = append(parts, "--around", strconv.FormatInt(f.around, 10))
		parts = append(parts, "--context", strconv.Itoa(f.context))
	}
	if f.date != "" {
		parts = append(parts, "--date", shellQuote(f.date))
	}
	if f.from != "" {
		parts = append(parts, "--from", shellQuote(f.from))
	}
	if f.to != "" {
		parts = append(parts, "--to", shellQuote(f.to))
	}
	if f.sender != "" {
		parts = append(parts, "--sender", shellQuote(f.sender))
	}
	if f.mentionsMe {
		parts = append(parts, "--mentions-me")
	}
	if f.mentionsAll {
		parts = append(parts, "--mentions-all")
	}
	if f.noBots {
		parts = append(parts, "--no-bots")
	}
	if f.groupByConv {
		parts = append(parts, "--group-by-conv")
	}
	if f.includeRecalled {
		parts = append(parts, "--include-recalled")
	}
	if f.contentTypes != "" {
		parts = append(parts, "--content-type", shellQuote(f.contentTypes))
	}
	if f.fields != "" {
		parts = append(parts, "--fields", shellQuote(f.fields))
	}
	if full {
		parts = append(parts, "--full")
	}
	if f.around == 0 {
		parts = append(parts, "--limit", strconv.Itoa(limit), "--offset", strconv.Itoa(offset))
	}
	return a.cmd(strings.Join(parts, " "))
}

type searchFilter struct {
	cid, typ, from, to, sender          string
	noBots, mentionsMe, includeRecalled bool
	terms                               []string
	fields                              string
	snippetChars                        int
	contentTypes                        string
	searchContext                       int
	any                                 bool
}

func (a *app) searchCommand(f searchFilter, limit, offset int, full bool) string {
	parts := []string{"search"}
	if len(f.terms) == 0 {
		parts = append(parts, `"<关键词>"`)
	} else {
		for _, term := range f.terms {
			parts = append(parts, shellQuote(term))
		}
	}
	if f.cid != "" {
		parts = append(parts, "--cid", shellQuote(f.cid))
	}
	if f.typ != "" {
		parts = append(parts, "--type", shellQuote(f.typ))
	}
	if f.contentTypes != "" {
		parts = append(parts, "--content-type", shellQuote(f.contentTypes))
	}
	if f.noBots {
		parts = append(parts, "--no-bots")
	}
	if f.from != "" {
		parts = append(parts, "--from", shellQuote(f.from))
	}
	if f.to != "" {
		parts = append(parts, "--to", shellQuote(f.to))
	}
	if f.sender != "" {
		parts = append(parts, "--sender", shellQuote(f.sender))
	}
	if f.mentionsMe {
		parts = append(parts, "--mentions-me")
	}
	if f.includeRecalled {
		parts = append(parts, "--include-recalled")
	}
	if f.fields != "" {
		parts = append(parts, "--fields", shellQuote(f.fields))
	}
	if full {
		parts = append(parts, "--full")
	}
	if f.snippetChars > 0 && f.snippetChars != listTextLimit {
		parts = append(parts, "--snippet-chars", strconv.Itoa(f.snippetChars))
	}
	if f.searchContext > 0 {
		parts = append(parts, "--context", strconv.Itoa(f.searchContext))
	}
	if f.any {
		parts = append(parts, "--any")
	}
	parts = append(parts, "--limit", strconv.Itoa(limit), "--offset", strconv.Itoa(offset))
	return a.cmd(strings.Join(parts, " "))
}

func (a *app) unreadFullCommand(maxMessages int, noBots bool) string {
	parts := []string{"unread", "--full", "--max-messages", strconv.Itoa(maxMessages)}
	if noBots {
		parts = append(parts, "--no-bots")
	}
	return a.cmd(strings.Join(parts, " "))
}

func conversationEmptyMessage(keyword, typ string, projectOnly, noBots, unreadOnly, awaiting bool, awaitingSince string, awaitingSinceSet, noTop bool, activeSince string, includeArchived bool, offset int) string {
	var filters []string
	if keyword != "" {
		filters = append(filters, "keyword="+keyword)
	}
	if typ != "" {
		filters = append(filters, "type="+typ)
	}
	if projectOnly {
		filters = append(filters, "project-only")
	}
	if noBots {
		filters = append(filters, "no-bots")
	}
	if unreadOnly {
		filters = append(filters, "unread-only")
	}
	if awaiting {
		filters = append(filters, "awaiting-reply")
	}
	if awaitingSinceSet {
		filters = append(filters, "awaiting-since="+awaitingSince)
	}
	if noTop {
		filters = append(filters, "no-top")
	}
	if activeSince != "" {
		filters = append(filters, "active-since="+activeSince)
	}
	if includeArchived {
		filters = append(filters, "include-archived")
	}
	if offset > 0 {
		filters = append(filters, fmt.Sprintf("offset=%d", offset))
	}
	msg := "0 个匹配会话"
	if len(filters) > 0 {
		msg += " (" + strings.Join(filters, ", ") + ")"
	}
	return msg
}

func commandConversations(args []string) int {
	a := currentApp
	var keyword, typ, awaitingSince, activeSince, fieldsRaw string
	var projectOnly, noBots, unreadOnly, awaiting, noTop, includeArchived, full bool
	limit, offset := 50, 0
	fs, positionals, code, done := parseCommand("conversations", conversationsUsage, args, func(fs *pflag.FlagSet) {
		fs.StringVar(&keyword, "keyword", "", "")
		fs.StringVar(&typ, "type", "", "")
		fs.BoolVar(&projectOnly, "project-only", false, "")
		fs.BoolVar(&noBots, "no-bots", false, "")
		fs.BoolVar(&unreadOnly, "unread-only", false, "")
		fs.BoolVar(&awaiting, "awaiting-reply", false, "")
		fs.StringVar(&awaitingSince, "awaiting-since", "", "")
		fs.BoolVar(&noTop, "no-top", false, "")
		fs.StringVar(&activeSince, "active-since", "", "")
		fs.BoolVar(&includeArchived, "include-archived", false, "")
		fs.IntVar(&limit, "limit", 50, "")
		fs.IntVar(&offset, "offset", 0, "")
		fs.StringVar(&fieldsRaw, "fields", "", "")
		fs.BoolVar(&full, "full", false, "")
	})
	if done {
		return code
	}
	if len(positionals) > 1 {
		return emitError(codeValidation, "conversations 最多接受一个查询词", subErrorHelp("conversations", fs))
	}
	if len(positionals) == 1 {
		q := strings.TrimSpace(positionals[0])
		if fs.Changed("keyword") && keyword != q {
			return emitError(codeValidation, "--keyword 与位置参数 QUERY 冲突", subErrorHelp("conversations", fs))
		}
		if keyword == "" {
			keyword = q
		}
	}
	awaitingSinceSet := fs.Changed("awaiting-since")
	if awaitingSinceSet {
		if err := reader.ValidateAwaitingSince(awaitingSince); err != nil {
			return emitError(codeValidation, err.Error(), subErrorHelp("conversations", fs))
		}
	}
	if activeSince != "" {
		if err := reader.ValidateActiveSince(activeSince); err != nil {
			return emitError(codeValidation, err.Error(), subErrorHelp("conversations", fs))
		}
	}
	if typ != "" && typ != "single" && typ != "group" {
		return emitError(codeValidation, "--type 只能是 single 或 group", subErrorHelp("conversations", fs))
	}
	if limit < 0 || offset < 0 {
		return emitError(codeValidation, "--limit 和 --offset 不能为负数", subErrorHelp("conversations", fs))
	}
	base := []string{"cid", "kind", "title", "unread", "last_at"}
	optional := []string{"member_count", "is_top", "is_archived", "owner_id", "other_uid", "create_at", "last_modify", "awaiting_sender", "awaiting_at", "awaiting_text"}
	legal := append(append([]string{}, base...), optional...)
	sel, all, err := parseFieldSet(fieldsRaw, legal)
	if err != nil {
		return emitError(codeValidation, err.Error(), subErrorHelp("conversations", fs))
	}
	cols := append([]string{}, base...)
	if awaiting {
		cols = appendUniqueStr(cols, "awaiting_sender")
		cols = appendUniqueStr(cols, "awaiting_at")
		cols = appendUniqueStr(cols, "awaiting_text")
	}
	for _, f := range optional {
		if all || sel[f] {
			cols = appendUniqueStr(cols, f)
		}
	}

	s, code, done := a.openSession()
	if done {
		return code
	}
	defer s.r.Close()

	total, convs, err := s.r.Conversations(reader.ConvQuery{
		Keyword: keyword, Type: typ, UnreadOnly: unreadOnly, AwaitingReply: awaiting,
		AwaitingSince: awaitingSince, NoTop: noTop, NoBots: noBots, ProjectOnly: projectOnly,
		ActiveSince: activeSince, IncludeArchived: includeArchived, Limit: limit, Offset: offset,
	})
	if err != nil {
		return a.runtimeError(err, subErrorHelp("conversations", fs))
	}
	filter := conversationFilter{
		keyword: keyword, typ: typ, projectOnly: projectOnly, noBots: noBots,
		unreadOnly: unreadOnly, awaiting: awaiting, awaitingSince: awaitingSince,
		awaitingSinceSet: awaitingSinceSet, noTop: noTop, activeSince: activeSince,
		includeArchived: includeArchived, fields: fieldsRaw,
	}
	rows := make([]toon.Object, 0, len(convs))
	awaitingTruncated := false
	for _, c := range convs {
		fields := make([]toon.Field, 0, len(cols))
		for _, col := range cols {
			v, trunc := conversationValue(c, col, full)
			if trunc {
				awaitingTruncated = true
			}
			fields = append(fields, field(col, v))
		}
		rows = append(rows, toon.Object{Fields: fields})
	}
	o := obj(field("count", countValue(total, len(rows))))
	if total == 0 {
		o.Fields = append(o.Fields, field("conversations", conversationEmptyMessage(keyword, typ, projectOnly, noBots, unreadOnly, awaiting, awaitingSince, awaitingSinceSet, noTop, activeSince, includeArchived, offset)))
	} else if len(rows) == 0 {
		o.Fields = append(o.Fields, field("conversations", []toon.Object{}))
	} else {
		o.Fields = append(o.Fields, field("conversations", rows))
	}
	help := []string{}
	if awaitingTruncated {
		help = append(help, a.conversationsCommand(filter, limit, offset, true))
	}
	if len(rows) > 0 {
		next := offset + len(rows)
		if next < total {
			help = append(help, a.conversationsCommand(filter, limit, next, full))
		}
	}
	if total == 0 {
		help = append(help, a.cmd("conversations"))
	}
	if len(help) == 0 {
		help = append(help, a.cmd("messages <cid> --limit 20"))
	}
	o.Fields = append(o.Fields, field("help", help))
	return emitTOON(o)
}

func unreadFlags(u reader.UnreadConversation) string {
	var flags []string
	if u.MentionsMe {
		flags = append(flags, "@我")
	}
	if u.MentionsAll {
		flags = append(flags, "@所有人")
	}
	if u.IsBot {
		flags = append(flags, "机器人")
	}
	return strings.Join(flags, " ")
}

func commandUnread(args []string) int {
	a := currentApp
	maxMessages := 5
	noBots, full := false, false
	fs, positionals, code, done := parseCommand("unread", unreadUsage, args, func(fs *pflag.FlagSet) {
		fs.IntVar(&maxMessages, "max-messages", 5, "")
		fs.BoolVar(&noBots, "no-bots", false, "")
		fs.BoolVar(&full, "full", false, "")
	})
	if done {
		return code
	}
	if len(positionals) > 0 {
		return emitError(codeValidation, "unread 不接受位置参数", subErrorHelp("unread", fs))
	}
	if maxMessages < 0 {
		return emitError(codeValidation, "--max-messages 不能为负数", subErrorHelp("unread", fs))
	}
	s, code, done := a.openSession()
	if done {
		return code
	}
	defer s.r.Close()

	list, err := s.r.Unread(maxMessages, noBots)
	if err != nil {
		return a.runtimeError(err, subErrorHelp("unread", fs))
	}
	rows := make([]toon.Object, 0, len(list))
	truncated := false
	for _, u := range list {
		msgRows := make([]toon.Object, 0, len(u.Messages))
		for _, m := range u.Messages {
			text, t := messageText(m, full, listTextLimit)
			if t {
				truncated = true
			}
			msgRows = append(msgRows, obj(
				field("mid", m.ID),
				field("at", m.CreatedAtStr),
				field("sender", messageSender(m)),
				field("text", text),
			))
		}
		rows = append(rows, obj(
			field("cid", u.CID),
			field("kind", unreadKind(u)),
			field("title", u.Title),
			field("unread", u.Unread),
			field("flags", unreadFlags(u)),
			field("last_at", u.LastAt),
			field("messages", msgRows),
		))
	}
	o := obj(field("count", len(rows)))
	if len(rows) == 0 {
		msg := "0 个未读会话"
		if noBots {
			msg += " (no-bots)"
		}
		o.Fields = append(o.Fields, field("conversations", msg))
	} else {
		o.Fields = append(o.Fields, field("conversations", rows))
	}
	help := []string{}
	if truncated {
		help = append(help, a.unreadFullCommand(maxMessages, noBots))
	}
	if len(rows) == 0 {
		help = append(help, a.cmd("conversations --awaiting-reply"))
	}
	if len(help) == 0 {
		help = append(help, a.cmd("messages <cid> --limit 20"))
	}
	o.Fields = append(o.Fields, field("help", help))
	return emitTOON(o)
}

func contactGroupsText(groups []reader.ContactGroup) string {
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		parts = append(parts, g.Title+"("+g.CID+")")
	}
	return strings.Join(parts, ", ")
}

func contactEmptyMessage(queries []string, noBots bool) string {
	var filters []string
	if len(queries) > 0 {
		filters = append(filters, "query="+strings.Join(queries, ","))
	}
	if noBots {
		filters = append(filters, "no-bots")
	}
	msg := "0 个匹配联系人"
	if len(filters) > 0 {
		msg += " (" + strings.Join(filters, ", ") + ")"
	}
	return msg
}

func (a *app) contactsCommand(queries []string, noBots bool, fields string, limit, offset int) string {
	parts := []string{"contacts"}
	for _, q := range queries {
		parts = append(parts, shellQuote(q))
	}
	if noBots {
		parts = append(parts, "--no-bots")
	}
	if fields != "" {
		parts = append(parts, "--fields", shellQuote(fields))
	}
	parts = append(parts, "--limit", strconv.Itoa(limit), "--offset", strconv.Itoa(offset))
	return a.cmd(strings.Join(parts, " "))
}
func commandContacts(args []string) int {
	a := currentApp
	var fieldsRaw string
	noBots := false
	limit, offset := 50, 0
	fs, positionals, code, done := parseCommand("contacts", contactsUsage, args, func(fs *pflag.FlagSet) {
		fs.BoolVar(&noBots, "no-bots", false, "")
		fs.IntVar(&limit, "limit", 50, "")
		fs.IntVar(&offset, "offset", 0, "")
		fs.StringVar(&fieldsRaw, "fields", "", "")
	})
	if done {
		return code
	}
	if limit < 0 || offset < 0 {
		return emitError(codeValidation, "--limit 与 --offset 不能为负数", subErrorHelp("contacts", fs))
	}
	queries := make([]string, 0, len(positionals))
	for _, p := range positionals {
		if q := strings.TrimSpace(p); q != "" {
			queries = append(queries, q)
		}
	}
	base := []string{"uid", "name", "single_cid", "groups_count"}
	optional := []string{"groups", "alias", "aliases"}
	legal := append(append([]string{}, base...), optional...)
	sel, all, err := parseFieldSet(fieldsRaw, legal)
	if err != nil {
		return emitError(codeValidation, err.Error(), subErrorHelp("contacts", fs))
	}
	cols := append([]string{}, base...)
	for _, f := range optional {
		if all || sel[f] {
			cols = appendUniqueStr(cols, f)
		}
	}

	s, code, done := a.openSession()
	if done {
		return code
	}
	defer s.r.Close()

	var total int
	var list []reader.ContactItem
	if len(queries) <= 1 {
		query := ""
		if len(queries) == 1 {
			query = queries[0]
		}
		total, list = s.r.Contacts(query, noBots, limit, offset)
	} else {
		total, list = s.r.ContactsMulti(queries, noBots, limit, offset)
	}
	rows := make([]toon.Object, 0, len(list))
	for _, c := range list {
		fields := make([]toon.Field, 0, len(cols))
		for _, col := range cols {
			var v any
			switch col {
			case "uid":
				v = c.UID
			case "name":
				v = c.Name
			case "single_cid":
				v = c.SingleCID
			case "groups_count":
				v = len(c.Groups)
			case "groups":
				v = contactGroupsText(c.Groups)
			case "alias":
				v = c.Alias
			case "aliases":
				v = strings.Join(c.Aliases, ", ")
			}
			fields = append(fields, field(col, v))
		}
		rows = append(rows, toon.Object{Fields: fields})
	}
	o := obj(field("count", countValue(total, len(rows))))
	if total == 0 {
		o.Fields = append(o.Fields, field("contacts", contactEmptyMessage(queries, noBots)))
	} else if len(rows) == 0 {
		o.Fields = append(o.Fields, field("contacts", []toon.Object{}))
	} else {
		o.Fields = append(o.Fields, field("contacts", rows))
	}
	help := []string{}
	if next := offset + len(rows); len(rows) > 0 && next < total {
		help = append(help, a.contactsCommand(queries, noBots, fieldsRaw, limit, next))
	}
	if total == 0 {
		help = append(help, a.cmd("contacts --limit 200"))
	}
	if len(help) == 0 {
		help = append(help, a.cmd("messages <cid> --limit 20"))
	}
	o.Fields = append(o.Fields, field("help", help))
	return emitTOON(o)
}

func memberEmptyMessage(keyword string) string {
	msg := "0 个匹配成员"
	if keyword != "" {
		msg += " (keyword=" + keyword + ")"
	}
	return msg
}

func (a *app) membersCommand(cid, keyword, fields string, limit, offset int) string {
	parts := []string{"members", shellQuote(cid)}
	if keyword != "" {
		parts = append(parts, "--keyword", shellQuote(keyword))
	}
	if fields != "" {
		parts = append(parts, "--fields", shellQuote(fields))
	}
	parts = append(parts, "--limit", strconv.Itoa(limit), "--offset", strconv.Itoa(offset))
	return a.cmd(strings.Join(parts, " "))
}
func commandMembers(args []string) int {
	a := currentApp
	var keyword, fieldsRaw string
	limit, offset := 100, 0
	fs, positionals, code, done := parseCommand("members", membersUsage, args, func(fs *pflag.FlagSet) {
		fs.StringVar(&keyword, "keyword", "", "")
		fs.IntVar(&limit, "limit", 100, "")
		fs.IntVar(&offset, "offset", 0, "")
		fs.StringVar(&fieldsRaw, "fields", "", "")
	})
	if done {
		return code
	}
	if len(positionals) != 1 {
		return emitError(codeValidation, "members 需要一个群 cid", subErrorHelp("members", fs))
	}
	if limit < 0 || offset < 0 {
		return emitError(codeValidation, "--limit 与 --offset 不能为负数", subErrorHelp("members", fs))
	}
	cid := positionals[0]
	base := []string{"uid", "name", "role", "messages"}
	optional := []string{"group_nick", "alias", "aliases", "is_owner", "is_bot"}
	legal := append(append([]string{}, base...), optional...)
	sel, all, err := parseFieldSet(fieldsRaw, legal)
	if err != nil {
		return emitError(codeValidation, err.Error(), subErrorHelp("members", fs))
	}
	cols := append([]string{}, base...)
	for _, f := range optional {
		if all || sel[f] {
			cols = appendUniqueStr(cols, f)
		}
	}

	s, code, done := a.openSession()
	if done {
		return code
	}
	defer s.r.Close()

	total, list, err := s.r.Members(cid, keyword, limit, offset)
	if err != nil {
		return a.runtimeError(err, subErrorHelp("members", fs))
	}
	rows := make([]toon.Object, 0, len(list))
	for _, m := range list {
		fields := make([]toon.Field, 0, len(cols))
		for _, col := range cols {
			var v any
			switch col {
			case "uid":
				v = m.UID
			case "name":
				v = m.Name
			case "role":
				v = m.Role
			case "messages":
				v = m.Messages
			case "group_nick":
				v = m.GroupNick
			case "alias":
				v = m.Alias
			case "aliases":
				v = strings.Join(m.Aliases, ", ")
			case "is_owner":
				v = m.IsOwner
			case "is_bot":
				v = m.IsBot
			}
			fields = append(fields, field(col, v))
		}
		rows = append(rows, toon.Object{Fields: fields})
	}
	o := obj(
		field("count", countValue(total, len(rows))),
		field("cid", cid),
		field("title", s.r.ConvTitle(cid)),
	)
	if total == 0 {
		o.Fields = append(o.Fields, field("members", memberEmptyMessage(keyword)))
	} else if len(rows) == 0 {
		o.Fields = append(o.Fields, field("members", []toon.Object{}))
	} else {
		o.Fields = append(o.Fields, field("members", rows))
	}
	help := []string{}
	if next := offset + len(rows); len(rows) > 0 && next < total {
		help = append(help, a.membersCommand(cid, keyword, fieldsRaw, limit, next))
	}
	if len(help) == 0 {
		help = append(help, a.cmd("messages <cid> --limit 20"))
	}
	o.Fields = append(o.Fields, field("help", help))
	return emitTOON(o)
}

func messageSender(m reader.Message) string {
	if m.IsMine {
		return "我"
	}
	if m.SenderName != "" {
		return m.SenderName
	}
	return "未知"
}

func messageFlags(m reader.Message) string {
	var flags []string
	if m.RecallStatus != 0 {
		flags = append(flags, "已撤回")
	}
	if m.IsSystem {
		flags = append(flags, "系统")
	}
	if m.IsMine {
		flags = append(flags, "我发送")
	}
	if m.MentionsMe && !m.IsMine {
		flags = append(flags, "@我")
	}
	if m.MentionsAll {
		flags = append(flags, "@所有人")
	}
	return strings.Join(flags, " ")
}

func compactText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func compactCard(c *reader.WorkCard) string {
	if c == nil {
		return ""
	}
	return compactText(c.Text())
}

func compactAttachments(list []reader.Attachment) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		if a.Filename != "" {
			parts = append(parts, fileText(a))
		}
	}
	return strings.Join(parts, " ")
}

func compactImages(info *reader.ImageInfo) string {
	if info == nil || len(info.Images) == 0 {
		return ""
	}
	parts := make([]string, 0, len(info.Images))
	for i := range info.Images {
		parts = append(parts, imageText(&info.Images[i]))
	}
	return strings.Join(parts, " ")
}

func compactReactions(r *reader.Reactions) string {
	if r == nil {
		return ""
	}
	parts := make([]string, 0, len(r.SampleEmotions))
	for _, e := range r.SampleEmotions {
		parts = append(parts, fmt.Sprintf("%s×%d", e.Name, e.Count))
	}
	if len(parts) == 0 && r.EmotionCount > 0 {
		return fmt.Sprintf("%d 个回应", r.EmotionCount)
	}
	return strings.Join(parts, " ")
}

func compactAtIDs(at map[string]string) string {
	if len(at) == 0 {
		return ""
	}
	keys := make([]string, 0, len(at))
	for k := range at {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if at[k] != "" {
			parts = append(parts, k+"="+at[k])
		} else {
			parts = append(parts, k)
		}
	}
	return strings.Join(parts, ", ")
}

func messageOptionalValue(m reader.Message, col string, limit int, full bool) (any, bool) {
	switch col {
	case "sender_id":
		return m.SenderID, false
	case "content_type":
		return m.ContentType, false
	case "created_at":
		return m.CreatedAt, false
	case "quote":
		if m.Quote == nil {
			return "", false
		}
		text := m.Quote.Text
		truncated := false
		if !full {
			text, truncated = truncateRunes(text, limit)
		}
		if m.Quote.SenderName != "" {
			return m.Quote.SenderName + ": " + text, truncated
		}
		return text, truncated
	case "card":
		return compactCard(m.Card), false
	case "attachments":
		return compactAttachments(m.Attachments), false
	case "images":
		return compactImages(m.ImageInfo), false
	case "reactions":
		return compactReactions(m.Reactions), false
	case "at_ids":
		return compactAtIDs(m.AtIDs), false
	case "flags":
		return messageFlags(m), false
	}
	return "", false
}

func messageColumns(single bool, sel map[string]bool, all bool) []string {
	baseSet := map[string]bool{"mid": true, "at": true, "sender": true, "text": true}
	if !single {
		baseSet["cid"] = true
		baseSet["conv"] = true
	}
	cols := []string{}
	for _, f := range messageAllFields {
		if baseSet[f] {
			cols = append(cols, f)
			continue
		}
		if all || sel[f] {
			cols = append(cols, f)
		}
	}
	return cols
}

func messageRow(m reader.Message, cols []string, limit int, full bool) (toon.Object, bool) {
	return messageRowWithText(m, cols, limit, full, func() (string, bool) {
		return messageText(m, full, limit)
	})
}

func searchMessageRow(m reader.Message, cols []string, limit int, full bool, terms []string) (toon.Object, bool) {
	return messageRowWithText(m, cols, limit, full, func() (string, bool) {
		return searchMessageText(m, full, limit, terms)
	})
}

func messageRowWithText(m reader.Message, cols []string, limit int, full bool, textFn func() (string, bool)) (toon.Object, bool) {
	fields := make([]toon.Field, 0, len(cols))
	truncated := false
	for _, col := range cols {
		var v any
		switch col {
		case "mid":
			v = m.ID
		case "cid":
			v = m.CID
		case "conv":
			v = m.ConversationTitle
		case "at":
			v = m.CreatedAtStr
		case "sender":
			v = messageSender(m)
		case "text":
			text, t := textFn()
			if t {
				truncated = true
			}
			v = text
		default:
			var t bool
			v, t = messageOptionalValue(m, col, limit, full)
			if t {
				truncated = true
			}
		}
		fields = append(fields, field(col, v))
	}
	return toon.Object{Fields: fields}, truncated
}

func messageEmptyMessage(cid, date, from, to, sender string, mentionsMe, mentionsAll, noBots, includeRecalled, groupBy bool, contentTypes []string) string {
	var filters []string
	if cid != "" {
		filters = append(filters, "cid="+cid)
	}
	if date != "" {
		filters = append(filters, "date="+date)
	}
	if from != "" {
		filters = append(filters, "from="+from)
	}
	if to != "" {
		filters = append(filters, "to="+to)
	}
	if sender != "" {
		filters = append(filters, "sender="+sender)
	}
	if mentionsMe {
		filters = append(filters, "mentions-me")
	}
	if mentionsAll {
		filters = append(filters, "mentions-all")
	}
	if noBots {
		filters = append(filters, "no-bots")
	}
	if includeRecalled {
		filters = append(filters, "include-recalled")
	}
	if len(contentTypes) > 0 {
		filters = append(filters, "content-type="+strings.Join(contentTypes, ","))
	}
	if groupBy {
		filters = append(filters, "group-by-conv")
	}
	msg := "0 条匹配消息"
	if len(filters) > 0 {
		msg += " (" + strings.Join(filters, ", ") + ")"
	}
	return msg
}

func searchEmptyMessage(terms []string, cid, typ, from, to, sender string, mentionsMe, noBots, includeRecalled bool, contentTypes []string, anyTerm bool) string {
	var filters []string
	if len(terms) > 0 {
		filters = append(filters, "q="+strings.Join(terms, " "))
	}
	if cid != "" {
		filters = append(filters, "cid="+cid)
	}
	if typ != "" {
		filters = append(filters, "type="+typ)
	}
	if from != "" {
		filters = append(filters, "from="+from)
	}
	if to != "" {
		filters = append(filters, "to="+to)
	}
	if sender != "" {
		filters = append(filters, "sender="+sender)
	}
	if mentionsMe {
		filters = append(filters, "mentions-me")
	}
	if noBots {
		filters = append(filters, "no-bots")
	}
	if includeRecalled {
		filters = append(filters, "include-recalled")
	}
	if len(contentTypes) > 0 {
		filters = append(filters, "content-type="+strings.Join(contentTypes, ","))
	}
	if anyTerm {
		filters = append(filters, "any")
	}
	msg := "0 条匹配消息"
	if len(filters) > 0 {
		msg += " (" + strings.Join(filters, ", ") + ")"
	}
	return msg
}

type messageGroup struct {
	CID      string
	Title    string
	Kind     string
	Messages []reader.Message
	lastTime int64
	rank     int
}

func groupMessages(r *reader.Reader, msgs []reader.Message) []messageGroup {
	index := map[string]*messageGroup{}
	out := []messageGroup{}
	for _, m := range msgs {
		grp := index[m.CID]
		if grp == nil {
			grp = &messageGroup{CID: m.CID, Title: r.ConvTitle(m.CID), Kind: "group", Messages: []reader.Message{}}
			if c := r.Conversation(m.CID); c != nil {
				grp.Kind = conversationKind(*c)
				if c.Type == "group" {
					grp.Kind = conversationKind(*c)
				}
			}
			index[m.CID] = grp
		}
		grp.Messages = append(grp.Messages, m)
		if m.CreatedAt > grp.lastTime {
			grp.lastTime = m.CreatedAt
		}
	}
	for _, grp := range index {
		grp.rank = groupRank(r, *grp)
		out = append(out, *grp)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rank != out[j].rank {
			return out[i].rank < out[j].rank
		}
		if out[i].lastTime != out[j].lastTime {
			return out[i].lastTime > out[j].lastTime
		}
		return out[i].CID < out[j].CID
	})
	return out
}

func groupRank(r *reader.Reader, g messageGroup) int {
	if g.Kind == "single" || g.Kind == "bot" {
		return 0
	}
	for _, m := range g.Messages {
		if m.MentionsMe {
			return 1
		}
	}
	if r.HasSpoken(g.CID) {
		return 2
	}
	if g.Kind == "project" {
		return 3
	}
	return 4
}

func searchTerms(positionals []string) []string {
	terms := make([]string, 0, len(positionals))
	for _, p := range positionals {
		p = strings.TrimSpace(p)
		p = strings.Trim(p, `"`)
		if p != "" {
			terms = append(terms, p)
		}
	}
	return terms
}

func parseContentTypes(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	valid := map[string]bool{}
	for _, k := range reader.ValidContentKinds {
		valid[k] = true
	}
	seen := map[string]bool{}
	out := []string{}
	for _, tok := range strings.Split(raw, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" || !valid[tok] {
			return nil, fmt.Errorf("--content-type 包含不支持的取值 %q；合法值: %s", tok, strings.Join(reader.ValidContentKinds, ", "))
		}
		if !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	return out, nil
}

func quoteChainRows(chain []reader.Message, full bool) ([]toon.Object, bool) {
	cols := []string{"mid", "cid", "conv", "at", "sender", "text", "flags"}
	rows := make([]toon.Object, 0, len(chain))
	truncated := false
	for _, m := range chain {
		row, trunc := messageRow(m, cols, detailTextLimit, full)
		if trunc {
			truncated = true
		}
		rows = append(rows, row)
	}
	return rows, truncated
}

func commandMessages(args []string) int {
	a := currentApp
	var date, from, to, sender, cidFlag, fieldsRaw, contentTypeRaw string
	var mentionsMe, mentionsAll, noBots, groupByConv, includeRecalled, full bool
	around := int64(0)
	context := 5
	limit, offset := 50, 0
	fs, positionals, code, done := parseCommand("messages", messagesUsage, args, func(fs *pflag.FlagSet) {
		fs.StringVar(&cidFlag, "cid", "", "")
		fs.StringVar(&date, "date", "", "")
		fs.StringVar(&from, "from", "", "")
		fs.StringVar(&to, "to", "", "")
		fs.StringVar(&sender, "sender", "", "")
		fs.StringVar(&contentTypeRaw, "content-type", "", "")
		fs.BoolVar(&mentionsMe, "mentions-me", false, "")
		fs.BoolVar(&mentionsAll, "mentions-all", false, "")
		fs.Int64Var(&around, "around", 0, "")
		fs.IntVar(&context, "context", 5, "")
		fs.BoolVar(&noBots, "no-bots", false, "")
		fs.BoolVar(&groupByConv, "group-by-conv", false, "")
		fs.BoolVar(&includeRecalled, "include-recalled", false, "")
		fs.IntVar(&limit, "limit", 50, "")
		fs.IntVar(&offset, "offset", 0, "")
		fs.StringVar(&fieldsRaw, "fields", "", "")
		fs.BoolVar(&full, "full", false, "")
	})
	if done {
		return code
	}
	if len(positionals) > 1 {
		return emitError(codeValidation, "messages 最多接受一个会话 cid（多个用逗号分隔）", subErrorHelp("messages", fs))
	}
	posCID := ""
	if len(positionals) == 1 {
		posCID = strings.TrimSpace(positionals[0])
	}
	if posCID != "" && cidFlag != "" && posCID != cidFlag {
		return emitError(codeValidation, "位置参数 cid 与 --cid 冲突", subErrorHelp("messages", fs))
	}
	rawCID := cidFlag
	if rawCID == "" {
		rawCID = posCID
	}
	cids := []string{}
	seenCID := map[string]bool{}
	for _, tok := range strings.Split(rawCID, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" || seenCID[tok] {
			continue
		}
		seenCID[tok] = true
		cids = append(cids, tok)
	}
	if rawCID != "" && len(cids) == 0 {
		return emitError(codeValidation, "cid 不能为空", subErrorHelp("messages", fs))
	}
	cid := ""
	if len(cids) == 1 {
		cid = cids[0]
	}
	if date != "" && (from != "" || to != "") {
		return emitError(codeValidation, "--date 与 --from/--to 不能同时使用", subErrorHelp("messages", fs))
	}
	if err := reader.ValidateQuery(reader.Query{Date: date, From: from, To: to}); err != nil {
		return emitError(codeValidation, err.Error(), subErrorHelp("messages", fs))
	}
	if limit < 0 || offset < 0 {
		return emitError(codeValidation, "--limit 和 --offset 不能为负数", subErrorHelp("messages", fs))
	}
	if context < 0 {
		return emitError(codeValidation, "--context 不能为负数", subErrorHelp("messages", fs))
	}
	if fs.Changed("around") && around <= 0 {
		return emitError(codeValidation, "--around 需要正整数 mid", subErrorHelp("messages", fs))
	}
	if around < 0 {
		return emitError(codeValidation, "--around 需要正整数 mid", subErrorHelp("messages", fs))
	}
	if around != 0 {
		if len(cids) != 1 {
			return emitError(codeValidation, "--around 需要同时给出单个会话 cid", subErrorHelp("messages", fs))
		}
		if date != "" || from != "" || to != "" || sender != "" || mentionsMe || mentionsAll || groupByConv {
			return emitError(codeValidation, "--around 不能与 --date/--from/--to/--sender/--mentions-me/--mentions-all/--group-by-conv 同时使用", subErrorHelp("messages", fs))
		}
	}
	var contentKinds []string
	if fs.Changed("content-type") && strings.TrimSpace(contentTypeRaw) == "" {
		return emitError(codeValidation, "--content-type 不能为空；合法值: "+strings.Join(reader.ValidContentKinds, ", "), subErrorHelp("messages", fs))
	}
	if contentTypeRaw != "" {
		var err error
		contentKinds, err = parseContentTypes(contentTypeRaw)
		if err != nil {
			return emitError(codeValidation, err.Error(), subErrorHelp("messages", fs))
		}
	}
	sel, all, err := parseFieldSet(fieldsRaw, messageAllFields)
	if err != nil {
		return emitError(codeValidation, err.Error(), subErrorHelp("messages", fs))
	}
	single := len(cids) == 1
	cols := messageColumns(single, sel, all)

	s, code, done := a.openSession()
	if done {
		return code
	}
	defer s.r.Close()

	if around != 0 {
		total, msgs, err := s.r.AroundWindow(cid, around, context, context, noBots, includeRecalled, contentKinds)
		if err != nil {
			return a.runtimeError(err, []string{
				a.cmd("messages " + shellQuote(cid) + " --limit 20"),
				a.cmd("message " + shellQuote(cid) + " " + strconv.FormatInt(around, 10)),
			})
		}
		rows := make([]toon.Object, 0, len(msgs))
		truncated := false
		for _, m := range msgs {
			row, trunc := messageRow(m, cols, detailTextLimit, full)
			if trunc {
				truncated = true
			}
			rows = append(rows, row)
		}
		o := obj(
			field("count", countValue(total, len(rows))),
			field("around", around),
		)
		if total == 0 || len(rows) == 0 {
			o.Fields = append(o.Fields, field("messages", messageEmptyMessage(cid, date, from, to, sender, mentionsMe, mentionsAll, noBots, includeRecalled, groupByConv, contentKinds)))
		} else {
			o.Fields = append(o.Fields, field("messages", rows))
		}
		aroundFilter := messageFilter{
			cid: cid, from: from, to: to, noBots: noBots, includeRecalled: includeRecalled,
			fields: fieldsRaw, contentTypes: strings.Join(contentKinds, ","), around: around, context: context,
		}
		help := []string{}
		if truncated {
			help = append(help, a.messagesCommand(aroundFilter, limit, offset, true))
		}
		if len(help) == 0 {
			help = append(help, a.cmd("message "+shellQuote(cid)+" "+strconv.FormatInt(around, 10)))
		}
		o.Fields = append(o.Fields, field("help", help))
		return emitTOON(o)
	}

	query := reader.Query{
		Date: date, From: from, To: to, Sender: sender, MentionsMe: mentionsMe,
		MentionsAll: mentionsAll, NoBots: noBots, IncludeRecalled: includeRecalled,
		Limit: limit, Offset: offset, ContentKinds: contentKinds,
	}
	if len(cids) > 1 {
		query.CIDs = cids
	}
	total, msgs, err := s.r.Messages(cid, query)
	if err != nil {
		return a.runtimeError(err, subErrorHelp("messages", fs))
	}
	o := obj(field("count", countValue(total, len(msgs))))
	filter := messageFilter{
		cid: rawCID, date: date, from: from, to: to, sender: sender,
		mentionsMe: mentionsMe, mentionsAll: mentionsAll, noBots: noBots,
		groupByConv: groupByConv, includeRecalled: includeRecalled, fields: fieldsRaw,
		contentTypes: strings.Join(contentKinds, ","),
	}
	truncated := false
	if groupByConv && total > 0 {
		if len(msgs) == 0 {
			o.Fields = append(o.Fields, field("groups", []toon.Object{}))
		} else {
			groups := groupMessages(s.r, msgs)
			groupCols := messageColumns(true, sel, all)
			groupRows := make([]toon.Object, 0, len(groups))
			for _, grp := range groups {
				msgRows := make([]toon.Object, 0, len(grp.Messages))
				for _, m := range grp.Messages {
					row, trunc := messageRow(m, groupCols, listTextLimit, full)
					if trunc {
						truncated = true
					}
					msgRows = append(msgRows, row)
				}
				groupRows = append(groupRows, obj(
					field("cid", grp.CID),
					field("kind", grp.Kind),
					field("title", grp.Title),
					field("count", len(grp.Messages)),
					field("messages", msgRows),
				))
			}
			o.Fields = append(o.Fields, field("groups", groupRows))
		}
	} else if total == 0 {
		o.Fields = append(o.Fields, field("messages", messageEmptyMessage(rawCID, date, from, to, sender, mentionsMe, mentionsAll, noBots, includeRecalled, groupByConv, contentKinds)))
	} else if len(msgs) == 0 {
		o.Fields = append(o.Fields, field("messages", []toon.Object{}))
	} else {
		rows := make([]toon.Object, 0, len(msgs))
		for _, m := range msgs {
			row, trunc := messageRow(m, cols, listTextLimit, full)
			if trunc {
				truncated = true
			}
			rows = append(rows, row)
		}
		o.Fields = append(o.Fields, field("messages", rows))
	}
	help := []string{}
	if truncated {
		help = append(help, a.messagesCommand(filter, limit, offset, true))
	}
	if len(msgs) > 0 {
		next := offset + len(msgs)
		if next < total {
			help = append(help, a.messagesCommand(filter, limit, next, full))
		}
	}
	if total == 0 {
		help = append(help, a.cmd("messages --from today"))
	}
	if len(help) == 0 {
		if len(cids) == 1 {
			help = append(help, a.cmd("message <cid> <mid>"))
		} else {
			help = append(help, a.cmd("messages --group-by-conv --limit 50"))
		}
	}
	o.Fields = append(o.Fields, field("help", help))
	return emitTOON(o)
}

func commandSearch(args []string) int {
	a := currentApp
	var cid, typ, from, to, sender, fieldsRaw, contentTypeRaw string
	var noBots, mentionsMe, includeRecalled, full, anyTerm bool
	limit, offset := 50, 0
	snippetChars := listTextLimit
	searchContext := 0
	fs, positionals, code, done := parseCommand("search", searchUsage, args, func(fs *pflag.FlagSet) {
		fs.StringVar(&cid, "cid", "", "")
		fs.StringVar(&typ, "type", "", "")
		fs.StringVar(&contentTypeRaw, "content-type", "", "")
		fs.BoolVar(&noBots, "no-bots", false, "")
		fs.StringVar(&from, "from", "", "")
		fs.StringVar(&to, "to", "", "")
		fs.StringVar(&sender, "sender", "", "")
		fs.BoolVar(&mentionsMe, "mentions-me", false, "")
		fs.BoolVar(&includeRecalled, "include-recalled", false, "")
		fs.IntVar(&limit, "limit", 50, "")
		fs.IntVar(&offset, "offset", 0, "")
		fs.IntVar(&snippetChars, "snippet-chars", listTextLimit, "")
		fs.IntVar(&searchContext, "context", 0, "")
		fs.BoolVar(&anyTerm, "any", false, "")
		fs.StringVar(&fieldsRaw, "fields", "", "")
		fs.BoolVar(&full, "full", false, "")
	})
	if done {
		return code
	}
	if len(positionals) == 0 {
		return emitError(codeValidation, "search 需要一个搜索词", subErrorHelp("search", fs))
	}
	terms := searchTerms(positionals)
	if len(terms) == 0 {
		return emitError(codeValidation, "搜索词不能为空", subErrorHelp("search", fs))
	}
	if typ != "" && typ != "single" && typ != "group" {
		return emitError(codeValidation, "--type 只能是 single 或 group", subErrorHelp("search", fs))
	}
	if limit < 0 || offset < 0 {
		return emitError(codeValidation, "--limit 和 --offset 不能为负数", subErrorHelp("search", fs))
	}
	if snippetChars < 1 || snippetChars > 2000 {
		return emitError(codeValidation, "--snippet-chars 必须在 1 到 2000 之间", subErrorHelp("search", fs))
	}
	if searchContext < 0 || searchContext > 6 {
		return emitError(codeValidation, "--context 必须是 0 到 6 的整数", subErrorHelp("search", fs))
	}
	if fs.Changed("content-type") && strings.TrimSpace(contentTypeRaw) == "" {
		return emitError(codeValidation, "--content-type 不能为空；合法值: "+strings.Join(reader.ValidContentKinds, ", "), subErrorHelp("search", fs))
	}
	var contentKinds []string
	if contentTypeRaw != "" {
		var err error
		contentKinds, err = parseContentTypes(contentTypeRaw)
		if err != nil {
			return emitError(codeValidation, err.Error(), subErrorHelp("search", fs))
		}
	}
	if err := reader.ValidateQuery(reader.Query{From: from, To: to}); err != nil {
		return emitError(codeValidation, err.Error(), subErrorHelp("search", fs))
	}
	sel, all, err := parseFieldSet(fieldsRaw, messageAllFields)
	if err != nil {
		return emitError(codeValidation, err.Error(), subErrorHelp("search", fs))
	}
	cols := messageColumns(false, sel, all)

	s, code, done := a.openSession()
	if done {
		return code
	}
	defer s.r.Close()

	query := reader.Query{
		CID: cid, Type: typ, NoBots: noBots, From: from, To: to, Sender: sender,
		MentionsMe: mentionsMe, IncludeRecalled: includeRecalled, Limit: limit, Offset: offset,
		ContentKinds: contentKinds, MatchAny: anyTerm,
	}
	total, msgs, err := s.r.SearchTerms(terms, query)
	if err != nil {
		return a.runtimeError(err, subErrorHelp("search", fs))
	}
	rows := make([]toon.Object, 0, len(msgs))
	truncated := false
	for _, m := range msgs {
		row, trunc := searchMessageRow(m, cols, snippetChars, full, terms)
		if trunc {
			truncated = true
		}
		if searchContext > 0 {
			ctxMsgs, err := s.r.Neighbors(m.CID, m.CreatedAt, m.ID, searchContext, searchContext, noBots, includeRecalled, nil)
			if err != nil {
				return a.runtimeError(err, subErrorHelp("search", fs))
			}
			ctxRows := make([]toon.Object, 0, len(ctxMsgs))
			for _, cm := range ctxMsgs {
				ctxRow, ctxTrunc := messageRow(cm, cols, detailTextLimit, full)
				if ctxTrunc {
					truncated = true
				}
				ctxRows = append(ctxRows, ctxRow)
			}
			row.Fields = append(row.Fields, field("context", ctxRows))
		}
		rows = append(rows, row)
	}
	filter := searchFilter{
		cid: cid, typ: typ, from: from, to: to, sender: sender,
		noBots: noBots, mentionsMe: mentionsMe, includeRecalled: includeRecalled,
		terms: terms, fields: fieldsRaw, snippetChars: snippetChars, contentTypes: strings.Join(contentKinds, ","),
		searchContext: searchContext, any: anyTerm,
	}
	o := obj(field("count", countValue(total, len(rows))))
	if total == 0 {
		o.Fields = append(o.Fields, field("messages", searchEmptyMessage(terms, cid, typ, from, to, sender, mentionsMe, noBots, includeRecalled, contentKinds, anyTerm)))
	} else if len(rows) == 0 {
		o.Fields = append(o.Fields, field("messages", []toon.Object{}))
	} else {
		o.Fields = append(o.Fields, field("messages", rows))
	}
	help := []string{}
	if truncated {
		help = append(help, a.searchCommand(filter, limit, offset, true))
	}
	if len(rows) > 0 {
		next := offset + len(rows)
		if next < total {
			help = append(help, a.searchCommand(filter, limit, next, full))
		}
	}
	if total == 0 {
		help = append(help, a.cmd(`search "<关键词>" --any`))
	}
	if len(help) == 0 {
		help = append(help, a.cmd(`search "<关键词>" --from -7`))
	}
	o.Fields = append(o.Fields, field("help", help))
	return emitTOON(o)
}

func commandMessage(args []string) int {
	a := currentApp
	var fieldsRaw string
	full, quoteChain, bodyOnly := false, false, false
	fs, positionals, code, done := parseCommand("message", messageUsage, args, func(fs *pflag.FlagSet) {
		fs.StringVar(&fieldsRaw, "fields", "", "")
		fs.BoolVar(&full, "full", false, "")
		fs.BoolVar(&quoteChain, "quote-chain", false, "")
		fs.BoolVar(&bodyOnly, "body-only", false, "")
	})
	if done {
		return code
	}
	if len(positionals) < 1 || len(positionals) > 2 {
		return emitError(codeValidation, "message 需要 <mid> 或 <cid> <mid>", subErrorHelp("message", fs))
	}
	if bodyOnly && full {
		return emitError(codeValidation, "--body-only 与 --full 不能同时使用", subErrorHelp("message", fs))
	}
	legal := append(append([]string{}, messageDetailBaseFields...), messageDetailOptionalFields...)
	sel, all, err := parseFieldSet(fieldsRaw, legal)
	if err != nil {
		return emitError(codeValidation, err.Error(), subErrorHelp("message", fs))
	}
	s, code, done := a.openSession()
	if done {
		return code
	}
	defer s.r.Close()

	var m *reader.Message
	if len(positionals) == 2 {
		cid := positionals[0]
		mid, err := parseIntArg(positionals[1])
		if err != nil {
			return emitError(codeValidation, err.Error(), subErrorHelp("message", fs))
		}
		m, err = s.r.Message(cid, mid)
		if err != nil {
			if errors.Is(err, reader.ErrNotFound) {
				return emitError(codeNotFound, "未找到指定消息", messageNotFoundHelp(a))
			}
			return a.runtimeError(err, subErrorHelp("message", fs))
		}
	} else {
		mid, err := parseIntArg(positionals[0])
		if err != nil {
			return emitError(codeValidation, err.Error(), subErrorHelp("message", fs))
		}
		list, err := s.r.MessagesByMID(mid)
		if err != nil {
			return a.runtimeError(err, subErrorHelp("message", fs))
		}
		if len(list) == 0 {
			return emitError(codeNotFound, "未找到指定消息", messageNotFoundHelp(a))
		}
		if len(list) > 1 {
			rows := make([]toon.Object, 0, len(list))
			for _, item := range list {
				text, _ := messageText(item, false, listTextLimit)
				rows = append(rows, obj(
					field("mid", item.ID),
					field("cid", item.CID),
					field("conv", item.ConversationTitle),
					field("at", item.CreatedAtStr),
					field("sender", messageSender(item)),
					field("text", text),
				))
			}
			o := obj(
				field("count", len(rows)),
				field("candidates", rows),
				field("help", []string{a.cmd("message <cid> " + strconv.FormatInt(mid, 10))}),
			)
			return emitTOON(o)
		}
		m = &list[0]
	}
	cid := m.CID
	mid := m.ID
	fullText, _ := messageText(*m, true, 0)
	if bodyOnly {
		fmt.Print(fullText)
		if !strings.HasSuffix(fullText, "\n") {
			fmt.Println()
		}
		return exitOK
	}
	want := func(name string) bool {
		return all || sel[name]
	}
	truncated := false
	if !full {
		if want("quote") && m.Quote != nil {
			if quoteText, t := truncateRunes(m.Quote.Text, detailTextLimit); t {
				q := *m.Quote
				q.Text = quoteText
				m.Quote = &q
				truncated = true
			}
		}
		if want("attachments") {
			for i := range m.Attachments {
				if m.Attachments[i].Markdown != "" {
					if md, t := truncateRunes(m.Attachments[i].Markdown, detailTextLimit); t {
						m.Attachments[i].Markdown = md
						truncated = true
					}
				}
				if m.Attachments[i].Description != "" {
					if desc, t := truncateRunes(m.Attachments[i].Description, detailTextLimit); t {
						m.Attachments[i].Description = desc
						truncated = true
					}
				}
			}
		}
	}
	text, t := messageText(*m, full, detailTextLimit)
	if t {
		truncated = true
	}
	fields := []toon.Field{
		field("mid", m.ID),
		field("cid", m.CID),
		field("conv", m.ConversationTitle),
		field("at", m.CreatedAtStr),
		field("sender", messageSender(*m)),
		field("text", text),
	}
	if flags := messageFlags(*m); flags != "" {
		fields = append(fields, field("flags", flags))
	}
	if want("sender_id") {
		fields = append(fields, field("sender_id", m.SenderID))
	}
	if want("content_type") {
		fields = append(fields, field("content_type", m.ContentType))
	}
	if want("created_at") {
		fields = append(fields, field("created_at", m.CreatedAt))
	}
	if want("quote") && m.Quote != nil {
		fields = append(fields, field("quote", m.Quote))
	}
	if quoteChain {
		chain, err := s.r.QuoteChain(cid, mid, 10)
		if err != nil {
			return a.runtimeError(err, subErrorHelp("message", fs))
		}
		chainRows, chainTrunc := quoteChainRows(chain, full)
		if chainTrunc {
			truncated = true
		}
		fields = append(fields, field("quote_chain", chainRows))
	}
	if want("card") && m.Card != nil {
		fields = append(fields, field("card", m.Card))
	}
	if want("attachments") && len(m.Attachments) > 0 {
		fields = append(fields, field("attachments", m.Attachments))
	}
	if want("images") && m.ImageInfo != nil && len(m.ImageInfo.Images) > 0 {
		fields = append(fields, field("images", m.ImageInfo.Images))
	}
	if want("reactions") && m.Reactions != nil {
		fields = append(fields, field("reactions", m.Reactions))
	}
	if want("media") && m.Media != nil {
		fields = append(fields, field("media", m.Media))
	}
	if want("contact") && m.Contact != nil {
		fields = append(fields, field("contact", m.Contact))
	}
	if want("ding") && m.Ding != nil {
		fields = append(fields, field("ding", m.Ding))
	}
	if want("at_ids") && len(m.AtIDs) > 0 {
		fields = append(fields, field("at_ids", m.AtIDs))
	}
	help := []string{}
	if truncated {
		fullCmd := "message " + shellQuote(cid) + " " + strconv.FormatInt(mid, 10)
		if fieldsRaw != "" {
			fullCmd += " --fields " + shellQuote(fieldsRaw)
		}
		fullCmd += " --full"
		if quoteChain {
			fullCmd += " --quote-chain"
		}
		help = append(help, a.cmd(fullCmd))
	}
	if strings.Contains(fullText, "\n") && utf8.RuneCountInString(fullText) > 400 {
		help = append(help, a.cmd("message "+shellQuote(cid)+" "+strconv.FormatInt(mid, 10)+" --body-only"))
	}
	if len(help) > 0 {
		fields = append(fields, field("help", help))
	}
	return emitTOON(toon.Object{Fields: fields})
}

func messageNotFoundHelp(a *app) []string {
	return []string{a.cmd("messages <cid> --around <mid>"), a.cmd("message <cid> <mid>")}
}

func renderOwnWindow(m reader.Message, own string, start, end int, files []string) string {
	runes := []rune(own)
	if start < 0 {
		start = 0
	}
	if end > len(runes) {
		end = len(runes)
	}
	if start > end {
		start = end
	}
	visible := string(runes[start:end])
	if len(files) > 0 {
		if idx := strings.Index(own, "[文件]"); idx >= 0 {
			fileRune := utf8.RuneCountInString(own[:idx])
			markerLen := utf8.RuneCountInString("[文件]")
			if fileRune >= start && fileRune+markerLen <= end {
				visible = string(runes[start:fileRune]) + strings.Join(files, " ") + string(runes[fileRune+markerLen:end])
			}
		}
	}
	if m.ImageInfo != nil {
		offset := 0
		for i := 0; ; {
			j := strings.Index(own[i:], "[图片]")
			if j < 0 {
				break
			}
			markerByte := i + j
			if utf8.RuneCountInString(own[:markerByte]) >= start {
				break
			}
			offset++
			i = markerByte + len("[图片]")
		}
		var images []reader.Image
		if offset < len(m.ImageInfo.Images) {
			images = m.ImageInfo.Images[offset:]
		}
		visible = renderImages(visible, images)
	}
	return visible
}

func attachmentFiles(m reader.Message) []string {
	var files []string
	for _, a := range m.Attachments {
		if a.Filename != "" {
			files = append(files, fileText(a))
		}
	}
	return files
}

func decorateMessageText(m reader.Message, t string, full bool) string {
	if !full {
		uids := make([]string, 0, len(m.AtIDs))
		for uid := range m.AtIDs {
			uids = append(uids, uid)
		}
		sort.Strings(uids)
		for _, uid := range uids {
			if name := m.AtIDs[uid]; name != "" {
				t = strings.ReplaceAll(t, "@"+uid, "@"+name)
			}
		}
	}
	var links []string
	if m.Card != nil && m.Card.URL != "" {
		links = append(links, m.Card.URL)
	}
	if action := m.ActionURL(); action != "" {
		links = append(links, action)
	}
	for _, link := range links {
		if strings.TrimSpace(t) != "" {
			t += " "
		}
		t += "[链接: " + link + "]"
	}
	if t == "" {
		t = "[" + m.ContentTypeName + "]"
	}
	return t
}

func renderMessageRunes(m reader.Message, start, end int, full bool) string {
	runes := []rune(m.Text)
	if start < 0 {
		start = 0
	}
	if end > len(runes) {
		end = len(runes)
	}
	if start > end {
		start = end
	}
	t := string(runes[start:end])
	own := m.OwnText()
	files := attachmentFiles(m)
	if own != "" {
		if idx := strings.LastIndex(m.Text, own); idx >= 0 {
			ownStart := utf8.RuneCountInString(m.Text[:idx])
			ownEnd := ownStart + utf8.RuneCountInString(own)
			s := start
			if s < ownStart {
				s = ownStart
			}
			e := end
			if e > ownEnd {
				e = ownEnd
			}
			if s < e {
				rendered := renderOwnWindow(m, own, s-ownStart, e-ownStart, files)
				t = string(runes[start:s]) + rendered + string(runes[e:end])
			}
		}
	} else if len(files) > 0 {
		t = appendFilesText(t, files)
	}
	return decorateMessageText(m, t, full)
}

func renderMessageTextLimit(m reader.Message, full bool, limit int) string {
	runes := []rune(m.Text)
	end := len(runes)
	if limit > 0 && end > limit {
		end = limit
	}
	return renderMessageRunes(m, 0, end, full)
}

func appendFilesText(t string, files []string) string {
	if t == "" {
		return strings.Join(files, " ")
	}
	if !strings.Contains(t, "\n") {
		return t + " " + strings.Join(files, " ")
	}
	return t + "\n" + strings.Join(files, " ")
}

func messageText(m reader.Message, full bool, limit int) (string, bool) {
	if full {
		return renderMessageTextLimit(m, true, 0), false
	}
	total := utf8.RuneCountInString(m.Text)
	if total <= limit {
		return renderMessageTextLimit(m, false, 0), false
	}
	return renderMessageTextLimit(m, false, limit) + fmt.Sprintf("... (已截断，共 %d 字)", total), true
}

func firstHitRune(text string, terms []string) (int, int) {
	lower := strings.ToLower(text)
	best, bestLen := -1, 0
	for _, term := range terms {
		t := strings.ToLower(strings.TrimSpace(term))
		if t == "" {
			continue
		}
		idx := strings.Index(lower, t)
		if idx < 0 {
			continue
		}
		r := utf8.RuneCountInString(lower[:idx])
		if best < 0 || r < best {
			best = r
			bestLen = utf8.RuneCountInString(t)
		}
	}
	return best, bestLen
}

func snippetRange(total, hit, hitLen, limit int) (int, int) {
	if total <= limit {
		return 0, total
	}
	start := 0
	if hit >= 0 {
		start = hit - limit/2
		if start < 0 {
			start = 0
		}
		if hitLen <= limit && hit+hitLen > start+limit {
			start = hit + hitLen - limit
		}
		if maxStart := total - limit; start > maxStart {
			start = maxStart
		}
		if start < 0 {
			start = 0
		}
	}
	return start, start + limit
}

func snippetResult(window string, start, end, total int) (string, bool) {
	var b strings.Builder
	if start > 0 {
		b.WriteString("...")
	}
	b.WriteString(window)
	if end < total {
		b.WriteString("...")
	}
	b.WriteString(fmt.Sprintf(" (已截断，共 %d 字)", total))
	return b.String(), true
}

func searchFallbackText(m reader.Message) string {
	var parts []string
	add := func(s string) {
		if s != "" {
			parts = append(parts, s)
		}
	}
	for _, a := range m.Attachments {
		add(a.Filename)
		add(a.Description)
		add(a.Markdown)
	}
	if m.Card != nil {
		add(m.Card.App)
		add(m.Card.Kind)
		add(m.Card.Title)
		add(m.Card.Body)
		add(m.Card.URL)
		add(m.Card.Author)
		for _, f := range m.Card.Fields {
			add(f.Name)
			add(f.Value)
		}
	}
	if m.Contact != nil {
		add(m.Contact.Name)
		add(m.Contact.Phone)
	}
	if m.Ding != nil {
		add(m.Ding.Content)
	}
	return strings.Join(parts, "\n")
}

func searchMessageText(m reader.Message, full bool, limit int, terms []string) (string, bool) {
	if full {
		return renderMessageTextLimit(m, true, 0), false
	}
	hit, hitLen := firstHitRune(m.Text, terms)
	if hit >= 0 {
		total := utf8.RuneCountInString(m.Text)
		if total <= limit {
			return renderMessageTextLimit(m, false, 0), false
		}
		start, end := snippetRange(total, hit, hitLen, limit)
		return snippetResult(renderMessageRunes(m, start, end, false), start, end, total)
	}
	fallback := searchFallbackText(m)
	hit, hitLen = firstHitRune(fallback, terms)
	if hit < 0 {
		fallback = m.SearchText()
		hit, hitLen = firstHitRune(fallback, terms)
	}
	if hit < 0 {
		total := utf8.RuneCountInString(m.Text)
		if total <= limit {
			return renderMessageTextLimit(m, false, 0), false
		}
		return snippetResult(renderMessageRunes(m, 0, limit, false), 0, limit, total)
	}
	total := utf8.RuneCountInString(fallback)
	if total <= limit {
		return decorateMessageText(m, fallback, false), false
	}
	start, end := snippetRange(total, hit, hitLen, limit)
	window := string([]rune(fallback)[start:end])
	return snippetResult(decorateMessageText(m, window, false), start, end, total)
}

func renderImages(text string, images []reader.Image) string {
	var b strings.Builder
	idx := 0
	for {
		i := strings.Index(text, "[图片]")
		if i < 0 {
			b.WriteString(text)
			return b.String()
		}
		b.WriteString(text[:i])
		if idx < len(images) {
			b.WriteString(imageText(&images[idx]))
		} else {
			b.WriteString("[图片(未缓存)]")
		}
		text = text[i+len("[图片]"):]
		idx++
	}
}

func imageText(img *reader.Image) string {
	if img == nil || !img.Cached || img.LocalPath == "" {
		return "[图片(未缓存)]"
	}
	if img.IsOriginal {
		return "[图片(原图): " + img.LocalPath + "]"
	}
	return "[图片(缩略图): " + img.LocalPath + "]"
}

func fileText(a reader.Attachment) string {
	size := a.FileSize
	if size == 0 {
		size = a.Size
	}
	name := a.Filename
	if size > 0 {
		name += " (" + formatSize(size) + ")"
	}
	path := "(未下载)"
	if a.LocalAvailable != nil && *a.LocalAvailable && a.LocalPath != "" {
		path = a.LocalPath
	}
	return "[文件: " + name + " " + path + "]"
}

func formatSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%dB", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n)
	i := -1
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if v >= 10 {
		return fmt.Sprintf("%.0f%s", v, units[i])
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + units[i]
}
