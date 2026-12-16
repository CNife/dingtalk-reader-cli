package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/reader"
	"github.com/CNife/dingtalk-reader-cli/internal/vault"
)

const (
	exitOK         = 0
	exitError      = 1
	exitUsage      = 2
	exitNoSnapshot = 3
)

var errNoSnapshot = errors.New("尚未同步：请先运行 dingtalk-reader sync，或为本次命令加 --sync")

const timeHelp = `时间格式 T:
  YYYY-MM-DD            整日（如 2026-12-11）
  today / yesterday     今天 / 昨天
  -N                    N 天前（如 -7）
  YYYY-MM-DD HH:MM      精确到分钟（如 2026-12-11 14:30）
  RFC3339               带时区（如 2026-12-11T14:30:00+08:00）
  -2h / -30m            相对现在的小时 / 分钟

时间区间含起点、不含终点；纯日期的 --to 表示该日结束（次日 0 点）。`

const globalHelp = `全局参数:
  --data DIR           数据目录（默认 $DINGTALK_READER_DATA 或 ~/.local/share/dingtalk-reader-cli）
  --dingtalk-dir DIR   钉钉账号目录（默认自动查找，可用 DINGTALK_DIR）
  --uid UID            钉钉数字 UID（默认自动识别，可用 DINGTALK_UID）
  --format json|text   输出格式（默认 json）
  -v                   输出调试日志到 stderr
  -h, --help           查看帮助

退出码: 0 成功，1 运行错误，2 参数错误，3 尚无快照`

const rootUsage = `dingtalk-reader — 只读钉钉消息读取 CLI

用法:
  dingtalk-reader <命令> [参数]

命令:
  sync          解密最新钉钉数据，生成只读明文快照
  status        查看当前快照路径、账号、同步时间与统计
  conversations 列出会话（关键词、未读、待回复、项目群等过滤）
  unread        未读会话与最近未读正文速览
  contacts      搜索联系人（姓名、昵称、拼音、别名）
  members       列出群成员、群昵称与发言次数
  messages      读取消息：单会话或跨会话消息流，可跳转上下文
  search        全库搜索（多词 AND、引号短语）
  version       输出版本
  help [命令]   查看帮助

每个子命令都支持 --help，包含完整参数、时间格式与示例。

` + timeHelp + `

` + globalHelp + `

常见组合:
  dingtalk-reader sync
  dingtalk-reader conversations --unread-only --format text
  dingtalk-reader unread --max-messages 5
  dingtalk-reader messages --date today --limit 20
  dingtalk-reader messages g1 --around 12345 --context 3
  dingtalk-reader search "部署 失败" --from -7 --format text
`

const syncUsage = `用法:
  dingtalk-reader sync [--force]

把钉钉账号目录中的加密 dingtalk.db 与 WAL 解密为不可变明文快照。
账号目录与 UID 未显式指定时自动发现；源库大小和修改时间未变化时跳过解密
（输出 skipped: true）。--force 强制重建快照，仅在怀疑快照异常时使用。
绝不写入钉钉源目录。

参数:
  --force   忽略指纹短路，强制重建快照

示例:
  dingtalk-reader sync
  dingtalk-reader sync --force

` + globalHelp + `
`

const statusUsage = `用法:
  dingtalk-reader status

只读查看当前快照：快照路径、账号 UID、同步时间、最新消息时间，以及
会话、用户与消息计数。不加 --sync，不访问钉钉源库。

示例:
  dingtalk-reader status
  dingtalk-reader status --format text

` + globalHelp + `
`

const versionUsage = `用法:
  dingtalk-reader version [参数]

输出版本号，默认输出单行版本号。

参数:
  -v                   输出详细版本信息（版本、commit、构建时间与 Go 版本）
  --format json        输出 JSON 对象（version、commit、date、go_version、dirty）

示例:
  dingtalk-reader version
  dingtalk-reader version -v
  dingtalk-reader version --format json
  dingtalk-reader version --help

` + globalHelp + `
`

