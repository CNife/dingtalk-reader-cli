package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/CNife/dingtalk-reader-cli/internal/reader"
	"github.com/CNife/dingtalk-reader-cli/internal/vault"
	"github.com/spf13/pflag"
	"github.com/toon-format/toon-go"
)

const (
	exitOK         = 0
	exitError      = 1
	exitUsage      = 2
	exitNoSnapshot = 3
)

const (
	codeValidation     = "VALIDATION_ERROR"
	codeNoSnapshot     = "NO_SNAPSHOT"
	codeUIDMismatch    = "UID_MISMATCH"
	codeNotFound       = "NOT_FOUND"
	codeSyncBusy       = "SYNC_BUSY"
	codeDecryptError   = "DECRYPT_ERROR"
	codeRuntimeError   = "RUNTIME_ERROR"
	listTextLimit      = 300
	detailTextLimit    = 1000
	defaultDescription = "只读查看本机钉钉会话、未读与消息，不联网、不写钉钉源目录。"
)

type globals struct {
	data        string
	dingtalkDir string
	uid         string
	verbose     bool
}

type app struct {
	g    *globals
	root *pflag.FlagSet
	sub  *pflag.FlagSet
}

var currentApp *app

var globalFlagNames = map[string]bool{
	"data": true, "dingtalk-dir": true, "uid": true, "verbose": true, "help": true,
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 1 {
		switch args[0] {
		case "-v", "-V", "--version":
			fmt.Println(currentVersion().Version)
			return exitOK
		}
	}
	a := &app{g: &globals{}}
	currentApp = a
	root := pflag.NewFlagSet("dingtalk-reader", pflag.ContinueOnError)
	root.SetOutput(io.Discard)
	root.SetInterspersed(false)
	rootHelp := false
	addGlobals(root, a.g, &rootHelp)
	a.root = root
	if err := root.Parse(args); err != nil {
		msg := classifyParseError(err.Error())
		help := rootErrorHelp()
		if strings.Contains(err.Error(), "--format") {
			msg = "`--format` 已移除，现统一输出 TOON"
		}
		return emitError(codeValidation, msg, help)
	}
	if rootHelp {
		fmt.Print(rootUsage)
		return exitOK
	}
	rest := root.Args()
	if len(rest) == 0 {
		return commandHome()
	}
	cmdName := rest[0]
	cmdArgs := rest[1:]
	switch cmdName {
	case "help":
		return commandHelp(cmdArgs)
	case "version":
		return commandVersion(cmdArgs)
	case "sync":
		return commandSync(cmdArgs)
	case "status":
		return commandStatus(cmdArgs)
	case "conversations":
		return commandConversations(cmdArgs)
	case "unread":
		return commandUnread(cmdArgs)
	case "contacts":
		return commandContacts(cmdArgs)
	case "members":
		return commandMembers(cmdArgs)
	case "messages":
		return commandMessages(cmdArgs)
	case "search":
		return commandSearch(cmdArgs)
	case "message":
		return commandMessage(cmdArgs)
	default:
		return emitError(codeValidation, "未知命令", rootErrorHelp())
	}
}

func addGlobals(fs *pflag.FlagSet, g *globals, help *bool) {
	fs.StringVar(&g.data, "data", g.data, "")
	fs.StringVar(&g.dingtalkDir, "dingtalk-dir", g.dingtalkDir, "")
	fs.StringVar(&g.uid, "uid", g.uid, "")
	fs.BoolVar(&g.verbose, "verbose", g.verbose, "")
	if help != nil {
		fs.BoolVarP(help, "help", "h", false, "")
	} else {
		fs.BoolP("help", "h", false, "")
	}
}

