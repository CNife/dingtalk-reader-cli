# dingtalk-reader-cli

只读钉钉消息读取 CLI。从 [dingtalk-agent](https://github.com/qqshow/dingtalk-agent) 剥离纯只读读取能力，不含桌面托盘、WebView、HTTP/WebUI、MCP、AI、通知、自动更新、定时调度与日历聚合。命令行面按 AXI 原则改造为纯 TOON、Agent 友好的单轨交互。

## 功能

- 自动发现本机钉钉账号目录（`*_v3` / `*_v2`），从客户端日志识别真实数字 UID。
- 原生解密与规范化投影：AES-128-ECB 按块解密 `dingtalk.db`，回放并校验 `dingtalk.db-wal`（页大小须与主库一致），一次性解析 `tbmsg_*` 与元表并写入不可变只读快照（7 张公开表 + 基础索引）；绝不写入钉钉源目录。
- 读取单聊、群聊、项目群的历史消息：文本、富文本、引用（自动解析并递归展开被引用的原文，富文本引用回查完整原文）、卡片与互动卡片、合并转发、媒体、名片、日程、附件、图片缓存状态、回应表情、@ 提及。
- 纯 TOON 输出面：所有命令成功与失败都向 stdout 输出 TOON；只有版本号与 `--help` 为纯文本。`stderr` 仅保留 `--verbose` 调试日志。
- 无参首页：裸跑 `dingtalk-reader`（可附带 `--data` 等全局参数）输出 `bin`、中文 `description`、快照概览、未读会话速览（最多 8 条；0 未读时明确输出 `0 个未读会话` 与最近活跃 5 条 `recent[]`）和 `help[]`；无快照时优雅降级为 `snapshot: none`，仍退出 0。
- 极简默认 Schema：列表默认只输出 4–6 个标量列，通过 `--fields` 追加元数据或 `all`；非法字段退出码 2 并列出全部合法字段。动态字段用 `toon.Object` 有序输出。
- 正文按 Unicode rune 截断：列表默认 300 字，单条与上下文默认 1000 字，截断附 `... (已截断，共 N 字)`；`search` 未传 `--full` 时围绕首个命中位置居中截取 `--snippet-chars` 窗口（默认 300，合法范围 1–2000，前后按需补 `...`，保留总字数提示），保证关键词可见；`--full` 输出完整原文与完整结构化元数据（保留原始空白与 @ 提及原文，不按 at_ids 改写），非 full 视图按原文 rune 计数，仅实际截断时才在 `help[]` 给出保留原查询条件的重跑命令。
- 预计算计数与过期信号：列表与查询顶部输出全量 `count`（受 `--limit`/`--offset` 截断时为 `"50 of 312 total"`）；`status` 与首页带未读会话数/未读消息数聚合；源库变化时 stdout 顶层输出 `stale: true` 并附刷新提示。
- 明确空态：0 命中输出带生效过滤条件的中文说明（如 `0 条匹配消息 (cid=g1, from=2026-12-17)`）与上下文 `help[]`。
- 大声拒绝未知参数：在触碰 vault/SQLite 前校验全部参数；未知 flag 退出码 2，stdout 输出 TOON 错误并在 `help[]` 内联列出该子命令合法参数与全局参数。
- 会话与消息查询：`conversations` 支持关键词、类型、项目群、机器人、未读、待回复、置顶、活跃时间与归档过滤；`unread` 提供未读正文速览；`messages` 支持省略 cid 的跨会话消息流、`--group-by-conv` 分组与 `--around` 上下文跳转；`message <cid> <mid>` 读取单条详情（含撤回标注与完整结构化元数据）。
- 联系人检索：`contacts` 按姓名、昵称、拼音、别名或 UID 查询联系人及当前共同群（只统计当前群成员关系，已退群的历史发言者不计入）；`members` 列出群成员、群昵称与历史发言次数（保留已退群历史发言者，其计数由可见消息推导）；两者返回截断前真实匹配总数；`messages` / `search` 的 `--sender` 支持同样的匹配。
- 全库搜索：多个词按 AND 匹配，引号包裹为精确短语；结果可再按会话、类型、时间、发送者与提及过滤。
- 只读自省与逃生舱：`schema [table]` 列出 7 张公开表的用途、行数与单表结构/索引/示例；`sql "<SELECT/WITH>"` 在四层只读护栏下执行单条查询，纯 TOON 输出 `count/columns[]/rows[]/truncated/stale/help[]`。
- 查询接口补全：`search` 支持 `--context 0..6` 内联邻近消息、`--fallback or` 零命中放宽与 `--content-type` 类型过滤；`messages` 支持 `--content-type`、非对称 `--before-count`/`--after-count` 与 `--quote-chain` 引用链；`message` 支持 `--quote-chain`。
- `status` 只读查看快照路径、账号 UID、同步时间、最新消息时间、未读聚合与会话/用户/消息计数，并只读检查源目录数据库/WAL 文件元数据以判断快照是否过期。
- 保留已验证的富文本、图片缓存状态、文件、卡片与交互卡片链接渲染；图片与附件保留候选本地路径，读取时按当前文件可用性重新选择原图/缩略图/备用附件，无需重新同步即可反映文件出现或清理；已撤回状态在 `flags` 标注。`--format` 已移除，显式误传会返回退出码 2 并提示改用纯 TOON。
- 不联网，不解密 `calendar_v2.db`；刻意不实现 `update` 自更新命令。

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

`make install` 注入 `git describe --tags --always --dirty`（去掉前缀 `v`）、短 commit 与 UTC 构建时间，安装到 `$(go env GOPATH)/bin/dingtalk-reader`；`make build` 同样注入这些信息并输出到当前目录。版本号各来源的取值规则见「[version 与 help](#version-与-help)」。也可以直接构建二进制（不注入版本）：

```sh
go build -o dingtalk-reader ./cmd/dingtalk-reader
```

需要 Go 1.27+。三方依赖全部为纯 Go、零 CGO：`modernc.org/sqlite`、`github.com/toon-format/toon-go`、`github.com/spf13/pflag`。不需要系统 C 编译器，不引入网络调用。

## 数据目录

默认 `~/.local/share/dingtalk-reader-cli`（遵循 `XDG_DATA_HOME`）。可用 `--data` 或 `DINGTALK_READER_DATA` 覆盖。

明文快照位于 `<data>/decrypted/dingtalk_<时间戳>.db`，`<data>/decrypted/current` 指向当前快照。同步先保存 `sync_state.json` 再切换 `current`，两者任一失败都会删除本轮快照并保留旧 `current`、旧快照与旧同步状态，全部成功后才清理旧快照。

快照是自描述、不可变的规范化只读数据库（数据目录 0700，文件 0600）：`meta`、`conversations`、`users`、`group_members`、`messages`、`message_mentions`、`message_links` 7 张公开表，以及 `idx_msg_conv_time`、`idx_msg_time`、`idx_msg_quote`、`idx_gm_uid` 基础索引。`meta` 原子写入 `schema_version`、`projection_version`、`uid`、`source_fingerprint`、`source_dir`、`synced_at_ms`、`latest_message_ms`，其中 `latest_message_ms` 按排除已撤回消息后的可见消息时间计算，与 `status`/首页/`sync` 口径一致；`current` 原子 rename 生效后快照与元数据严格一致。`group_members` 只记录当前群成员，`members` 保留历史发言者的发言次数，`contacts` 的共同群与群数量只认当前成员关系。`sync_state.json` 仅作兼容状态缓存，读取层以快照 `meta` 为准。旧格式快照若缺少 `meta.schema_version`，读取命令会明确提示重新运行 `sync`；`schema_version=1` 但缺少当前 `meta.projection_version` 的旧投影仍可只读查询，普通 `sync` 会在源库未变化时重建并补上 `projection_version`。

同一数据目录的同步使用独立的 `writer.lock.sqlite` 跨进程写租约：以 `PRAGMA busy_timeout=0` + `BEGIN IMMEDIATE` 获取，短时退避重试默认最多等待 3 秒，超时返回 `SYNC_BUSY`（退出码 1）；进程崩溃时锁由操作系统/SQLite 立即释放，不再有超时删锁逻辑。

## 用法

```sh
dingtalk-reader [全局参数] <命令> [参数]
```

| 命令 | 说明 |
|---|---|
| （无命令） | 输出 Content-first TOON 首页概览 |
| `sync` | 解密最新钉钉数据，生成只读明文快照 |
| `status` | 查看当前快照路径、账号、同步时间与统计 |
| `conversations` | 列出会话，支持关键词、未读、待回复、项目群等过滤 |
| `unread` | 未读会话与最近未读正文速览 |
| `contacts` | 搜索联系人（姓名、昵称、拼音、别名） |
| `members` | 列出群成员、群昵称与发言次数 |
| `messages` | 读取消息：单会话或跨会话消息流，可跳转上下文与分组 |
| `search` | 全库搜索（多词 AND、引号短语） |
| `message` | 读取指定 `<cid>` `<mid>` 的单条消息详情 |
| `schema` | 查看公开表清单、字段、约束、索引与示例 |
| `sql` | 执行单条只读 `SELECT`/`WITH` 查询 |
| `version` | 输出版本号（`--verbose` 输出详细构建单行） |
| `help [命令]` | 查看帮助 |

每个子命令都支持 `--help`，输出聚焦单命令的简明中文纯文本帮助。参数名、默认值、互斥关系与时间格式以 `dingtalk-reader --help` 及对应子命令的 `--help` 为准，本 README 只做概览。

### 首页（无参）

```sh
dingtalk-reader
dingtalk-reader --data /path/to/data
```

裸跑（允许附带全局参数）只读输出 TOON：

- `bin`：绝对路径，`$HOME` 折叠为 `~`；
- `description`：一句话中文说明；
- `snapshot`：`synced_at`、`latest_message_at`、`conversations`、`unread_conversations`、`unread_messages`，仅在快照过期时附加 `stale: true`；
- `unread[]`：最多 8 条未读会话速览（`cid`、`kind`、`title`、`unread`、`last_at`）；0 未读时输出 `"0 个未读会话"` 并给出最近活跃 5 条 `recent[]`；
- `help[]`：3–4 条上下文命令模板（含显式 `--data`/`--dingtalk-dir`/`--uid` 透传）。

无快照时输出 `snapshot: none` 与 `help[]`（提示先运行 `dingtalk-reader sync`），仍优雅退出 0。快照领域字段名为英文，文案为简明中文。

### 输出契约（TOON）

- **唯一格式**：所有命令的 stdout 成功与错误输出均为 TOON；版本输出与 `--help` 为纯文本。旧 JSON/text 双轨与 `--format json|text` 已彻底移除；显式误传 `--format` 返回退出码 2，输出 TOON `VALIDATION_ERROR` 并提示「`--format` 已移除，现统一输出 TOON」。
- **结构化错误**：错误输出到 stdout，字段为 `error`、`code`、`help[]`。错误码全英文：`VALIDATION_ERROR`、`NO_SNAPSHOT`、`UID_MISMATCH`、`NOT_FOUND`、`SYNC_BUSY`、`DECRYPT_ERROR`、`RUNTIME_ERROR`；说明与 `help[]` 为简明中文。
- **退出码**：`0` 成功；`1` 运行错误；`2` 参数错误；`3` 尚无快照。`NO_SNAPSHOT` 返回退出码 3 并在 `help[]` 给出 `dingtalk-reader sync`。
- **stderr**：默认不输出任何内容；仅 `--verbose` 时输出调试日志到 stderr，且日志与错误不泄露 UID、盐值、联系人姓名、会话名、消息正文或源目录路径。
- **截断**：按 Unicode rune 计数。列表视图（`messages`、`search`、`unread`、`conversations --awaiting-reply`）默认 300 字；单条/上下文视图（`message`、`messages --around`、`search --context` 的 `context[]` 邻近消息）默认 1000 字。`search` 命中行未传 `--full` 时按 `--snippet-chars`（默认 300，范围 1–2000）围绕首个命中位置居中截取窗口，前后按需补 `...`，并保留总字数提示，保证关键词在截断结果中可见。其余列表超长时追加 `... (已截断，共 N 字)`，且仅实际截断时在 `help[]` 给出保留原查询条件的 `--full` 重跑命令；`--full` 输出完整原文与完整结构化元数据，保留原始空白与 @ 提及原文，不按 at_ids 改写。
- **计数**：列表顶部 `count` 输出全量匹配总数；受 `--limit`/`--offset` 截断时为 `"打印数 of 总数 total"`（如 `"50 of 312 total"`）。`Contacts` 与 `Members` 返回截断前真实匹配总数。
- **空态**：0 命中输出带生效过滤条件的中文说明（如 `messages: "0 条匹配消息 (cid=g1, from=2026-12-17)"`、`conversations: "0 个匹配会话 (..."`、`contacts: "0 个匹配联系人 (...)"`、`members: "0 个匹配成员 (...)"`）并附上下文 `help[]`。
- **上下文 `help[]`**：默认命令模板使用 `<cid>`、`<mid>`、`"<关键词>"` 占位，并透传显式 `--data`/`--dingtalk-dir`/`--uid`；完整视图与分页提示保留原查询的具体条件（cid、mid、搜索词、字段选择等）与 `--offset N`。自包含输出（新鲜 `status`、未截断且新鲜的 `message --full`、`version`）省略 `help[]`。
- **参数校验**：所有参数在触碰 vault/SQLite 前完成校验；未知 flag 退出码 2，stdout 结构化错误并在 `help[]` 内联列出该子命令合法参数与全局参数。

### sync

```sh
dingtalk-reader sync [--force]
```

把钉钉账号目录中的加密 `dingtalk.db` 与 WAL 解密、校验并投影为不可变规范化明文快照。账号目录与 UID 未显式指定时自动发现；源库大小、修改时间与快照 `meta.source_fingerprint` 未变化且快照携带当前 `meta.projection_version` 时跳过解密。`--force` 强制重建快照，仅在怀疑快照异常时使用。并发同步等待写租约最多 3 秒，超时返回 `SYNC_BUSY`。

默认输出字段：`status`（`synced` 或 `unchanged`）、`skipped`、`duration_ms`、`wal_frames`、`latest_message_at`、`conversations`、`users`，并附 `help[]`。无变化时幂等输出 `status: unchanged`、`skipped: true` 并退出 0。

### status

```sh
dingtalk-reader status [--fields LIST]
```

只读查看当前快照，不读取钉钉源库内容、不创建或改动数据目录；仅查看已记录源目录中数据库与 WAL 的文件元数据以判断快照是否过期。

默认字段：`snapshot`、`uid`、`synced_at`、`latest_message_at`、`conversations`、`unread_conversations`、`unread_messages`、`users`、`messages`。`--fields` 可选 `synced_at_ms`、`latest_message_time`、`all`。新鲜快照自包含并省略 `help[]`；快照过期时在顶层输出 `stale: true` 并附刷新命令。

### conversations

```sh
dingtalk-reader conversations [参数]
```

默认置顶优先、再按最后活跃时间倒序。默认列：`cid, kind, title, unread, last_at`（`kind` 归并为 `single|group|project|bot`）。

| 参数 | 说明 |
|---|---|
| `--keyword K` | 关键词；匹配会话名、cid，单聊还匹配对方姓名、昵称、拼音与别名 |
| `--type single\|group` | 只列单聊或群聊 |
| `--project-only` | 只列项目群 |
| `--no-bots` | 排除机器人会话 |
| `--unread-only` | 只列桌面端未读数大于 0 的会话 |
| `--awaiting-reply` | 只列等待我回复的会话，并追加 `awaiting_sender, awaiting_at, awaiting_text` |
| `--awaiting-since T` | 待回复的时间下限，默认 `-7`；`all` 表示不限。显式传入非法值或空值时以退出码 2 拒绝 |
| `--no-top` | 忽略置顶排序，全部按最后活跃时间倒序 |
| `--active-since T` | 只列 T 之后有活动的会话 |
| `--include-archived` | 包含已归档会话（默认排除） |
| `--limit N` / `--offset N` | 默认 50 / 0；`--limit 0` 表示不限制 |
| `--fields LIST` | 追加字段：`member_count, is_top, is_archived, owner_id, other_uid, create_at, last_modify, all` |
| `--full` | 不截断 `awaiting_text`（默认 300 字） |
| `--sync` | 先同步再读 |

`--awaiting-reply` 的判定保留既有规则：单聊看最后一条可见消息是否来自对方；群聊看最近一次单独 @我 之后我是否尚未发言；默认跳过机器人会话、机器人消息、无需回复内容、我已用表情回应的消息，只看 `--awaiting-since` 之后的消息。

### unread

```sh
dingtalk-reader unread [参数]
```

列出桌面端未读数大于 0 的会话，并给出每个会话最近 N 条未读的他人消息正文。排序为 @我 > 单聊 > 群聊 > 机器人，同级按最后活跃时间倒序。未读计数会被桌面端清零；需要不依赖计数的「待回复」时用 `conversations --awaiting-reply`。

输出字段：`count`、`conversations[]`；每个会话含 `cid, kind, title, unread, flags, last_at, messages[]`，消息表为 `mid, at, sender, text`（正文默认 300 字，`--full` 关闭截断；`flags` 标注 `@我`、`@所有人`、`机器人`）。

| 参数 | 说明 |
|---|---|
| `--max-messages N` | 每个会话最多返回的未读正文条数，默认 5 |
| `--no-bots` | 排除机器人会话 |
| `--full` | 不截断正文 |
| `--sync` | 先同步再读 |

### contacts

```sh
dingtalk-reader contacts [QUERY] [参数]
```

`QUERY` 可匹配姓名、昵称、拼音、别名或 UID；省略时列出联系人。默认列：`uid, name, single_cid, groups_count`。`--fields` 可选 `groups, alias, aliases, all`。列表顶部 `count` 为截断前真实匹配总数。共同群与 `groups_count` 只统计当前群成员关系，仅由历史消息推断出的发言者不计入。

| 参数 | 说明 |
|---|---|
| `--no-bots` | 排除机器人 |
| `--limit N` | 默认 50；`0` 表示不限制 |
| `--offset N` | 默认 `0` |
| `--fields LIST` | 追加字段：`groups`（共同群）、`alias`、`aliases`、`all` |
| `--sync` | 先同步再读 |

### members

```sh
dingtalk-reader members <cid> [参数]
```

列出群成员、群昵称与发言次数，并保留已退群的历史发言者。默认列：`uid, name, role, messages`。`--fields` 可选 `group_nick, alias, aliases, is_owner, is_bot, all`。`count` 为截断前真实匹配总数；发言次数忽略已撤回与系统消息，历史发言者的计数由可见消息推导保留。

| 参数 | 说明 |
|---|---|
| `--keyword K` | 过滤姓名、昵称、别名、群昵称或 UID |
| `--limit N` | 默认 100；`0` 表示不限制 |
| `--offset N` | 默认 `0` |
| `--fields LIST` | 追加字段：`group_nick, alias, aliases, is_owner, is_bot, all` |
| `--sync` | 先同步再读 |

### messages

```sh
dingtalk-reader messages [<cid>] [参数]
```

给出 `<cid>` 时读取该会话，按时间正序；`--offset 0` 是最近一页，继续翻页向更早移动。省略 `<cid>` 时跨全部会话拉取时间窗内最近的消息，按时间倒序；`--offset 0` 同样是最新一页，`--group-by-conv` 可把结果按会话分组。

默认列：单会话为 `mid, at, sender, text`；跨会话为 `mid, cid, conv, at, sender, text`。`--fields` 可选 `sender_id, content_type, created_at, quote, card, attachments, images, reactions, at_ids, flags, all`。列表正文默认 300 字；`--around` 上下文视图默认 1000 字；`--full` 关闭截断。

| 参数 | 说明 |
|---|---|
| `--date D` | 指定某一天（仅日期） |
| `--from T` / `--to T` | 起始时间（含）/ 结束时间（不含） |
| `--sender S` | 发送者姓名、别名、昵称、拼音或 UID |
| `--mentions-me` | 只看 @我 的消息 |
| `--mentions-all` | 只看 @所有人 的消息 |
| `--around MID` | 以指定消息为中心取前后上下文，必须同时给出 `<cid>`；默认 1000 字截断 |
| `--context N` | `--around` 的前后条数，默认 5；`0` 表示只取该条 |
| `--before-count N` / `--after-count N` | `--around` 的非对称窗口条数（0–50）；未传的一侧沿用 `--context`，与显式 `--context` 互斥 |
| `--content-type LIST` | 按 `messages.content_kind` 枚举过滤，逗号分隔；`--around` 模式下仅过滤邻近消息，不滤除显式锚点 |
| `--quote-chain` | 仅用于 `--around`：在锚点消息行上附加 `quote_chain[]`，沿 `(quote_cid, quote_mid)` 向上展开引用链 |
| `--no-bots` | 排除机器人会话与机器人发送的消息；用于 `--around` 时只过滤前后邻近消息，锚点始终保留 |
| `--include-recalled` | 包含已撤回消息（默认过滤）；用 `--around` 时同样生效 |
| `--group-by-conv` | 按会话分组：单聊 > 有 @我 的群 > 我参与发言的群 > 项目群 > 普通群，同级按组内最新消息时间倒序 |
| `--limit N` / `--offset N` | 默认 50 / 0；`--limit 0` 表示不限制 |
| `--fields LIST` | 追加字段：`sender_id, content_type, created_at, quote, card, attachments, images, reactions, at_ids, flags, all` |
| `--full` | 不截断正文 |
| `--sync` | 先同步再读 |

`--date` 与 `--from` / `--to` 互斥；`--from` 晚于 `--to` 时返回 `VALIDATION_ERROR`（退出码 2），不再静默互换。`--around` 与 `--date` / `--from` / `--to` / `--sender` / `--mentions-me` / `--mentions-all` / `--group-by-conv` 互斥，且不应用 `--limit` / `--offset`；显式锚点只要存在且可见（受 `--include-recalled` 控制）就始终保留，`--no-bots` / `--content-type` 等过滤仅作用于前后邻近消息。`--before-count` / `--after-count` 仅用于 `--around`，与 `--context` 显式互斥，拒绝负数与超过 50 的值。`--group-by-conv` 分组输出 `groups[]`（含 `cid, kind, title, count, messages[]`）。

### search

```sh
dingtalk-reader search <词...> [参数]
```

搜索消息正文、卡片、引用原文、合并转发摘要、名片与附件描述。多个参数按 AND 匹配；用引号包住的一个参数表示精确短语。结果按时间倒序，默认列与跨会话 `messages` 相同（`mid, cid, conv, at, sender, text`），`--fields` 可选字段与 `messages` 相同。未传 `--full` 时正文围绕首个命中位置居中截取 `--snippet-chars` 窗口（默认 300），`--full` 关闭截断。

| 参数 | 说明 |
|---|---|
| `--cid CID` | 只搜指定会话 |
| `--type single\|group` | 只搜单聊或群聊 |
| `--content-type LIST` | 按 `messages.content_kind` 枚举过滤：`text,rich,image,file,card,quote,forward,media,contact,schedule,system,other`；非法值退出码 2 并列出全部合法值 |
| `--no-bots` | 排除机器人会话与机器人发送的消息 |
| `--from T` / `--to T` | 起始时间（含）/ 结束时间（不含） |
| `--sender S` | 发送者姓名、别名、昵称、拼音或 UID |
| `--mentions-me` | 只看 @我 的消息 |
| `--include-recalled` | 包含已撤回消息（默认过滤） |
| `--limit N` / `--offset N` | 默认 50 / 0；`--limit 0` 表示不限制 |
| `--fields LIST` | 追加字段：`sender_id, content_type, created_at, quote, card, attachments, images, reactions, at_ids, flags, all` |
| `--snippet-chars N` | 未传 `--full` 时的居中片段长度，默认 300，合法范围 1–2000 |
| `--context N` | 每条命中内联返回同会话前后 N 条邻近消息 `context[]`；整数 0–6，默认 0 |
| `--fallback or` | 多个词且严格 AND 命中为 0 时放宽为 OR 重试；触发时顶层输出 `fallback: or` |
| `--full` | 不截断正文 |
| `--sync` | 先同步再读 |

### message

```sh
dingtalk-reader message <cid> <mid> [--full] [--quote-chain] [--sync]
```

按 `(cid, mid)` 直接读取单条消息详情，不过滤机器人与已撤回消息；撤回标注在 `flags`。

默认字段：`mid, cid, conv, at, sender, text`。正文默认 1000 字截断，`--full` 输出全文并省略 `help[]`（新鲜快照下自包含）。按需展示完整结构化元数据：`flags`、`quote`、`card`、`attachments`、`images`、`reactions`、`media`、`contact`、`ding`、`at_ids`。`--quote-chain` 沿 `(quote_cid, quote_mid)` 递归向上展开引用链并输出 `quote_chain[]`（从最早祖先到直接引用，内置已访问集合防环、默认最多 10 层，缺失引用自然终止）。消息不存在时返回 `NOT_FOUND` 与退出码 1，并在 `help[]` 给出 `messages <cid> --around <mid>` / `message <cid> <mid> --sync` 模板。

### schema

```sh
dingtalk-reader schema [table]
```

不带参数时输出 `tables[]`，按 `meta、conversations、users、group_members、messages、message_mentions、message_links` 列出每张公开表的 `name`、`purpose` 与 `rows`（行数）。带表名时输出该表的 `table`、`purpose`、`rows`、`columns[]`（`name, type, not_null, default, primary_key`）、`indexes[]`（`name, unique, columns[]`）与 2 条 `examples[]`（常用只读 SQL）。未知表名在触碰 vault/SQLite 前返回 `VALIDATION_ERROR`（退出码 2）并列出可用表；尚无快照返回 `NO_SNAPSHOT`（退出码 3）。

### sql

```sh
dingtalk-reader sql "<SELECT/WITH>" [--param V]... [--limit N] [--full] [--sync]
```

执行单条只读 `SELECT` / `WITH` 查询并输出 `count`、`columns[]`、`rows[]`、`truncated`、`stale`（仅快照过期时）、`help[]`。`--param V` 可重复，按 `?` 位置安全绑定；`--limit N` 默认 200、合法范围 1–1000；`--full` 关闭单元格 300 rune 截断；`--sync` 先同步再读。

四层只读护栏：① 词法前缀必须为 `SELECT` 或 `WITH`（拒绝语句级 `PRAGMA`，允许 `pragma_table_info(...)` 表值函数）；② Prepare 期 SQLite Authorizer Denylist 拒绝写、DDL、`ATTACH`/`DETACH`、`SAVEPOINT`、`REINDEX`、`ANALYZE` 等动作（不靠关键字正则，`SELECT 'update delete'` 等字面量可正常通过）；③ 强校验单语句，仅允许分号后的尾部空白与注释；④ 固定 `mode=ro&immutable=1` 不可变只读连接并带 15 秒查询超时。越权、多语句、参数数量不匹配、结果列名重复（需为每列设置唯一别名）与 SQL 语法错误均在触碰快照前或 Prepare/执行阶段以 `VALIDATION_ERROR`（退出码 2）返回，不修改快照。

### version 与 help

```sh
dingtalk-reader -v
dingtalk-reader -V
dingtalk-reader --version
dingtalk-reader version
dingtalk-reader version --verbose
dingtalk-reader --help
dingtalk-reader help
dingtalk-reader help messages
dingtalk-reader messages --help
```

裸 `-v` / `-V` / `--version` 在入口短路，输出单行裸版本号并退出 0；`version` 行为相同。`version --verbose` 输出详细构建单行：`<version> (commit <sha>, built <date>, <goVersion>)`，缺失的 commit 或构建时间显示 `unknown`。

子命令误传 `-v` 会返回退出码 2，并提示「`-v` 已用于查看版本，调试日志请用 `--verbose`」；调试日志统一改用 `--verbose`。`version --format json` 等旧调用会返回退出码 2，提示 `--format` 已移除、现统一输出 TOON。

版本号来源：正式发版如 `0.2.0`；`go install ...@latest` 输出模块版本去掉前缀 `v` 后的结果；`make build` / `make install` 注入 `git describe` 版本（无标签时为短 SHA，有标签后如 `0.2.0-1-g<sha>`）。直接 `go build` 不注入版本时优先取 Go 构建信息中的模块版本（去掉前缀 `v`，如带标签仓库的 `v0.2.0` 或本地伪版本），模块版本为空或为 `(devel)` 时按 VCS 信息兜底为 `dev+<7 位短 SHA>`（工作区有未提交改动时追加 `-dirty`），无 VCS 信息时输出 `dev`。

`help [命令]` 与 `--help` 输出纯文本帮助；不存在的帮助命令返回 TOON `VALIDATION_ERROR` 与退出码 2。

### 时间参数

时间参数 T 支持 `YYYY-MM-DD`（整日）、`today`、`yesterday`、`-N`（N 天前）、`YYYY-MM-DD HH:MM`、`RFC3339` 与 `-2h` / `-30m`（相对现在的小时/分钟）；区间含起点、不含终点，纯日期的 `--to` 表示该日结束；`--from` 晚于 `--to` 返回 `VALIDATION_ERROR` 与退出码 2。

### 常用示例

```sh
# 首页概览（无快照也优雅退出 0）
dingtalk-reader --data ~/.local/share/dingtalk-reader-cli

# 解密一次最新数据；无变化时幂等退出 0
dingtalk-reader sync
dingtalk-reader sync --force

# 快照状态（只读；过期时顶层 stale: true）
dingtalk-reader status
dingtalk-reader status --fields all

# 会话列表与待回复
dingtalk-reader conversations --keyword 项目 --type group --limit 20
dingtalk-reader conversations --unread-only
dingtalk-reader conversations --awaiting-reply --fields member_count --full
dingtalk-reader conversations --project-only --active-since -7

# 未读速览
dingtalk-reader unread --max-messages 5 --no-bots
dingtalk-reader unread --full

# 联系人、群成员（count 为截断前真实总数）
dingtalk-reader contacts 张三 --fields groups,alias,aliases
dingtalk-reader members g123 --keyword 张 --limit 1

# 某个会话的消息
dingtalk-reader messages 42424242:77777777 --limit 50
dingtalk-reader messages g123 --date 2026-12-07 --full
dingtalk-reader messages g123 --from -7 --to today
dingtalk-reader messages g123 --around 12345 --context 3 --full

# 跨会话消息流与分组
dingtalk-reader messages --from today --mentions-me --fields flags,sender_id
dingtalk-reader messages --group-by-conv --limit 100

# 全库搜索
dingtalk-reader search 部署 失败 --limit 20
dingtalk-reader search "部署 失败" --cid g123 --full --fields card,attachments

# 单条消息详情（含撤回消息）
dingtalk-reader message g123 12345
dingtalk-reader message g123 12345 --full
```

## 同步策略

读取命令（`conversations` / `unread` / `contacts` / `members` / `messages` / `search` / `message` / `sql`）默认只读打开已有快照与数据目录，不创建数据目录，也不触发解密；需要实时数据时显式加 `--sync`。`schema` 同样只读打开已有快照且不创建数据目录，但不支持 `--sync`。尚无快照且未加 `--sync` 时，命令向 stdout 输出 `NO_SNAPSHOT` 并以退出码 3 结束，`help[]` 提示先执行 `dingtalk-reader sync`。

不加 `--sync` 的读取命令（含 `status`）会只读检查已记录源目录中数据库与 WAL 的文件元数据（大小与修改时间），不读取数据库内容也不修改文件；若源库在快照同步后发生变化，在 stdout 顶层输出 `stale: true` 并在 `help[]` 附刷新命令，stderr 保持空。

`status` 始终只读：只查看源目录数据库与 WAL 的文件元数据，不读取数据库内容、不创建或改动数据目录。

快照会记录同步时的账号 UID；显式指定 `--uid`（或 `DINGTALK_UID`）且与快照不一致时，读取命令以退出码 1 结束，输出 `UID_MISMATCH` 并提示先重新 `sync`。

`sync` 会比较 `dingtalk.db` 与 `dingtalk.db-wal` 的大小、修改时间及快照 `meta.source_fingerprint`；未变化且快照携带当前 `meta.projection_version` 时直接短路，输出 `status: unchanged`、`skipped: true` 并退出 0。

## 全局参数

| 参数 | 环境变量 | 说明 |
|---|---|---|
| `--data DIR` | `DINGTALK_READER_DATA` | 数据目录 |
| `--dingtalk-dir DIR` | `DINGTALK_DIR` | 钉钉账号目录，默认自动查找 |
| `--uid UID` | `DINGTALK_UID` | 钉钉数字 UID，默认自动识别 |
| `--verbose` | - | 输出调试日志到 stderr |
| `-h`, `--help` | - | 查看帮助（纯文本） |

旧 `--format json|text` 已移除；显式传入返回退出码 2 与 TOON `VALIDATION_ERROR`。`-v`、`-V`、`--version` 只在裸入口作为版本快捷旗标；作为子命令参数传入时 `-v` 返回定向迁移提示，其余按未知参数退出码 2 拒绝。全局参数可放在子命令前或子命令后，显式值会自动透传到 `help[]` 重跑模板。

## 退出码

| 退出码 | 含义 |
|---|---|
| 0 | 成功（包括首页无快照降级、`sync` 无变化幂等、版本与帮助） |
| 1 | 运行错误（`NOT_FOUND`、`UID_MISMATCH`、`SYNC_BUSY`、`DECRYPT_ERROR`、`RUNTIME_ERROR` 等） |
| 2 | 参数错误（`VALIDATION_ERROR`，含未知参数、非法字段、显式 `--format`、子命令误传 `-v`） |
| 3 | 尚无快照（`NO_SNAPSHOT`，需先 `sync` 或加 `--sync`） |

## 隐私与安全

- 严格只读钉钉账号目录，不修改源数据库及其 WAL。
- 不联网；不实现自更新命令。
- 日志与错误信息不打印 UID、盐值、联系人姓名、会话名、消息正文或源目录路径。
- 所有输出均为纯 Go、零 CGO 构建；错误统一为 stdout TOON，stderr 仅输出 `--verbose` 调试日志。
- 仅限读取本人设备上的本人数据；使用者须确保对数据拥有合法访问权限并自行承担合规责任。

## 测试

```sh
go vet ./...
go test ./...
ael check --strict
```

端到端测试会在临时目录构造加密 V3（`user_config` 盐 + 数据库 + WAL）与 V2 夹具，运行编译产物走通首页（有/无快照、0 未读、过期）、`sync`、`status`、`conversations`、`unread`、`contacts`、`members`、`messages`、`search`、`message`、`version`、`--help`、`--fields`、截断与 `--full`、未知 flag 与错误输出、`-v`/`--format` 定向迁移提示、隐私脱敏，并覆盖规范化快照 7 张表与索引、并发 Writer Lease（等待超时 `SYNC_BUSY` 与释放恢复）、时间倒置拒绝、`--around --no-bots` 锚点保留、`search` 居中截断命中词与 `--snippet-chars`、旧格式快照提示，以及 `schema`/`sql` 只读护栏、`search` context/fallback/类型过滤、`messages` 内容类型/非对称窗口/引用链（含环路与深度截断），并用 `toon.DecodeString` 做严格结构断言。

## 许可

本项目以 MIT 许可发布，见 [LICENSE](LICENSE)。

核心实现派生自 [dingtalk-agent](https://github.com/qqshow/dingtalk-agent)（MIT，HEAD `79ea985`），版权归上游贡献者；上游声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
