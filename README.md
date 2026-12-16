# dingtalk-reader-cli

只读钉钉消息读取 CLI。从 [dingtalk-agent](https://github.com/qqshow/dingtalk-agent) 剥离纯只读读取能力，不含桌面托盘、WebView、HTTP/WebUI、MCP、AI、通知、自动更新、定时调度与日历聚合。

## 功能

- 自动发现本机钉钉账号目录（`*_v3` / `*_v2`），从客户端日志识别真实数字 UID。
- 原生解密：AES-128-ECB 按块解密 `dingtalk.db`，回放并校验 `dingtalk.db-wal`（页大小须与主库一致），生成不可变明文快照；绝不写入钉钉源目录。
- 读取单聊、群聊、项目群的历史消息：文本、富文本、引用（自动解析并递归展开被引用的原文，富文本引用回查完整原文）、卡片与互动卡片、合并转发、媒体、名片、日程、附件、图片缓存状态、回应表情、@ 提及。
- 会话与消息查询：`conversations` 支持关键词、类型、项目群、机器人、未读、待回复、置顶、活跃时间与归档过滤；`unread` 提供未读正文速览；`messages` 支持省略 cid 的跨会话消息流、`--group-by-conv` 分组与 `--around` 上下文跳转。
- 联系人检索：`contacts` 按姓名、昵称、拼音、别名或 UID 查询联系人及共同群；`members` 列出群成员、群昵称与历史发言次数；`messages` / `search` 的 `--sender` 支持同样的姓名、昵称、拼音、别名或 UID 匹配。
- 全库搜索：多个词按 AND 匹配，引号包裹为精确短语；结果可再按会话、类型、时间、发送者与提及过滤。
- `status` 只读查看快照路径、账号 UID、同步时间、最新消息时间与会话/用户/消息计数。
- 默认 JSON 输出，`--format text` 输出便于阅读的文本，并在正文后以 `[链接: URL]` 展示卡片与交互卡片的链接，已撤回消息带 `[已撤回]` 标记；退出码明确，`-v` 调试日志只输出到 stderr。
- 不联网，不解密 `calendar_v2.db`。

## 安装

### 下载预编译二进制

从 [GitHub Releases](https://github.com/CNife/dingtalk-reader-cli/releases) 下载对应平台的压缩包（支持 `linux` / `darwin` / `windows` × `amd64` / `arm64`，格式为 `.tar.gz` 或 `.zip`），解压后把 `dingtalk-reader` 放入 `PATH`。校验和见同页的 `checksums.txt`，发布产物附有 GitHub build provenance 证明。

### 使用 go install

```sh
go install github.com/CNife/dingtalk-reader-cli/cmd/dingtalk-reader@latest
```

`go install` 会从模块版本自动填充版本号。

### 从源码构建

```sh
make install
```

`make install` 注入 `git describe --tags --always --dirty`（去掉前缀 `v`）、短 commit 与 UTC 构建时间，安装到 `$(go env GOPATH)/bin/dingtalk-reader`；`make build` 同样注入这些信息并输出到当前目录。因此无标签时版本形如短 SHA，有标签后的提交形如 `0.2.0-1-g<sha>`。也可以直接构建二进制（不注入版本，由 Go 构建信息决定版本号：优先取模块版本去掉前缀 `v`，如带标签仓库的 `v0.2.0` 或本地伪版本；模块版本缺失时按 VCS 信息兜底为 `dev+<7 位短 SHA>`，脏工作区追加 `-dirty`；无 VCS 信息时输出 `dev`）：

```sh
go build -o dingtalk-reader ./cmd/dingtalk-reader
```

需要 Go 1.27+。唯一三方依赖是纯 Go 的 `modernc.org/sqlite`，不需要 CGO。

## 数据目录

默认 `~/.local/share/dingtalk-reader-cli`（遵循 `XDG_DATA_HOME`）。可用 `--data` 或 `DINGTALK_READER_DATA` 覆盖。

明文快照位于 `<data>/decrypted/dingtalk_<时间戳>.db`，`<data>/decrypted/current` 指向当前快照。旧快照会在同步后自动清理。

## 用法

```sh
dingtalk-reader <命令> [参数]
```

| 命令 | 说明 |
|---|---|
| `sync` | 解密最新钉钉数据，生成只读明文快照 |
| `status` | 查看当前快照路径、账号、同步时间与统计 |
| `conversations` | 列出会话，支持关键词、未读、待回复、项目群等过滤 |
| `unread` | 未读会话与最近未读正文速览 |
| `contacts` | 搜索联系人（姓名、昵称、拼音、别名） |
| `members` | 列出群成员、群昵称与发言次数 |
| `messages` | 读取消息：单会话或跨会话消息流，可跳转上下文 |
| `search` | 全库搜索（多词 AND、引号短语） |
| `version` | 输出版本号（支持 `-v` 与 `--format json`） |
| `help [命令]` | 查看帮助 |

每个子命令都支持 `--help`。参数名、默认值、互斥关系与时间格式以 `dingtalk-reader --help` 及对应子命令的 `--help` 为准，本 README 只做概览。

### sync

```sh
dingtalk-reader sync [--force]
```

把钉钉账号目录中的加密 `dingtalk.db` 与 WAL 解密为不可变明文快照。账号目录与 UID 未显式指定时自动发现；源库大小和修改时间未变化时跳过解密。`--force` 强制重建快照，仅在怀疑快照异常时使用。

### status

```sh
dingtalk-reader status
```

只读查看当前快照：快照路径、账号 UID、同步时间、最新消息时间，以及会话、用户与消息计数。不加 `--sync`，不访问钉钉源库。

### conversations

```sh
dingtalk-reader conversations [参数]
```

默认置顶优先、再按最后活跃时间倒序。

| 参数 | 说明 |
|---|---|
| `--keyword K` | 关键词；匹配会话名、cid，单聊还匹配对方姓名、昵称、拼音与别名 |
| `--type single\|group` | 只列单聊或群聊 |
| `--project-only` | 只列项目群 |
| `--no-bots` | 排除机器人会话 |
| `--unread-only` | 只列桌面端未读数大于 0 的会话 |
| `--awaiting-reply` | 只列等待我回复的会话：单聊看最后一条可见消息是否来自对方；群聊看最近一次单独 @我 之后我是否尚未发言。默认跳过机器人会话、机器人发送的消息、卡片/日程/互动卡片等无需回复的消息、我已用表情回应的消息，且只看 `--awaiting-since` 之后的消息 |
| `--awaiting-since T` | 待回复的时间下限，默认 `-7`（最近 7 天）；`all` 表示不限。显式传入非法值或空值时以退出码 2 拒绝 |
| `--no-top` | 忽略置顶排序，全部按最后活跃时间倒序 |
| `--active-since T` | 只列 T 之后有活动的会话 |
| `--include-archived` | 包含已归档会话（默认排除） |
| `--limit N` / `--offset N` | 默认 50 / 0；`--limit 0` 表示不限制 |
| `--sync` | 先同步再读 |

### unread

```sh
dingtalk-reader unread [参数]
```

列出桌面端未读数大于 0 的会话，并给出每个会话最近 N 条未读的他人消息正文。排序为 @我 > 单聊 > 群聊 > 机器人，同级按最后活跃时间倒序。未读计数会被桌面端清零；需要不依赖计数的「待回复」时用 `conversations --awaiting-reply`。

| 参数 | 说明 |
|---|---|
| `--max-messages N` | 每个会话最多返回的未读正文条数，默认 5 |
| `--no-bots` | 排除机器人会话 |
| `--sync` | 先同步再读 |

### contacts

```sh
dingtalk-reader contacts [QUERY] [参数]
```

`QUERY` 可匹配姓名、昵称、拼音、别名或 UID；省略时列出联系人。

| 参数 | 说明 |
|---|---|
| `--no-bots` | 排除机器人 |
| `--limit N` | 默认 50；`0` 表示不限制 |
| `--sync` | 先同步再读 |

### members

```sh
dingtalk-reader members <cid> [参数]
```

列出群成员：UID、姓名、群昵称、角色、是否群主与历史发言次数。

| 参数 | 说明 |
|---|---|
| `--keyword K` | 过滤姓名、昵称、别名、群昵称或 UID |
| `--limit N` | 默认 100；`0` 表示不限制 |
| `--sync` | 先同步再读 |

### messages

```sh
dingtalk-reader messages [<cid>] [参数]
```

给出 `<cid>` 时读取该会话，按时间正序；`--offset 0` 是最近一页，继续翻页向更早移动。省略 `<cid>` 时跨全部会话拉取时间窗内最近的消息，按时间倒序；`--offset 0` 同样是最新一页，`--group-by-conv` 可把结果按会话分组。

| 参数 | 说明 |
|---|---|
| `--date D` | 指定某一天（仅日期） |
| `--from T` / `--to T` | 起始时间（含）/ 结束时间（不含） |
| `--sender S` | 发送者姓名、别名、昵称、拼音或 UID |
| `--mentions-me` | 只看 @我 的消息 |
| `--mentions-all` | 只看 @所有人 的消息 |
| `--around MID` | 以指定消息为中心取前后上下文，必须同时给出 `<cid>` |
| `--context N` | `--around` 的前后条数，默认 5；`0` 表示只取该条 |
| `--no-bots` | 排除机器人会话与机器人发送的消息 |
| `--include-recalled` | 包含已撤回消息（默认过滤）；用 `--around` 时同样生效 |
| `--group-by-conv` | 按会话分组：单聊 > 有 @我 的群 > 我参与发言的群 > 项目群 > 普通群，同级按组内最新消息时间倒序 |
| `--limit N` / `--offset N` | 默认 50 / 0；`--limit 0` 表示不限制 |
| `--sync` | 先同步再读 |

`--date` 与 `--from` / `--to` 互斥。`--around` 与 `--date` / `--from` / `--to` / `--sender` / `--mentions-me` / `--mentions-all` / `--group-by-conv` 互斥，且不应用 `--limit` / `--offset`。

### search

```sh
dingtalk-reader search <词...> [参数]
```

搜索消息正文、卡片、引用原文、合并转发摘要、名片与附件描述。多个参数按 AND 匹配；用引号包住的一个参数表示精确短语。结果按时间倒序。

| 参数 | 说明 |
|---|---|
| `--cid CID` | 只搜指定会话 |
| `--type single\|group` | 只搜单聊或群聊 |
| `--no-bots` | 排除机器人会话与机器人发送的消息 |
| `--from T` / `--to T` | 起始时间（含）/ 结束时间（不含） |
| `--sender S` | 发送者姓名、别名、昵称、拼音或 UID |
| `--mentions-me` | 只看 @我 的消息 |
| `--include-recalled` | 包含已撤回消息（默认过滤） |
| `--limit N` / `--offset N` | 默认 50 / 0；`--limit 0` 表示不限制 |
| `--sync` | 先同步再读 |

### version 与 help

```sh
dingtalk-reader version
dingtalk-reader --version
dingtalk-reader version -v
dingtalk-reader version --format json
dingtalk-reader help
dingtalk-reader help messages
dingtalk-reader messages --help
```

`version` 与 `--version` 默认输出单行纯文本版本号：正式发版如 `0.2.0`，`go install ...@latest` 输出模块版本去掉前缀 `v` 后的结果，`make build` / `make install` 注入 `git describe` 版本（无标签时为短 SHA，有标签后如 `0.2.0-1-g<sha>`）。直接 `go build` 不注入版本时优先取 Go 构建信息中的模块版本（去掉前缀 `v`，如带标签仓库的 `v0.2.0` 或本地伪版本），模块版本缺失时按 VCS 信息兜底为 `dev+<7 位短 SHA>`（工作区有未提交改动时追加 `-dirty`），无 VCS 信息时输出 `dev`。`version -v` 输出详细单行信息：`<version> (commit <sha>, built <date>, <goVersion>)`。仅当显式传入 `--format json` 时输出 JSON 对象，字段为 `version`、`commit`、`date`、`go_version` 与 `dirty`；无参 `dingtalk-reader version` 即使全局默认格式是 JSON，仍输出单行版本号。`help [命令]` 与对应命令的 `--help` 等价。

### 时间参数

时间参数 T 支持 `YYYY-MM-DD`（整日）、`today`、`yesterday`、`-N`（N 天前）、`YYYY-MM-DD HH:MM`、`RFC3339` 与 `-2h` / `-30m`（相对现在的小时/分钟）；区间含起点、不含终点，纯日期的 `--to` 表示该日结束。

### 常用示例

```sh
# 解密一次最新数据
dingtalk-reader sync
dingtalk-reader sync --force

# 快照状态（只读，不触发同步）
dingtalk-reader status

# 会话列表
dingtalk-reader conversations --keyword 项目 --type group --limit 20
dingtalk-reader conversations --unread-only --format text
dingtalk-reader conversations --awaiting-reply --include-archived
dingtalk-reader conversations --project-only --active-since -7

# 未读速览
dingtalk-reader unread --max-messages 5
dingtalk-reader unread --no-bots --format text

# 联系人、群成员
dingtalk-reader contacts 张三
dingtalk-reader contacts zhang --format text
dingtalk-reader members g123 --keyword 张

# 某个会话的消息
dingtalk-reader messages 42424242:77777777 --limit 50
dingtalk-reader messages g123 --date 2026-12-07 --format text
dingtalk-reader messages g123 --from -7 --to today
dingtalk-reader messages g123 --around 12345 --context 3

# 跨会话消息流
dingtalk-reader messages --from today --mentions-me
dingtalk-reader messages --group-by-conv --limit 100

# 全库搜索
dingtalk-reader search 部署 失败 --limit 20
dingtalk-reader search "部署 失败" --cid g123 --format text
```

## 同步策略

读取命令（`conversations` / `unread` / `contacts` / `members` / `messages` / `search`）默认直接读已有快照，不打开钉钉数据库。需要实时数据时显式加 `--sync`。尚无快照且未加 `--sync` 时，命令以退出码 3 结束并提示先执行 `dingtalk-reader sync`。

不加 `--sync` 的读取命令会轻量检查钉钉源库的大小与修改时间；若源库在快照同步后发生变化，会在 stderr 提示快照可能过期，stdout 仍保持纯净。同步状态会记录产生当前快照的源目录，之后读取时优先检查该目录；用 `--dingtalk-dir` 同步后无需在读取时重复指定（旧状态才回退到显式目录或自动发现）。

`status` 始终只读：不加 `--sync`、不访问钉钉源库，也不创建或改动数据目录。

快照会记录同步时的账号 UID；显式指定 `--uid`（或 `DINGTALK_UID`）且与快照不一致时，读取命令以退出码 1 结束，需先重新 `sync`。

`sync` 会比较 `dingtalk.db` 与 `dingtalk.db-wal` 的大小和修改时间；未变化时直接短路，输出 `skipped: true`。

## 全局参数

| 参数 | 环境变量 | 说明 |
|---|---|---|
| `--data` | `DINGTALK_READER_DATA` | 数据目录 |
| `--dingtalk-dir` | `DINGTALK_DIR` | 钉钉账号目录，默认自动查找 |
| `--uid` | `DINGTALK_UID` | 钉钉数字 UID，默认自动识别 |
| `--format json\|text` | - | 输出格式，默认 `json` |
| `-v` | - | 调试日志输出到 stderr |
| `-h`, `--help` | - | 查看帮助 |

## 退出码

| 退出码 | 含义 |
|---|---|
| 0 | 成功 |
| 1 | 运行错误（解密失败、数据库损坏等） |
| 2 | 参数错误 |
| 3 | 尚无快照，需要先运行 `sync` 或加 `--sync` |

## 隐私与安全

- 严格只读钉钉账号目录，不修改源数据库及其 WAL。
- 不联网。
- 日志与错误信息不打印 UID、盐值、联系人姓名、会话名、消息正文或源目录路径。
- `sync` 与 `status` 只输出运行状态、时间、快照路径与计数等元信息，不含联系人姓名、消息正文或源目录路径。
- 仅限读取本人设备上的本人数据；使用者须确保对数据拥有合法访问权限并自行承担合规责任。

## 测试

```sh
go test ./...
```

端到端测试会在临时目录构造加密 V3（`user_config` 盐 + 数据库 + WAL）与 V2 夹具，运行编译产物走通 `sync`、二次跳过、`status`、`conversations`、`unread`、`contacts`、`members`、`messages`、`search`、过滤条件与 `--help`，并核验源文件零变化与日志脱敏。

## 许可

本项目以 MIT 许可发布，见 [LICENSE](LICENSE)。

核心实现派生自 [dingtalk-agent](https://github.com/qqshow/dingtalk-agent)（MIT，HEAD `79ea985`），版权归上游贡献者；上游声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