func (a *app) isSet(name string) bool {
	if a.root != nil && a.root.Changed(name) {
		return true
	}
	if a.sub != nil && a.sub.Changed(name) {
		return true
	}
	return false
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("/._:@+-, ", r) || unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		safe = false
		break
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (a *app) trailing() string {
	var parts []string
	if a.isSet("data") {
		parts = append(parts, "--data", shellQuote(a.g.data))
	}
	if a.isSet("dingtalk-dir") {
		parts = append(parts, "--dingtalk-dir", shellQuote(a.g.dingtalkDir))
	}
	if a.isSet("uid") {
		parts = append(parts, "--uid", shellQuote(a.g.uid))
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

func (a *app) cmd(base string) string {
	return "dingtalk-reader " + base + a.trailing()
}

func parseCommand(name, usage string, args []string, setup func(fs *pflag.FlagSet)) (*pflag.FlagSet, []string, int, bool) {
	a := currentApp
	fs := pflag.NewFlagSet(name, pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	help := false
	addGlobals(fs, a.g, &help)
	setup(fs)
	a.sub = fs
	if hasFormatFlag(args) {
		return fs, nil, emitError(codeValidation, "`--format` 已移除，现统一输出 TOON", subErrorHelp(name, fs)), true
	}
	if err := fs.Parse(args); err != nil {
		return fs, nil, emitError(codeValidation, classifyParseError(err.Error()), subErrorHelp(name, fs)), true
	}
	if help {
		fmt.Print(usage)
		return fs, nil, exitOK, true
	}
	return fs, fs.Args(), exitOK, false
}

func hasFormatFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--format" || strings.HasPrefix(a, "--format=") {
			return true
		}
	}
	return false
}

func classifyParseError(msg string) string {
	switch {
	case strings.Contains(msg, "shorthand flag: 'v'"):
		return "`-v` 已用于查看版本，调试日志请用 `--verbose`"
	case strings.Contains(msg, "--format"):
		return "`--format` 已移除，现统一输出 TOON"
	case strings.HasPrefix(msg, "unknown flag: "):
		return "未知参数: " + strings.TrimPrefix(msg, "unknown flag: ")
	case strings.HasPrefix(msg, "unknown shorthand flag: "):
		rest := strings.TrimPrefix(msg, "unknown shorthand flag: ")
		if i := strings.Index(rest, " in "); i >= 0 {
			rest = rest[:i]
		}
		rest = strings.Trim(rest, "'")
		return "未知参数: -" + rest
	case strings.HasPrefix(msg, "flag needs an argument: "):
		return "参数缺少值: --" + strings.TrimPrefix(msg, "flag needs an argument: ")
	case strings.HasPrefix(msg, "invalid argument "):
		if name := invalidArgumentFlag(msg); name != "" {
			return "参数值无效: " + name
		}
		return "参数值无效"
	default:
		return "参数错误: " + msg
	}
}

func invalidArgumentFlag(msg string) string {
	i := strings.LastIndex(msg, `" flag: `)
	if i < 0 {
		return ""
	}
	prefix := msg[:i]
	j := strings.LastIndex(prefix, ` for "`)
	if j < 0 {
		return ""
	}
	return prefix[j+len(` for "`):]
}

func rootErrorHelp() []string {
	help := []string{
		"可用命令: sync status conversations unread contacts members messages search message version help",
		"全局参数: --data --dingtalk-dir --uid --verbose --help",
	}
	if currentApp != nil {
		return append(help, currentApp.cmd("--help"))
	}
	return append(help, "dingtalk-reader --help")
}

func subErrorHelp(name string, fs *pflag.FlagSet) []string {
	var sub, glob []string
	fs.VisitAll(func(f *pflag.Flag) {
		n := "--" + f.Name
		if globalFlagNames[f.Name] {
			glob = append(glob, n)
		} else {
			sub = append(sub, n)
		}
	})
	sort.Strings(sub)
	sort.Strings(glob)
	help := []string{}
	if len(sub) > 0 {
		help = append(help, name+" 合法参数: "+strings.Join(sub, " "))
	}
	help = append(help, "全局参数: "+strings.Join(glob, " "))
	if currentApp != nil {
		return append(help, currentApp.cmd(name+" --help"))
	}
	help = append(help, "dingtalk-reader "+name+" --help")
	return help
}

func field(k string, v any) toon.Field {
	return toon.Field{Key: k, Value: v}
}

func obj(fields ...toon.Field) toon.Object {
	return toon.Object{Fields: fields}
}

func emitTOON(o toon.Object) int {
	s, err := toon.MarshalString(o)
	if err != nil {
		return emitError(codeRuntimeError, "输出编码失败", []string{"dingtalk-reader --help"})
	}
	fmt.Println(s)
	return exitOK
}

func emitError(code, msg string, help []string) int {
	o := obj(field("error", msg), field("code", code))
	if len(help) > 0 {
		o.Fields = append(o.Fields, field("help", help))
	}
	s, err := toon.MarshalString(o)
	if err != nil {
		fmt.Println("error: 输出编码失败")
		return exitError
	}
	fmt.Println(s)
	switch code {
	case codeValidation:
		return exitUsage
	case codeNoSnapshot:
		return exitNoSnapshot
	default:
		return exitError
	}
}

func (a *app) runtimeError(err error, help []string) int {
	if len(help) == 0 {
		help = []string{"dingtalk-reader --help"}
	}
	switch {
	case errors.Is(err, reader.ErrInvalidQuery):
		return emitError(codeValidation, messageOf(err), help)
	case errors.Is(err, reader.ErrNotFound):
		return emitError(codeNotFound, "未找到指定消息", help)
	case errors.Is(err, vault.ErrBusy):
		return emitError(codeSyncBusy, "另一个同步正在进行，请稍后重试", help)
	case errors.Is(err, vault.ErrDecrypt):
		return emitError(codeDecryptError, messageOf(err), help)
	default:
		return emitError(codeRuntimeError, messageOf(err), help)
	}
}

func messageOf(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "运行失败"
	}
	return msg
}

