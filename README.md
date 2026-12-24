# dingtalk-reader

本机只读钉钉消息读取 CLI。直接读取本地钉钉桌面客户端数据，纯离线运行、零修改源目录，既适合个人在终端快速检索历史记录，也适合接入 AI 编码助手（Claude Code、Codex、OpenCode、omp 等）安全查询钉钉上下文。

> **前提**：本机已安装并登录钉钉桌面客户端（支持 Linux / macOS / Windows）。仅限读取本人设备上的本人数据。

## 特性

- **严格只读、纯离线**：只读取本机钉钉数据并生成独立的本地只读快照，不写入钉钉目录，不发起任何网络请求。
- **开箱即用**：自动发现本机钉钉账号目录与 UID；单二进制、零外部依赖。
- **覆盖日常查询场景**：未读速览、待回复会话筛选、单会话/跨会话消息流、上下文跳转、引用展开、全库关键词与短语搜索、联系人与群成员检索。
- **AI Agent 友好**：统一输出紧凑的 [TOON](https://github.com/toon-format/toon-format) 格式，默认按字数截断长消息，并在输出中附带下一步命令建议，降低上下文占用。
- **只读 SQL 兜底**：内置 `schema` 与 `sql` 命令，可直接对本地快照执行只读 `SELECT` / `WITH` 统计查询。

## 安装

### 方式一：下载预编译二进制（推荐）

前往 [GitHub Releases](https://github.com/CNife/dingtalk-reader-cli/releases) 下载对应平台的压缩包（支持 `linux` / `darwin` / `windows` × `amd64` / `arm64`），解压后将 `dingtalk-reader` 放入 `PATH` 即可。发布页附有 `checksums.txt` 与 GitHub build provenance 证明。

### 方式二：通过 `go install`

```sh
go install github.com/CNife/dingtalk-reader-cli/cmd/dingtalk-reader@latest
```

### 方式三：从源码构建

需要 Go 1.27+（纯 Go 构建，无需 C 编译器）：

```sh
make install
# 或仅构建到当前目录
go build -o dingtalk-reader ./cmd/dingtalk-reader
```

## 快速开始

### 1. 准备本地快照

```sh
dingtalk-reader sync
```

该命令会自动定位本机钉钉账号目录，将消息解密导出到本地只读快照目录（默认 `~/.local/share/dingtalk-reader-cli`）；源数据无变化时重复执行会直接跳过。日常查询命令默认先做无锁指纹快检，检测到源库变化会自动加锁重建快照，因此首次手动 `sync` 仅用于提前准备快照或排障。

### 2. 查看首页概览

直接运行无参命令，查看快照时间、未读统计与最近活跃会话：

```sh
dingtalk-reader
```

输出示例（TOON 格式）：

```yaml
bin: ~/go/bin/dingtalk-reader
description: 只读查看本机钉钉会话、未读与消息，不联网、不写钉钉源目录。
snapshot:
  synced_at: 2026-12-20 10:15:00
  latest_message_at: 2026-12-20 10:12:48
  conversations: 142
  unread_conversations: 2
  unread_messages: 5
unread[2]{cid,kind,title,unread,last_at}:
  g1001,group,项目周会群,3,2026-12-20 10:12:48
  10001:20002,single,张三,2,2026-12-20 09:40:12
help[3]:
  - dingtalk-reader unread
  - dingtalk-reader messages <cid> --limit 30
  - dingtalk-reader search "<关键词>"
```

### 3. 日常查询

```sh
# 看所有未读会话与最新几条未读消息
dingtalk-reader unread

# 找出等自己回复的会话（最近 7 天）
dingtalk-reader conversations --awaiting-reply

# 按关键词全库搜索（多词 AND，引号为精确短语）
dingtalk-reader search 发布 回滚 --from -7
dingtalk-reader search "接口超时" --from -30
dingtalk-reader search 发布 回滚 --any

# 读取指定会话的最近消息，或围绕某条消息看上下文
dingtalk-reader messages g1001 --limit 30
dingtalk-reader messages g1001 --around 98765 --context 5 --full
```

## 命令一览

完整参数、默认值与过滤条件请直接运行 `dingtalk-reader --help` 或 `dingtalk-reader <命令> --help`。

| 命令 | 用途 |
|---|---|
| `dingtalk-reader` | 首页概览（快照摘要、未读与最近活跃会话） |
| `sync` | 手动从本机钉钉同步最新消息到本地只读快照（`--force` 强制重建；查询命令默认自动按指纹同步） |
| `status` | 查看快照路径、账号、同步时间与统计信息 |
| `conversations [QUERY]` | 列出会话，支持位置查询词或 `--keyword`、群类型、未读、待回复等筛选 |
| `unread` | 未读会话及最近未读消息正文速览 |
| `messages [<cid>[,<cid>...]]` | 读取单会话、多会话批量或跨会话消息流，支持 `--cid`、上下文跳转与按会话分组 |
| `search <词...>` | 全库搜索消息正文、引用、卡片、转发与附件描述（默认 AND，`--any` 为 OR） |
| `message <cid> <mid>` / `message <mid>` | 查看单条消息完整详情、引用链（`--quote-chain`）与纯正文（`--body-only`） |
| `contacts [查询词...]` | 按姓名、昵称、拼音、别名或 UID 查找联系人与共同群，支持多词批量核对 |
| `members <cid>` | 列出群成员、群昵称与发言次数 |
| `schema [表名]` | 查看只读快照的公开表结构、索引与查询示例 |
| `sql "<查询>"` | 对本地快照执行单条只读 `SELECT` / `WITH` 查询 |
| `version` / `help` | 查看版本（`-v` / `-V` / `--version`）与帮助 |

## 常用场景

### 查看未读与待回复

```sh
dingtalk-reader unread --max-messages 5 --no-bots
dingtalk-reader conversations --awaiting-reply --awaiting-since -7
dingtalk-reader messages --from today --mentions-me
```

### 浏览消息与上下文

```sh
# 读取某天完整消息（不截断）
dingtalk-reader messages g1001 --date 2026-12-20 --full

# 跨会话拉取最近消息并按会话分组
dingtalk-reader messages --from -3 --group-by-conv --limit 100

# 查看单条消息详情、引用链与纯正文
dingtalk-reader message g1001 98765 --quote-chain
dingtalk-reader message g1001 98765 --body-only
```

### 搜索与联系人排查

```sh
# 查某人在某群发过的消息
dingtalk-reader search 验收 --sender 张三 --cid g1001

# 命中周围附带邻近消息，多词改为 OR 匹配
dingtalk-reader search 迁移 方案 --context 2 --any

# 查联系人及共同群、查群内成员
dingtalk-reader contacts 张三 李四 --fields groups,alias
dingtalk-reader members g1001 --keyword 张
```

### 时间参数写法

`--date`、`--from`、`--to`、`--active-since`、`--awaiting-since` 均支持以下格式：

- 相对时间：`today`、`yesterday`、`-7`（7 天前）、`-2h`、`-30m`
- 绝对时间：`2026-12-20`、`2026-12-20 14:30`、`2026-12-20T14:30:00+08:00`

### 进阶：只读 SQL 查询

```sh
# 查看可用表与表结构
dingtalk-reader schema
dingtalk-reader schema messages

# 执行只读统计查询（支持 ? 参数绑定）
dingtalk-reader sql "SELECT cid, count(*) AS n FROM messages WHERE created_at >= ? GROUP BY cid ORDER BY n DESC LIMIT 10" --param 1766188800000
```

## 使用要点

- **何时刷新数据**：查询命令默认先以无锁 `os.Stat` 指纹快检源库，源库变化时自动加锁重建快照，未变化时直接读取现有快照；本机无钉钉源库但已有快照时自动降级只读。全局 `--no-sync` 可跳过自动同步，`dingtalk-reader sync --force` 可强制重建。
- **正文截断与扩展字段**：列表默认截断至 300 字、单条/上下文默认 1000 字，加 `--full` 查看完整全文；默认只输出核心列，需要引用、附件、卡片、表情回应等元数据时通过 `--fields` 按需追加（如 `--fields quote,attachments` 或 `--fields all`）。`message --body-only` 直接输出未转义多行正文，适合长消息消费。
- **全局参数与环境变量**：
  - `--data DIR`（`DINGTALK_READER_DATA`）：自定义快照与数据目录，默认 `~/.local/share/dingtalk-reader-cli`（遵循 `XDG_DATA_HOME`）
  - `--dingtalk-dir DIR`（`DINGTALK_DIR`）：手动指定钉钉账号目录
  - `--uid UID`（`DINGTALK_UID`）：手动指定钉钉数字 UID
  - `--verbose`：输出调试日志到 stderr
  - `--no-sync`：跳过查询前自动同步，仅读取现有快照
- **退出码**：`0` 成功 · `1` 运行错误 · `2` 参数错误 · `3` 尚无快照（先运行 `sync`）。

## 给 AI Agent 使用

`dingtalk-reader` 面向终端与 AI Agent 双重场景设计，可直接作为工具指令交给 Claude Code、Codex、OpenCode、omp 等使用：

- 所有查询结果与错误默认通过 stdout 以紧凑 TOON 格式输出，减少冗余标记与 token 消耗（`message --body-only` 输出纯多行正文）；
- 响应自带 `help[]` 下一步命令提示，Agent 无需预读冗长文档即可完成多轮下钻（如翻页、`--full` 查看全文、展开上下文）；
- 仅提供只读能力，不含发消息、修改或同步外泄风险。

推荐给 Agent 的基础工作流：直接 `dingtalk-reader unread` / `search`（查询前自动按指纹同步）→ `messages --around` 或 `message --full` / `message --body-only`。

## 常见问题

- **提示找不到钉钉账号目录或无法识别 UID**：确认钉钉桌面客户端已在本机登录过；若客户端安装在非默认路径或本机有多个账号，通过 `--dingtalk-dir` 与 `--uid`（或对应环境变量）显式指定。
- **macOS 提示无权限读取钉钉数据**：在「系统设置 → 隐私与安全性」中授予所用终端访问对应目录（或完全磁盘访问）的权限后重试。
- **提示 `NO_SNAPSHOT`（退出码 3）**：本机无可用源库且尚无快照；登录钉钉客户端后运行 `dingtalk-reader sync` 生成快照。
- **查不到最新消息**：查询命令默认按源库指纹自动同步；若本机源库不可用或怀疑快照损坏，可运行 `dingtalk-reader sync --force` 重建。

### 图片读取范围

`messages --fields images` 与 `message` 输出中的 `images[]` 汇总消息可离线解析的图片信息，来源包括：

- 单独图片消息：合并 `im_image_info` 与原始消息 `content` 中的 `filepath`、`url`、`blurredPath` 候选；
- 富文本与引用消息：`attachments[].extension.markdown` 图片链接、`payload` / `payloadV2` 图片项，以及 `sourceMessageModel` 递归内容（深度上限 10，带访问集合防环）；
- 引用原消息回溯：按 `md_original_mid` / `md_original_cid`、`sourceMessageModel.messageId` / `conversationId`、`topicSourceMsgId` / `topicSourceCid` 回溯原消息补充候选，优先本地缓存路径；
- 链接预览图：`linkCardInfos[].img` 与 `linkCardInfo.img`；
- 系统消息：附件扩展中的 `imageUrl` 与 `markdown` 图片。

同一图片的多来源候选按去除缩略后缀的 URL 基名、本地路径与媒体标识合并去重，读取时按本地原图、缩略图、兜底候选的顺序选择可用文件；`cached`、`local_path`、`file_size` 在读取时按当前本地文件状态重新计算。有 URL 但本地未缓存的图片在正文保持 `[图片(未缓存)]`，URL 仅出现在 `images[]`，不写入 `message_links`。

`dingtalk-reader` 不下载图片 URL、不做 OCR 或图像内容识别；不解析服务端 Wave 卡片，不把 `biz_custom_media_id` 当作图片路径，也不展开合并转发中的嵌套消息。

## 隐私与安全

- 严格只读钉钉账号目录，不修改源数据库与 WAL 文件。
- 完全离线运行，不包含联网逻辑或自更新命令。
- 本地明文快照保存在用户专属数据目录中（目录权限 `0700`，文件权限 `0600`），日志与报错不输出 UID、联系人姓名、会话名或消息内容。
- 仅限读取本人设备上的本人数据；请自行确保数据访问合法合规。

## 开发与测试

```sh
go vet ./...
go test ./...
```

## 许可与致谢

本项目采用 [MIT 许可证](LICENSE) 发布。

核心账号发现、解密、WAL 回放与消息读取实现派生自 [dingtalk-agent](https://github.com/qqshow/dingtalk-agent)（MIT，HEAD `79ea985`），详见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
