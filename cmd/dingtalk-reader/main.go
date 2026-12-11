package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/CNife/dingtalk-reader-cli/internal/reader"
	"github.com/CNife/dingtalk-reader-cli/internal/vault"
)

const version = "0.1.0"

const (
	exitOK         = 0
	exitError      = 1
	exitUsage      = 2
	exitNoSnapshot = 3
)

var errNoSnapshot = errors.New("尚未同步：请先运行 dingtalk-reader sync，或为本次命令加 --sync")

const usageText = `dingtalk-reader — 只读钉钉消息读取 CLI

用法:
  dingtalk-reader sync [--force]
  dingtalk-reader conversations [--keyword K] [--type single|group] [--unread-only] [--limit N] [--offset N] [--sync]
  dingtalk-reader messages <cid> [--date D | --from D --to D] [--limit N] [--offset N] [--sync]
  dingtalk-reader search <query> [--cid CID] [--from D --to D] [--limit N] [--offset N] [--sync]
  dingtalk-reader version

日期 D 可为 YYYY-MM-DD、today、yesterday、-N（N 天前）。
--limit 默认 50，0 表示不限制；messages 的 --offset 0 是最近一页，向更早翻页。
读取命令默认使用已有快照；加 --sync 先刷新快照。

全局参数:
  --data DIR           数据目录（默认 $DINGTALK_READER_DATA 或 ~/.local/share/dingtalk-reader-cli）
  --dingtalk-dir DIR   钉钉账号目录（默认自动查找，可用 DINGTALK_DIR）
  --uid UID            钉钉数字 UID（默认自动识别，可用 DINGTALK_UID）
  --format json|text   输出格式（默认 json）
  -v                   输出调试日志到 stderr

退出码: 0 成功，1 运行错误，2 参数错误，3 尚无快照
`

type globals struct {
	data        string
	dingtalkDir string
	uid         string
	format      string
	verbose     bool
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if special, ok := leadingSpecial(args); ok {
		switch special {
		case "help":
			fmt.Print(usageText)
			return exitOK
		case "version":
			fmt.Println(version)
			return exitOK
		}
	}
	cmd, rest := splitCommand(args)
	switch cmd {
	case "help":
		fmt.Print(usageText)
		return exitOK
	case "version":
		fmt.Println(version)
		return exitOK
	case "sync":
		return commandSync(rest)
	case "conversations":
		return commandConversations(rest)
	case "messages":
		return commandMessages(rest)
	case "search":
		return commandSearch(rest)
	case "":
		fmt.Fprint(os.Stderr, usageText)
		return exitUsage
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", cmd)
		fmt.Fprint(os.Stderr, usageText)
		return exitUsage
	}
}

var valueFlags = map[string]bool{
	"data": true, "dingtalk-dir": true, "uid": true, "format": true,
	"keyword": true, "type": true, "limit": true, "offset": true,
	"date": true, "from": true, "to": true, "cid": true,
}

func leadingSpecial(args []string) (string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" || !strings.HasPrefix(a, "-") || a == "-" {
			return "", false
		}
		switch a {
		case "-h", "--help":
			return "help", true
		case "-version", "--version":
			return "version", true
		}
		name := strings.TrimLeft(a, "-")
		if strings.ContainsRune(name, '=') {
			continue
		}
		if valueFlags[name] {
			i++
		}
	}
	return "", false
}

func splitCommand(args []string) (string, []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if i+1 >= len(args) {
				return "", nil
			}
			rest := append([]string{}, args[:i]...)
			rest = append(rest, args[i+2:]...)
			return args[i+1], rest
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			rest := append([]string{}, args[:i]...)
			rest = append(rest, args[i+1:]...)
			return a, rest
		}
		name := strings.TrimLeft(a, "-")
		if j := strings.IndexByte(name, '='); j >= 0 {
			continue
		}
		if valueFlags[name] {
			i++
		}
	}
	return "", args
}