func configureLogging(g *globals) {
	level := slog.LevelWarn
	if g.verbose {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
}

func openVaultMode(g *globals, readOnly bool) (*vault.Vault, error) {
	configureLogging(g)
	dir := g.dingtalkDir
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv("DINGTALK_DIR"))
	}
	uid := g.uid
	if uid == "" {
		uid = strings.TrimSpace(os.Getenv("DINGTALK_UID"))
	}
	data := g.data
	if data == "" {
		data = strings.TrimSpace(os.Getenv("DINGTALK_READER_DATA"))
	}
	opts := vault.Options{DataDir: data, DingTalkDir: dir, UID: uid}
	if readOnly {
		return vault.OpenReadOnly(opts)
	}
	return vault.Open(opts)
}

func commandHelp(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(rootUsage)
		return exitOK
	}
	if hasFormatFlag(args) {
		return emitError(codeValidation, "`--format` 已移除，现统一输出 TOON", rootErrorHelp())
	}
	if len(args) > 1 {
		return emitError(codeValidation, "help 最多接受一个命令名", rootErrorHelp())
	}
	usages := map[string]string{
		"sync":          syncUsage,
		"status":        statusUsage,
		"version":       versionUsage,
		"conversations": conversationsUsage,
		"unread":        unreadUsage,
		"contacts":      contactsUsage,
		"members":       membersUsage,
		"messages":      messagesUsage,
		"search":        searchUsage,
		"message":       messageUsage,
	}
	if usage, ok := usages[args[0]]; ok {
		fmt.Print(usage)
		return exitOK
	}
	return emitError(codeValidation, "未知命令", rootErrorHelp())
}

func commandVersion(args []string) int {
	a := currentApp
	fs, positionals, code, done := parseCommand("version", versionUsage, args, func(fs *pflag.FlagSet) {})
	if done {
		return code
	}
	if len(positionals) > 0 {
		return emitError(codeValidation, "version 不接受位置参数", subErrorHelp("version", fs))
	}
	info := currentVersion()
	if a.g.verbose {
		fmt.Println(formatVersion(info))
		return exitOK
	}
	fmt.Println(info.Version)
	return exitOK
}

func binPath() string {
	p, err := os.Executable()
	if err != nil || p == "" {
		if len(os.Args) > 0 {
			p = os.Args[0]
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		home = filepath.Clean(home)
		if rel, err := filepath.Rel(home, p); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "~" + string(filepath.Separator) + rel
		}
	}
	return p
}