const conversationsUsage = `用法:
  dingtalk-reader conversations [参数]

列出会话，默认置顶优先、再按最后活跃时间倒序。

参数:
  --keyword K          关键词；匹配会话名、cid，单聊还匹配对方姓名、昵称、拼音与别名
  --type single|group  只列单聊或群聊
  --project-only       只列项目群
  --no-bots            排除机器人会话
  --unread-only        只列桌面端未读数大于 0 的会话
  --awaiting-reply     只列等待我回复的会话：
                         单聊：最后一条可见消息来自对方
                         群聊：最近一次单独 @我 之后我尚未发言
                         默认跳过机器人、卡片/系统消息、我已表情回应的消息，
                         且只看 --awaiting-since 之后的消息
  --awaiting-since T   待回复的时间下限，默认 -7（最近 7 天）；all 表示不限
  --no-top             忽略置顶排序，全部按最后活跃时间倒序
  --active-since T     只列 T 之后有活动的会话
  --include-archived   包含已归档会话（默认排除）
  --limit N            默认 50，0 表示不限制
  --offset N           默认 0
  --sync               先同步再读

示例:
  dingtalk-reader conversations --keyword 项目 --type group
  dingtalk-reader conversations --awaiting-reply --format text
  dingtalk-reader conversations --unread-only --no-bots
  dingtalk-reader conversations --project-only --active-since -7

` + timeHelp + `

` + globalHelp + `
`

const unreadUsage = `用法:
  dingtalk-reader unread [参数]

列出桌面端未读数大于 0 的会话，并给出每个会话最近 N 条未读的他人消息正文。
排序：@我 > 单聊 > 群聊 > 机器人，同级按最后活跃时间倒序。
未读计数会被桌面端清零；需要不依赖计数的「待回复」请用
conversations --awaiting-reply。

参数:
  --max-messages N   每个会话最多返回的未读正文条数，默认 5
  --no-bots          排除机器人会话
  --sync             先同步再读

示例:
  dingtalk-reader unread
  dingtalk-reader unread --max-messages 10 --format text

` + globalHelp + `
`

const contactsUsage = `用法:
  dingtalk-reader contacts [QUERY] [参数]

搜索联系人，返回 uid、姓名、别名、单聊 cid 与共同群。
QUERY 可匹配姓名、昵称、拼音、别名或 uid；省略时列出联系人。

参数:
  --no-bots          排除机器人
  --limit N          默认 50，0 表示不限制
  --sync             先同步再读

示例:
  dingtalk-reader contacts 张三
  dingtalk-reader contacts zhang --format text
  dingtalk-reader contacts --limit 200

` + globalHelp + `
`

const membersUsage = `用法:
  dingtalk-reader members <cid> [参数]

列出群成员：uid、姓名、群昵称、角色、是否群主与历史发言次数。
成员来源包括群昵称表、群主、成员扩展与历史消息发送者。

参数:
  --keyword K        过滤姓名、昵称、别名、群昵称或 uid
  --limit N          默认 100，0 表示不限制
  --sync             先同步再读

示例:
  dingtalk-reader members g1
  dingtalk-reader members g1 --keyword 张 --format text

` + globalHelp + `
`

const messagesUsage = `用法:
  dingtalk-reader messages [<cid>] [参数]

读取消息。给出 <cid> 时读取该会话，按时间正序，--offset 0 是最近一页，
继续翻页向更早移动。省略 <cid> 时跨全部会话拉取时间窗内最近的消息，
按时间倒序（最新在前），--offset 0 同样是最新一页；可用 --group-by-conv
按会话分组，组内消息仍是最新在前。

参数:
  --date D            指定某一天（仅日期）
  --from T            起始时间（含）
  --to T              结束时间（不含）
  --sender S          发送者姓名、别名、昵称、拼音或 UID
  --mentions-me       只看 @我 的消息
  --mentions-all      只看 @所有人 的消息
  --around MID        以指定消息为中心取前后上下文，必须同时给出 <cid>
  --context N         --around 的前后条数，默认 5，0 表示只取该条
  --no-bots           排除机器人会话与机器人发送的消息
  --group-by-conv     按会话分组（跨会话时尤其有用）：
                         单聊 > 有 @我 的群 > 我参与发言的群 > 项目群 > 普通群，
                         同级按组内最新消息时间倒序
  --include-recalled  包含已撤回消息（默认过滤）
  --limit N           默认 50，0 表示不限制
  --offset N          默认 0
  --sync              先同步再读

--date 与 --from/--to 互斥；--around 与 --date/--from/--to/--sender/
--mentions-me/--mentions-all/--group-by-conv 互斥，且不应用 --limit/--offset。

` + timeHelp + `

` + globalHelp + `

示例:
  dingtalk-reader messages g1 --date 2026-12-11
  dingtalk-reader messages g1 --from -2h --format text
  dingtalk-reader messages --from today --mentions-me
  dingtalk-reader messages --group-by-conv --limit 100
  dingtalk-reader messages g1 --around 12345 --context 3
`