func newFlagSet(name string, g *globals) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&g.data, "data", g.data, "")
	fs.StringVar(&g.dingtalkDir, "dingtalk-dir", g.dingtalkDir, "")
	fs.StringVar(&g.uid, "uid", g.uid, "")
	fs.StringVar(&g.format, "format", g.format, "")
	fs.BoolVar(&g.verbose, "v", g.verbose, "")
	return fs
}

var errVersion = errors.New("version")

func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	var flagArgs, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}
		if a == "-version" || a == "--version" {
			return nil, errVersion
		}
		flagArgs = append(flagArgs, a)
		name := strings.TrimLeft(a, "-")
		if strings.ContainsRune(name, '=') {
			continue
		}
		if valueFlags[name] && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	return positional, nil
}

func openVault(g *globals) (*vault.Vault, error) {
	level := slog.LevelWarn
	if g.verbose {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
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
	return vault.Open(vault.Options{DataDir: data, DingTalkDir: dir, UID: uid})
}

func validateFormat(g *globals) error {
	if g.format == "" {
		g.format = "json"
	}
	if g.format != "json" && g.format != "text" {
		return fmt.Errorf("--format 只能是 json 或 text")
	}
	return nil
}

func commandSync(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("sync", g)
	force := fs.Bool("force", false, "")
	positionals, err := parseFlags(fs, args)
	if err != nil {
		return usageError(err)
	}
	if err := validateFormat(g); err != nil {
		return usageError(err)
	}
	if len(positionals) > 0 {
		return usageError(fmt.Errorf("sync 不接受参数: %s", strings.Join(positionals, " ")))
	}
	v, err := openVault(g)
	if err != nil {
		return fail(err)
	}
	res, err := v.Sync(*force)
	if err != nil {
		return fail(err)
	}
	if g.format == "text" {
		printSyncText(res)
		return exitOK
	}
	return outputJSON(res)
}

func printSyncText(res *vault.SyncResult) {
	if res.Skipped {
		fmt.Printf("已跳过：钉钉数据未变化（%dms）\n", res.DurationMS)
	} else {
		fmt.Printf("同步完成：耗时 %dms，WAL %d 帧\n", res.DurationMS, res.WALFrames)
	}
	if res.LatestMessageAt != "" {
		fmt.Printf("最新消息：%s\n", res.LatestMessageAt)
	} else {
		fmt.Println("最新消息：无")
	}
	fmt.Printf("会话 %d 个，用户 %d 个\n", res.Conversations, res.Users)
}

func commandConversations(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("conversations", g)
	keyword := fs.String("keyword", "", "")
	typ := fs.String("type", "", "")
	unreadOnly := fs.Bool("unread-only", false, "")
	limit := fs.Int("limit", 50, "")
	offset := fs.Int("offset", 0, "")
	refresh := fs.Bool("sync", false, "")
	positionals, err := parseFlags(fs, args)
	if err != nil {
		return usageError(err)
	}
	if err := validateFormat(g); err != nil {
		return usageError(err)
	}
	if len(positionals) > 0 {
		return usageError(fmt.Errorf("conversations 不接受位置参数: %s", strings.Join(positionals, " ")))
	}
	if *typ != "" && *typ != "single" && *typ != "group" {
		return usageError(fmt.Errorf("--type 只能是 single 或 group"))
	}
	if *limit < 0 || *offset < 0 {
		return usageError(fmt.Errorf("--limit 和 --offset 不能为负数"))
	}
	v, err := openVault(g)
	if err != nil {
		return fail(err)
	}
	r, code := openReader(g, v, *refresh)
	if r == nil {
		return code
	}
	defer r.Close()
	total, convs, err := r.Conversations(reader.ConvQuery{Keyword: *keyword, Type: *typ, UnreadOnly: *unreadOnly, Limit: *limit, Offset: *offset})
	if err != nil {
		return fail(err)
	}
	if g.format == "text" {
		for _, c := range convs {
			fmt.Println(conversationLine(c))
		}
		return exitOK
	}
	return outputJSON(struct {
		Total         int                   `json:"total"`
		Conversations []reader.Conversation `json:"conversations"`
	}{total, convs})
}

func conversationLine(c reader.Conversation) string {
	var b strings.Builder
	if c.IsTop {
		b.WriteString("★ ")
	} else {
		b.WriteString("  ")
	}
	switch {
	case c.Type == "single":
		b.WriteString("单聊")
	case c.IsProject:
		b.WriteString("项目群")
	default:
		b.WriteString("群聊")
	}
	b.WriteString("「" + c.Title + "」")
	if c.Type == "group" {
		fmt.Fprintf(&b, " %d人", c.MemberCount)
	}
	if c.UnreadCount > 0 {
		fmt.Fprintf(&b, " 未读%d", c.UnreadCount)
	}
	if c.IsBot {
		b.WriteString(" [机器人]")
	}
	if c.LastModifyAt != "" {
		b.WriteString(" " + c.LastModifyAt)
	}
	b.WriteString(" cid=" + c.CID)
	return b.String()
}

func commandMessages(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("messages", g)
	date := fs.String("date", "", "")
	from := fs.String("from", "", "")
	to := fs.String("to", "", "")
	limit := fs.Int("limit", 50, "")
	offset := fs.Int("offset", 0, "")
	refresh := fs.Bool("sync", false, "")
	positionals, err := parseFlags(fs, args)
	if err != nil {
		return usageError(err)
	}
	if err := validateFormat(g); err != nil {
		return usageError(err)
	}
	if len(positionals) != 1 {
		return usageError(fmt.Errorf("messages 需要一个会话 cid"))
	}
	if *date != "" && (*from != "" || *to != "") {
		return usageError(fmt.Errorf("--date 与 --from/--to 不能同时使用"))
	}
	if *limit < 0 || *offset < 0 {
		return usageError(fmt.Errorf("--limit 和 --offset 不能为负数"))
	}
	v, err := openVault(g)
	if err != nil {
		return fail(err)
	}
	r, code := openReader(g, v, *refresh)
	if r == nil {
		return code
	}
	defer r.Close()
	total, msgs, err := r.Messages(positionals[0], reader.Query{Date: *date, From: *from, To: *to, Limit: *limit, Offset: *offset})
	if err != nil {
		if errors.Is(err, reader.ErrInvalidQuery) {
			return parameterError(err)
		}
		return fail(err)
	}
	if g.format == "text" {
		for _, m := range msgs {
			fmt.Println(messageLine(m, false))
		}
		return exitOK
	}
	return outputJSON(struct {
		Total    int              `json:"total"`
		Messages []reader.Message `json:"messages"`
	}{total, msgs})
}

func commandSearch(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("search", g)
	cid := fs.String("cid", "", "")
	from := fs.String("from", "", "")
	to := fs.String("to", "", "")
	limit := fs.Int("limit", 50, "")
	offset := fs.Int("offset", 0, "")
	refresh := fs.Bool("sync", false, "")
	positionals, err := parseFlags(fs, args)
	if err != nil {
		return usageError(err)
	}
	if err := validateFormat(g); err != nil {
		return usageError(err)
	}
	if len(positionals) != 1 {
		return usageError(fmt.Errorf("search 需要一个搜索词"))
	}
	if strings.TrimSpace(positionals[0]) == "" {
		return usageError(fmt.Errorf("搜索词不能为空"))
	}
	if *limit < 0 || *offset < 0 {
		return usageError(fmt.Errorf("--limit 和 --offset 不能为负数"))
	}
	v, err := openVault(g)
	if err != nil {
		return fail(err)
	}
	r, code := openReader(g, v, *refresh)
	if r == nil {
		return code
	}
	defer r.Close()
	total, msgs, err := r.Search(positionals[0], reader.Query{CID: *cid, From: *from, To: *to, Limit: *limit, Offset: *offset})
	if err != nil {
		if errors.Is(err, reader.ErrInvalidQuery) {
			return parameterError(err)
		}
		return fail(err)
	}
	if g.format == "text" {
		for _, m := range msgs {
			fmt.Println(messageLine(m, true))
		}
		return exitOK
	}
	return outputJSON(struct {
		Total    int              `json:"total"`
		Messages []reader.Message `json:"messages"`
	}{total, msgs})
}

func openReader(g *globals, v *vault.Vault, refresh bool) (*reader.Reader, int) {
	if refresh {
		if _, err := v.Sync(false); err != nil {
			return nil, fail(err)
		}
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		path, uid, err := v.Current()
		if err != nil {
			if os.IsNotExist(err) && attempt == 0 {
				fmt.Fprintln(os.Stderr, "错误:", errNoSnapshot)
				return nil, exitNoSnapshot
			}
			lastErr = err
			continue
		}
		if explicit := v.ExplicitUID(); explicit != "" && explicit != uid {
			return nil, fail(errors.New("指定的 UID 与现有快照不一致，请先运行 sync"))
		}
		r, err := reader.Open(path, uid)
		if err == nil {
			return r, exitOK
		}
		lastErr = err
	}
	return nil, fail(lastErr)
}

func messageLine(m reader.Message, withConv bool) string {
	sender := m.SenderName
	if m.IsMine {
		sender = "我"
	}
	if sender == "" {
		sender = "未知"
	}
	var b strings.Builder
	if withConv {
		b.WriteString("[" + m.ConversationTitle + "] ")
	}
	b.WriteString(m.CreatedAtStr)
	if m.IsSystem {
		b.WriteString(" [系统]")
	}
	b.WriteString(" ")
	b.WriteString(sender + ": ")
	if m.MentionsMe && !m.IsMine {
		b.WriteString("【@我】")
	}
	b.WriteString(displayText(m))
	if withConv {
		b.WriteString(" cid=" + m.CID)
	}
	return b.String()
}

func displayText(m reader.Message) string {
	t := m.Text
	var files []string
	for _, a := range m.Attachments {
		if a.Filename != "" {
			files = append(files, fileText(a))
		}
	}
	if own := m.OwnText(); own != "" {
		rendered := own
		if m.ImageInfo != nil {
			rendered = renderImages(rendered, m.ImageInfo.Images)
		}
		if len(files) > 0 {
			rendered = strings.Replace(rendered, "[文件]", strings.Join(files, " "), 1)
		}
		if rendered != own {
			if i := strings.LastIndex(t, own); i >= 0 {
				t = t[:i] + rendered + t[i+len(own):]
			}
		}
	} else if len(files) > 0 {
		if strings.TrimSpace(t) == "" {
			t = strings.Join(files, " ")
		} else {
			t += "\n" + strings.Join(files, " ")
		}
	}
	for uid, name := range m.AtIDs {
		if name != "" {
			t = strings.ReplaceAll(t, "@"+uid, "@"+name)
		}
	}
	t = strings.Join(strings.Fields(t), " ")
	if strings.TrimSpace(t) == "" {
		t = "[" + m.ContentTypeName + "]"
	}
	return t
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

func outputJSON(v any) int {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		return exitError
	}
	return exitOK
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "错误:", err)
	return exitError
}

func parameterError(err error) int {
	fmt.Fprintln(os.Stderr, "错误:", err)
	return exitUsage
}

func usageError(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(usageText)
		return exitOK
	}
	if errors.Is(err, errVersion) {
		fmt.Println(version)
		return exitOK
	}
	fmt.Fprintln(os.Stderr, "错误:", err)
	fmt.Fprint(os.Stderr, "\n"+usageText)
	return exitUsage
}