func commandHome() int {
	a := currentApp
	v, err := openVaultMode(a.g, true)
	if err != nil {
		return a.runtimeError(err, []string{a.cmd("--help")})
	}
	bin := binPath()
	helpNoSnapshot := []string{
		a.cmd("sync"),
		a.cmd("--help"),
	}
	path, uid, err := v.Current()
	if err != nil {
		if os.IsNotExist(err) {
			o := obj(
				field("bin", bin),
				field("description", defaultDescription),
				field("snapshot", "none"),
				field("help", helpNoSnapshot),
			)
			return emitTOON(o)
		}
		return a.runtimeError(err, []string{a.cmd("status"), a.cmd("sync")})
	}
	if explicit := v.ExplicitUID(); explicit != "" && explicit != uid {
		return emitError(codeUIDMismatch, "指定的 UID 与现有快照不一致，请先运行 sync", []string{a.cmd("sync")})
	}
	r, err := reader.Open(path, uid)
	if err != nil {
		return a.runtimeError(err, []string{a.cmd("status"), a.cmd("sync")})
	}
	defer r.Close()

	st := r.Stats()
	unreadConvs, unreadMsgs := r.UnreadSummary()
	stale := v.SourceChanged()
	snapFields := []toon.Field{
		field("synced_at", formatMS(v.SyncedAt())),
		field("latest_message_at", st.LatestMessageAt),
	}
	if stale {
		snapFields = append(snapFields, field("stale", true))
	}
	snapFields = append(snapFields,
		field("conversations", st.Conversations),
		field("unread_conversations", unreadConvs),
		field("unread_messages", unreadMsgs),
	)

	o := obj(
		field("bin", bin),
		field("description", defaultDescription),
		field("snapshot", obj(snapFields...)),
	)

	_, unreadList, err := r.Conversations(reader.ConvQuery{UnreadOnly: true, Limit: 8})
	if err != nil {
		return a.runtimeError(err, []string{a.cmd("--help")})
	}
	if unreadConvs == 0 || len(unreadList) == 0 {
		o.Fields = append(o.Fields, field("unread", "0 个未读会话"))
		_, recent, err := r.Conversations(reader.ConvQuery{NoTop: true, Limit: 5})
		if err != nil {
			return a.runtimeError(err, []string{a.cmd("--help")})
		}
		rows := make([]toon.Object, 0, len(recent))
		for _, c := range recent {
			rows = append(rows, obj(
				field("cid", c.CID),
				field("kind", conversationKind(c)),
				field("title", c.Title),
				field("last_at", c.LastModifyAt),
			))
		}
		o.Fields = append(o.Fields, field("recent", rows))
	} else {
		rows := make([]toon.Object, 0, len(unreadList))
		for _, c := range unreadList {
			rows = append(rows, obj(
				field("cid", c.CID),
				field("kind", conversationKind(c)),
				field("title", c.Title),
				field("unread", c.UnreadCount),
				field("last_at", c.LastModifyAt),
			))
		}
		o.Fields = append(o.Fields, field("unread", rows))
	}

	help := []string{
		a.cmd("sync"),
		a.cmd("conversations --unread-only"),
		a.cmd("messages <cid> --limit 20"),
		a.cmd(`search "<关键词>"`),
	}
	o.Fields = append(o.Fields, field("help", help))
	return emitTOON(o)
}

func formatMS(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
}

func truncateRunes(s string, limit int) (string, bool) {
	r := []rune(s)
	if len(r) <= limit {
		return s, false
	}
	return string(r[:limit]) + fmt.Sprintf("... (已截断，共 %d 字)", len(r)), true
}

func parseFieldSet(raw string, legal []string) (map[string]bool, bool, error) {
	legalSet := map[string]bool{}
	for _, f := range legal {
		legalSet[f] = true
	}
	sel := map[string]bool{}
	all := false
	for _, tok := range strings.Split(raw, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if tok == "all" {
			all = true
			continue
		}
		if !legalSet[tok] {
			return nil, false, fmt.Errorf("--fields 包含不支持的字段；合法字段: %s, all", strings.Join(legal, ", "))
		}
		sel[tok] = true
	}
	return sel, all, nil
}

func appendUniqueStr(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func conversationKind(c reader.Conversation) string {
	switch {
	case c.IsBot:
		return "bot"
	case c.Type == "single":
		return "single"
	case c.IsProject:
		return "project"
	default:
		return "group"
	}
}

func unreadKind(u reader.UnreadConversation) string {
	switch {
	case u.IsBot:
		return "bot"
	case u.Type == "single":
		return "single"
	case u.IsProject:
		return "project"
	default:
		return "group"
	}
}

func countValue(total, printed int) any {
	if printed != total {
		return fmt.Sprintf("%d of %d total", printed, total)
	}
	return total
}

func parseIntArg(s string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("mid 需要正整数")
	}
	if n <= 0 {
		return 0, fmt.Errorf("mid 需要正整数")
	}
	return n, nil
}