const searchUsage = `用法:
  dingtalk-reader search <词...> [参数]

全库搜索消息正文、卡片、引用原文、合并转发摘要、名片与附件描述。
多个参数按 AND 匹配；用引号包住的一个参数表示精确短语。例如
search 部署 失败 匹配同时包含「部署」和「失败」的消息；
search "部署 失败" 只匹配连续出现「部署 失败」的消息。
结果按时间倒序，并在 JSON（mid）与 text（[#mid]）中明确标出消息 id。

参数:
  --cid CID           只搜指定会话
  --type single|group 只搜单聊或群聊
  --no-bots           排除机器人会话与机器人发送的消息
  --from T            起始时间（含）
  --to T              结束时间（不含）
  --sender S          发送者姓名、别名、昵称、拼音或 UID
  --mentions-me       只看 @我 的消息
  --include-recalled  包含已撤回消息（默认过滤）
  --limit N           默认 50，0 表示不限制
  --offset N          默认 0
  --sync              先同步再读

` + timeHelp + `

` + globalHelp + `

示例:
  dingtalk-reader search 部署 失败
  dingtalk-reader search "部署 失败" --from -7 --format text
  dingtalk-reader search 周报 --cid g1 --sender 张三
  dingtalk-reader search 上线 --type group --mentions-me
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
			fmt.Print(rootUsage)
			return exitOK
		case "version":
			fmt.Println(currentVersion().Version)
			return exitOK
		}
	}
	cmd, rest := splitCommand(args)
	switch cmd {
	case "help":
		return commandHelp(rest)
	case "version":
		return commandVersion(rest)
	case "sync":
		return commandSync(rest)
	case "status":
		return commandStatus(rest)
	case "conversations":
		return commandConversations(rest)
	case "unread":
		return commandUnread(rest)
	case "contacts":
		return commandContacts(rest)
	case "members":
		return commandMembers(rest)
	case "messages":
		return commandMessages(rest)
	case "search":
		return commandSearch(rest)
	case "":
		fmt.Fprint(os.Stderr, rootUsage)
		return exitUsage
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", cmd)
		fmt.Fprint(os.Stderr, rootUsage)
		return exitUsage
	}
}

func commandHelp(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(rootUsage)
		return exitOK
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
	}
	usage, ok := usages[strings.TrimSpace(args[0])]
	if !ok {
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", args[0])
		fmt.Fprint(os.Stderr, rootUsage)
		return exitUsage
	}
	fmt.Print(usage)
	return exitOK
}

func commandVersion(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("version", g)
	positionals, err := parseFlags(fs, args)
	if err != nil {
		return usageError(versionUsage, err)
	}
	formatSet := false
	formatValue := ""
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "format" {
			formatSet = true
			formatValue = g.format
		}
	})
	if err := validateFormat(g); err != nil {
		return usageError(versionUsage, err)
	}
	if len(positionals) > 0 {
		return usageError(versionUsage, fmt.Errorf("version 不接受参数: %s", strings.Join(positionals, " ")))
	}
	info := currentVersion()
	if formatSet && formatValue == "json" {
		return outputJSON(info)
	}
	if g.verbose {
		fmt.Println(formatVersion(info))
		return exitOK
	}
	fmt.Println(info.Version)
	return exitOK
}

var valueFlags = map[string]bool{
	"data": true, "dingtalk-dir": true, "uid": true, "format": true,
	"keyword": true, "type": true, "limit": true, "offset": true,
	"date": true, "from": true, "to": true, "cid": true, "sender": true,
	"around": true, "context": true, "max-messages": true, "active-since": true, "awaiting-since": true,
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
	return openVaultMode(g, false)
}

func openVaultReadOnly(g *globals) (*vault.Vault, error) {
	return openVaultMode(g, true)
}

func openVaultMode(g *globals, readOnly bool) (*vault.Vault, error) {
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
	if readOnly {
		return vault.OpenReadOnly(vault.Options{DataDir: data, DingTalkDir: dir, UID: uid})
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
		return usageError(syncUsage, err)
	}
	if err := validateFormat(g); err != nil {
		return usageError(syncUsage, err)
	}
	if len(positionals) > 0 {
		return usageError(syncUsage, fmt.Errorf("sync 不接受参数: %s", strings.Join(positionals, " ")))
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

type statusResult struct {
	Snapshot          string `json:"snapshot"`
	UID               string `json:"uid"`
	SyncedAt          string `json:"synced_at,omitempty"`
	SyncedAtMS        int64  `json:"synced_at_ms,omitempty"`
	LatestMessageAt   string `json:"latest_message_at,omitempty"`
	LatestMessageTime int64  `json:"latest_message_time"`
	Conversations     int    `json:"conversations"`
	Users             int    `json:"users"`
	Messages          int64  `json:"messages"`
}

func commandStatus(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("status", g)
	return runQuery(queryRun{
		g: g, usage: statusUsage, fs: fs, args: args, readOnly: true,
		validate: func(positionals []string) error {
			if len(positionals) > 0 {
				return fmt.Errorf("status 不接受参数: %s", strings.Join(positionals, " "))
			}
			return nil
		},
		query: func(s *querySession) (any, func(), error) {
			st := s.r.Stats()
			synced := s.v.SyncedAt()
			out := statusResult{
				Snapshot: s.path, UID: s.uid, SyncedAt: formatMS(synced), SyncedAtMS: synced,
				LatestMessageAt: st.LatestMessageAt, LatestMessageTime: st.LatestMessageTime,
				Conversations: st.Conversations, Users: st.Users, Messages: st.Messages,
			}
			return out, func() {
				fmt.Println("快照:", out.Snapshot)
				fmt.Println("账号:", out.UID)
				if out.SyncedAt != "" {
					fmt.Println("同步时间:", out.SyncedAt)
				}
				if out.LatestMessageAt != "" {
					fmt.Println("最新消息:", out.LatestMessageAt)
				} else {
					fmt.Println("最新消息: 无")
				}
				fmt.Printf("会话 %d 个，用户 %d 个，消息 %d 条\n", out.Conversations, out.Users, out.Messages)
			}, nil
		},
	})
}

func commandConversations(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("conversations", g)
	keyword := fs.String("keyword", "", "")
	typ := fs.String("type", "", "")
	projectOnly := fs.Bool("project-only", false, "")
	noBots := fs.Bool("no-bots", false, "")
	unreadOnly := fs.Bool("unread-only", false, "")
	awaiting := fs.Bool("awaiting-reply", false, "")
	awaitingSince := fs.String("awaiting-since", "", "")
	noTop := fs.Bool("no-top", false, "")
	activeSince := fs.String("active-since", "", "")
	includeArchived := fs.Bool("include-archived", false, "")
	limit := fs.Int("limit", 50, "")
	offset := fs.Int("offset", 0, "")
	refresh := fs.Bool("sync", false, "")
	return runQuery(queryRun{
		g: g, usage: conversationsUsage, fs: fs, args: args, refresh: refresh,
		validate: func(positionals []string) error {
			if len(positionals) > 0 {
				return fmt.Errorf("conversations 不接受位置参数: %s", strings.Join(positionals, " "))
			}
			awaitingSinceSet := false
			fs.Visit(func(f *flag.Flag) {
				if f.Name == "awaiting-since" {
					awaitingSinceSet = true
				}
			})
			if awaitingSinceSet {
				if err := reader.ValidateAwaitingSince(*awaitingSince); err != nil {
					return err
				}
			}
			if *typ != "" && *typ != "single" && *typ != "group" {
				return fmt.Errorf("--type 只能是 single 或 group")
			}
			if *limit < 0 || *offset < 0 {
				return fmt.Errorf("--limit 和 --offset 不能为负数")
			}
			return nil
		},
		query: func(s *querySession) (any, func(), error) {
			total, convs, err := s.r.Conversations(reader.ConvQuery{
				Keyword: *keyword, Type: *typ, UnreadOnly: *unreadOnly, AwaitingReply: *awaiting,
				AwaitingSince: *awaitingSince,
				NoTop:         *noTop, NoBots: *noBots, ProjectOnly: *projectOnly, ActiveSince: *activeSince,
				IncludeArchived: *includeArchived, Limit: *limit, Offset: *offset,
			})
			if err != nil {
				return nil, nil, err
			}
			result := struct {
				Total         int                   `json:"total"`
				Conversations []reader.Conversation `json:"conversations"`
			}{total, convs}
			return result, func() {
				for _, c := range convs {
					fmt.Println(conversationLine(c))
					if c.Awaiting != nil {
						fmt.Printf("    ↳ 待回复 %s %s: %s\n", c.Awaiting.LastSender, c.Awaiting.LastAt, c.Awaiting.LastText)
					}
				}
			}, nil
		},
	})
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
	case c.Type == "group":
		b.WriteString("群聊")
	default:
		b.WriteString(c.Type)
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
	if c.IsArchived {
		b.WriteString(" [归档]")
	}
	if c.Awaiting != nil {
		b.WriteString(" [待回复]")
	}
	if c.LastModifyAt != "" {
		b.WriteString(" " + c.LastModifyAt)
	}
	b.WriteString(" cid=" + c.CID)
	return b.String()
}

func commandUnread(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("unread", g)
	maxMessages := fs.Int("max-messages", 5, "")
	noBots := fs.Bool("no-bots", false, "")
	refresh := fs.Bool("sync", false, "")
	return runQuery(queryRun{
		g: g, usage: unreadUsage, fs: fs, args: args, refresh: refresh,
		validate: func(positionals []string) error {
			if len(positionals) > 0 {
				return fmt.Errorf("unread 不接受位置参数: %s", strings.Join(positionals, " "))
			}
			if *maxMessages < 0 {
				return fmt.Errorf("--max-messages 不能为负数")
			}
			return nil
		},
		query: func(s *querySession) (any, func(), error) {
			list, err := s.r.Unread(*maxMessages, *noBots)
			if err != nil {
				return nil, nil, err
			}
			result := struct {
				Total         int                         `json:"total"`
				Conversations []reader.UnreadConversation `json:"conversations"`
			}{len(list), list}
			return result, func() {
				for _, u := range list {
					fmt.Println(unreadLine(u))
					for _, m := range u.Messages {
						fmt.Println("    " + messageLine(m, false, false))
					}
				}
			}, nil
		},
	})
}

func unreadLine(u reader.UnreadConversation) string {
	kind := "群聊"
	if u.Type == "single" {
		kind = "单聊"
	} else if u.IsProject {
		kind = "项目群"
	}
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
	line := fmt.Sprintf("%s「%s」未读%d %s cid=%s", kind, u.Title, u.Unread, u.LastAt, u.CID)
	if len(flags) > 0 {
		line += " [" + strings.Join(flags, " ") + "]"
	}
	return line
}

func commandContacts(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("contacts", g)
	noBots := fs.Bool("no-bots", false, "")
	limit := fs.Int("limit", 50, "")
	refresh := fs.Bool("sync", false, "")
	query := ""
	return runQuery(queryRun{
		g: g, usage: contactsUsage, fs: fs, args: args, refresh: refresh,
		validate: func(positionals []string) error {
			if len(positionals) > 1 {
				return fmt.Errorf("contacts 最多接受一个查询词")
			}
			if *limit < 0 {
				return fmt.Errorf("--limit 不能为负数")
			}
			if len(positionals) == 1 {
				query = positionals[0]
			}
			return nil
		},
		query: func(s *querySession) (any, func(), error) {
			list := s.r.Contacts(query, *noBots, *limit)
			result := struct {
				Total    int                  `json:"total"`
				Contacts []reader.ContactItem `json:"contacts"`
			}{len(list), list}
			return result, func() {
				for _, c := range list {
					fmt.Println(contactLine(c))
				}
			}, nil
		},
	})
}

func contactLine(c reader.ContactItem) string {
	var b strings.Builder
	b.WriteString(c.Name)
	if c.Alias != "" {
		b.WriteString(" 别名:" + c.Alias)
	}
	b.WriteString(" uid=" + fmt.Sprint(c.UID))
	if c.SingleCID != "" {
		b.WriteString(" 单聊=" + c.SingleCID)
	}
	if len(c.Groups) > 0 {
		titles := make([]string, 0, len(c.Groups))
		for _, g := range c.Groups {
			titles = append(titles, g.Title)
		}
		b.WriteString(" 共同群:" + strings.Join(titles, ","))
	}
	return b.String()
}

func commandMembers(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("members", g)
	keyword := fs.String("keyword", "", "")
	limit := fs.Int("limit", 100, "")
	refresh := fs.Bool("sync", false, "")
	cid := ""
	return runQuery(queryRun{
		g: g, usage: membersUsage, fs: fs, args: args, refresh: refresh,
		validate: func(positionals []string) error {
			if len(positionals) != 1 {
				return fmt.Errorf("members 需要一个群 cid")
			}
			if *limit < 0 {
				return fmt.Errorf("--limit 不能为负数")
			}
			cid = positionals[0]
			return nil
		},
		query: func(s *querySession) (any, func(), error) {
			list, err := s.r.Members(cid, *keyword, *limit)
			if err != nil {
				return nil, nil, err
			}
			result := struct {
				Total   int             `json:"total"`
				CID     string          `json:"cid"`
				Title   string          `json:"title"`
				Members []reader.Member `json:"members"`
			}{len(list), cid, s.r.ConvTitle(cid), list}
			return result, func() {
				for _, m := range list {
					fmt.Println(memberLine(m))
				}
			}, nil
		},
	})
}

func memberLine(m reader.Member) string {
	var b strings.Builder
	if m.IsOwner {
		b.WriteString("★ ")
	} else {
		b.WriteString("  ")
	}
	b.WriteString(m.Name)
	if m.GroupNick != "" && m.GroupNick != m.Name {
		b.WriteString("(" + m.GroupNick + ")")
	}
	if m.Role != "" {
		b.WriteString(" " + m.Role)
	}
	if m.IsBot {
		b.WriteString(" [机器人]")
	}
	b.WriteString(" uid=" + fmt.Sprint(m.UID))
	fmt.Fprintf(&b, " 发言%d", m.Messages)
	return b.String()
}

type messageGroup struct {
	CID       string           `json:"cid"`
	Title     string           `json:"title"`
	Type      string           `json:"type"`
	IsProject bool             `json:"is_project,omitempty"`
	IsBot     bool             `json:"is_bot,omitempty"`
	LastTime  int64            `json:"last_time"`
	Messages  []reader.Message `json:"messages"`
	rank      int
}

func commandMessages(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("messages", g)
	date := fs.String("date", "", "")
	from := fs.String("from", "", "")
	to := fs.String("to", "", "")
	sender := fs.String("sender", "", "")
	mentionsMe := fs.Bool("mentions-me", false, "")
	mentionsAll := fs.Bool("mentions-all", false, "")
	around := fs.Int64("around", 0, "")
	context := fs.Int("context", 5, "")
	noBots := fs.Bool("no-bots", false, "")
	groupByConv := fs.Bool("group-by-conv", false, "")
	includeRecalled := fs.Bool("include-recalled", false, "")
	limit := fs.Int("limit", 50, "")
	offset := fs.Int("offset", 0, "")
	refresh := fs.Bool("sync", false, "")
	cid := ""
	return runQuery(queryRun{
		g: g, usage: messagesUsage, fs: fs, args: args, refresh: refresh,
		validate: func(positionals []string) error {
			if len(positionals) > 1 {
				return fmt.Errorf("messages 最多接受一个会话 cid")
			}
			if len(positionals) == 1 {
				cid = positionals[0]
			}
			if *date != "" && (*from != "" || *to != "") {
				return fmt.Errorf("--date 与 --from/--to 不能同时使用")
			}
			if *limit < 0 || *offset < 0 {
				return fmt.Errorf("--limit 和 --offset 不能为负数")
			}
			if *context < 0 {
				return fmt.Errorf("--context 不能为负数")
			}
			if *around < 0 {
				return fmt.Errorf("--around 需要正整数 mid")
			}
			if *around != 0 {
				if cid == "" {
					return fmt.Errorf("--around 需要同时给出会话 cid")
				}
				if *date != "" || *from != "" || *to != "" || *sender != "" || *mentionsMe || *mentionsAll || *groupByConv {
					return fmt.Errorf("--around 不能与 --date/--from/--to/--sender/--mentions-me/--mentions-all/--group-by-conv 同时使用")
				}
			}
			return nil
		},
		query: func(s *querySession) (any, func(), error) {
			if *around != 0 {
				total, msgs, err := s.r.AroundRecalled(cid, *around, *context, *noBots, *includeRecalled)
				if err != nil {
					return nil, nil, err
				}
				result := struct {
					Total    int              `json:"total"`
					Around   int64            `json:"around"`
					Messages []reader.Message `json:"messages"`
				}{total, *around, msgs}
				return result, func() {
					for _, m := range msgs {
						line := messageLine(m, false, true)
						if m.ID == *around {
							line = "▶ " + line
						}
						fmt.Println(line)
					}
				}, nil
			}
			total, msgs, err := s.r.Messages(cid, reader.Query{
				Date: *date, From: *from, To: *to, Sender: *sender,
				MentionsMe: *mentionsMe, MentionsAll: *mentionsAll, NoBots: *noBots,
				IncludeRecalled: *includeRecalled,
				Limit:           *limit, Offset: *offset,
			})
			if err != nil {
				return nil, nil, err
			}
			if *groupByConv {
				groups := groupMessages(s.r, msgs)
				result := struct {
					Total  int            `json:"total"`
					Groups []messageGroup `json:"groups"`
				}{total, groups}
				return result, func() {
					for _, grp := range groups {
						fmt.Printf("[%s] %s %d条 cid=%s\n", groupKind(grp), grp.Title, len(grp.Messages), grp.CID)
						for _, m := range grp.Messages {
							fmt.Println("    " + messageLine(m, false, false))
						}
					}
				}, nil
			}
			result := struct {
				Total    int              `json:"total"`
				Messages []reader.Message `json:"messages"`
			}{total, msgs}
			return result, func() {
				for _, m := range msgs {
					fmt.Println(messageLine(m, cid == "", false))
				}
			}, nil
		},
	})
}

func groupKind(g messageGroup) string {
	switch {
	case g.Type == "single":
		return "单聊"
	case g.IsProject:
		return "项目群"
	default:
		return "群聊"
	}
}

func groupMessages(r *reader.Reader, msgs []reader.Message) []messageGroup {
	index := map[string]*messageGroup{}
	out := []messageGroup{}
	for _, m := range msgs {
		grp := index[m.CID]
		if grp == nil {
			c := r.Conversation(m.CID)
			grp = &messageGroup{CID: m.CID, Title: r.ConvTitle(m.CID), Messages: []reader.Message{}}
			if c != nil {
				grp.Type, grp.IsProject, grp.IsBot = c.Type, c.IsProject, c.IsBot
			}
			index[m.CID] = grp
		}
		grp.Messages = append(grp.Messages, m)
		if m.CreatedAt > grp.LastTime {
			grp.LastTime = m.CreatedAt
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
		if out[i].LastTime != out[j].LastTime {
			return out[i].LastTime > out[j].LastTime
		}
		return out[i].CID < out[j].CID
	})
	return out
}

func groupRank(r *reader.Reader, g messageGroup) int {
	if g.Type == "single" {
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
	if g.IsProject {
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

func commandSearch(args []string) int {
	g := &globals{format: "json"}
	fs := newFlagSet("search", g)
	cid := fs.String("cid", "", "")
	typ := fs.String("type", "", "")
	noBots := fs.Bool("no-bots", false, "")
	from := fs.String("from", "", "")
	to := fs.String("to", "", "")
	sender := fs.String("sender", "", "")
	mentionsMe := fs.Bool("mentions-me", false, "")
	includeRecalled := fs.Bool("include-recalled", false, "")
	limit := fs.Int("limit", 50, "")
	offset := fs.Int("offset", 0, "")
	refresh := fs.Bool("sync", false, "")
	var terms []string
	return runQuery(queryRun{
		g: g, usage: searchUsage, fs: fs, args: args, refresh: refresh,
		validate: func(positionals []string) error {
			if len(positionals) == 0 {
				return fmt.Errorf("search 需要一个搜索词")
			}
			terms = searchTerms(positionals)
			if len(terms) == 0 {
				return fmt.Errorf("搜索词不能为空")
			}
			if *typ != "" && *typ != "single" && *typ != "group" {
				return fmt.Errorf("--type 只能是 single 或 group")
			}
			if *limit < 0 || *offset < 0 {
				return fmt.Errorf("--limit 和 --offset 不能为负数")
			}
			return nil
		},
		query: func(s *querySession) (any, func(), error) {
			total, msgs, err := s.r.SearchTerms(terms, reader.Query{
				CID: *cid, Type: *typ, NoBots: *noBots, From: *from, To: *to,
				Sender: *sender, MentionsMe: *mentionsMe, IncludeRecalled: *includeRecalled,
				Limit: *limit, Offset: *offset,
			})
			if err != nil {
				return nil, nil, err
			}
			result := struct {
				Total    int              `json:"total"`
				Messages []reader.Message `json:"messages"`
			}{total, msgs}
			return result, func() {
				for _, m := range msgs {
					fmt.Println(messageLine(m, true, true))
				}
			}, nil
		},
	})
}

type querySession struct {
	v    *vault.Vault
	r    *reader.Reader
	path string
	uid  string
}

type queryRun struct {
	g        *globals
	usage    string
	fs       *flag.FlagSet
	args     []string
	refresh  *bool
	readOnly bool
	validate func([]string) error
	query    func(*querySession) (any, func(), error)
}

func runQuery(run queryRun) int {
	positionals, err := parseFlags(run.fs, run.args)
	if err != nil {
		return usageError(run.usage, err)
	}
	if err := validateFormat(run.g); err != nil {
		return usageError(run.usage, err)
	}
	if run.validate != nil {
		if err := run.validate(positionals); err != nil {
			return usageError(run.usage, err)
		}
	}
	var v *vault.Vault
	if run.readOnly {
		v, err = openVaultReadOnly(run.g)
	} else {
		v, err = openVault(run.g)
	}
	if err != nil {
		return fail(err)
	}
	if run.refresh != nil && *run.refresh {
		if _, err := v.Sync(false); err != nil {
			return fail(err)
		}
	}
	r, path, uid, code := openSnapshot(v)
	if r == nil {
		return code
	}
	defer r.Close()
	if run.refresh != nil && !*run.refresh && v.SourceChanged() {
		fmt.Fprintln(os.Stderr, "提示：钉钉源库在快照同步后有更新，当前快照可能过期；加 --sync 可刷新快照")
	}
	result, renderText, err := run.query(&querySession{v: v, r: r, path: path, uid: uid})
	if err != nil {
		return queryError(err)
	}
	if run.g.format == "text" {
		renderText()
		return exitOK
	}
	return outputJSON(result)
}

func openSnapshot(v *vault.Vault) (*reader.Reader, string, string, int) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		path, uid, err := v.Current()
		if err != nil {
			if os.IsNotExist(err) && attempt == 0 {
				fmt.Fprintln(os.Stderr, "错误:", errNoSnapshot)
				return nil, "", "", exitNoSnapshot
			}
			lastErr = err
			continue
		}
		if explicit := v.ExplicitUID(); explicit != "" && explicit != uid {
			return nil, "", "", fail(errors.New("指定的 UID 与现有快照不一致，请先运行 sync"))
		}
		r, err := reader.Open(path, uid)
		if err == nil {
			return r, path, uid, exitOK
		}
		lastErr = err
	}
	return nil, "", "", fail(lastErr)
}

func messageLine(m reader.Message, withConv, showMid bool) string {
	sender := m.SenderName
	if m.IsMine {
		sender = "我"
	}
	if sender == "" {
		sender = "未知"
	}
	var b strings.Builder
	if showMid {
		fmt.Fprintf(&b, "[#%d] ", m.ID)
	}
	if withConv {
		b.WriteString("[" + m.ConversationTitle + "] ")
	}
	b.WriteString(m.CreatedAtStr)
	if m.RecallStatus != 0 {
		b.WriteString(" [已撤回]")
	}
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

func formatMS(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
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

func queryError(err error) int {
	if errors.Is(err, reader.ErrInvalidQuery) {
		fmt.Fprintln(os.Stderr, "错误:", err)
		return exitUsage
	}
	return fail(err)
}

func usageError(usage string, err error) int {
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(usage)
		return exitOK
	}
	if errors.Is(err, errVersion) {
		fmt.Println(currentVersion().Version)
		return exitOK
	}
	fmt.Fprintln(os.Stderr, "错误:", err)
	fmt.Fprint(os.Stderr, "\n"+usage)
	return exitUsage
}
