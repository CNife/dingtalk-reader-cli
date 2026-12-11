# dingtalk-reader-cli

只读钉钉消息读取 CLI。从 [dingtalk-agent](https://github.com/qqshow/dingtalk-agent) 剥离纯只读读取能力，不含桌面托盘、WebView、HTTP/WebUI、MCP、AI、通知、自动更新、定时调度与日历聚合。

## 功能

- 自动发现本机钉钉账号目录（`*_v3` / `*_v2`），从客户端日志识别真实数字 UID。
- 原生解密：AES-128-ECB 按块解密 `dingtalk.db`，回放并校验 `dingtalk.db-wal`（页大小须与主库一致），生成不可变明文快照；绝不写入钉钉源目录。
- 读取单聊、群聊、项目群的历史消息：文本、富文本、引用（自动解析被引用的原文）、卡片与互动卡片、合并转发、媒体、名片、日程、附件、图片缓存状态、回应表情、@ 提及。
- JSON（默认）与 Text 两种输出，明确退出码，`-v` 调试日志只输出到 stderr。
- 不联网，不解密 `calendar_v2.db`。

## 安装

```sh
go build -o dingtalk-reader ./cmd/dingtalk-reader
```

或：

```sh
go install github.com/CNife/dingtalk-reader-cli/cmd/dingtalk-reader@latest
```

需要 Go 1.27+。唯一三方依赖是纯 Go 的 `modernc.org/sqlite`，不需要 CGO。

## 数据目录

默认 `~/.local/share/dingtalk-reader-cli`（遵循 `XDG_DATA_HOME`）。可用 `--data` 或 `DINGTALK_READER_DATA` 覆盖。

明文快照位于 `<data>/decrypted/dingtalk_<时间戳>.db`，`<data>/decrypted/current` 指向当前快照。旧快照会在同步后自动清理。

## AI 技能

[`skills/dingtalk-reader/SKILL.md`](skills/dingtalk-reader/SKILL.md) 供 Agent 按快照策略同步、两步定位会话、选择翻页方向与输出格式；参数细节仍以 `--help` 为准。

## 用法

```sh
# 解密一次最新数据
dingtalk-reader sync

# 强制重建快照（忽略源库指纹短路）
dingtalk-reader sync --force

# 会话列表：置顶优先，按最后活跃倒序
dingtalk-reader conversations --keyword 项目 --type group --limit 20
dingtalk-reader conversations --unread-only --format text

# 某个会话的消息：按时间正序
dingtalk-reader messages 42424242:77777777 --limit 50
dingtalk-reader messages g123 --date 2026-12-07 --format text
dingtalk-reader messages g123 --from -7 --to today

# 全库搜索：按时间倒序，附带会话名与 cid
dingtalk-reader search 部署失败 --limit 20
dingtalk-reader search 周报 --cid g123 --format text
```

日期参数支持 `YYYY-MM-DD`、`today`、`yesterday`、`-N`（N 天前）。

`--limit` 默认 50，`0` 表示不限制。`messages` 的 `--offset 0` 是最近一页，继续翻页会向更早的消息移动。

### 同步策略

读取命令（`conversations` / `messages` / `search`）默认直接读已有快照，不访问钉钉数据库。需要实时数据时显式加 `--sync`。尚无快照且未加 `--sync` 时，命令以退出码 3 结束并提示先执行 `dingtalk-reader sync`。

快照会记录同步时的账号 UID；显式指定 `--uid`（或 `DINGTALK_UID`）且与快照不一致时，读取命令以退出码 1 结束，需先重新 `sync`。

`sync` 会比较 `dingtalk.db` 与 `dingtalk.db-wal` 的大小和修改时间；未变化时直接短路，输出 `skipped: true`。

### 全局参数

| 参数 | 环境变量 | 说明 |
|---|---|---|
| `--data` | `DINGTALK_READER_DATA` | 数据目录 |
| `--dingtalk-dir` | `DINGTALK_DIR` | 钉钉账号目录，默认自动查找 |
| `--uid` | `DINGTALK_UID` | 钉钉数字 UID，默认自动识别 |
| `--format json\|text` | - | 输出格式，默认 `json` |
| `-v` | - | 调试日志输出到 stderr |

### 退出码

| 退出码 | 含义 |
|---|---|
| 0 | 成功 |
| 1 | 运行错误（解密失败、数据库损坏等） |
| 2 | 参数错误 |
| 3 | 尚无快照，需要先运行 `sync` 或加 `--sync` |

## 隐私与安全

- 严格只读钉钉账号目录，不修改源数据库及其 WAL。
- 不联网。
- 日志、错误信息与同步状态不打印 UID、盐值、联系人姓名、会话名或消息正文。
- `sync` 的 JSON 输出只包含耗时、WAL 帧数、最新消息时间、会话数、用户数与是否跳过。
- 仅限读取本人设备上的本人数据；使用者须确保对数据拥有合法访问权限并自行承担合规责任。

## 测试

```sh
go test ./...
```

端到端测试会在临时目录构造加密 V3（`user_config` 盐 + 数据库 + WAL）与 V2 夹具，运行编译产物走通 `sync -> 二次跳过 -> conversations -> messages -> search`，并核验源文件零变化与日志脱敏。

## 许可

本项目以 MIT 许可发布，见 [LICENSE](LICENSE)。

核心实现派生自 [dingtalk-agent](https://github.com/qqshow/dingtalk-agent)（MIT，HEAD `79ea985`），版权归上游贡献者；上游声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
