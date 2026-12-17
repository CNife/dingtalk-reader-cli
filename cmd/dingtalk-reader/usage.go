package main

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
  --verbose            输出调试日志到 stderr
  -h, --help           查看帮助

输出统一为 TOON；版本输出与帮助为纯文本。
退出码: 0 成功，1 运行错误，2 参数错误，3 尚无快照`

const rootUsage = `dingtalk-reader — 只读钉钉消息读取 CLI

用法:
  dingtalk-reader              查看首页概览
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
  message       读取单条消息详情
  schema        查看公开表清单与表结构
  sql           执行只读 SELECT/WITH 查询
  version       输出版本
  help [命令]   查看帮助

版本旗标:
  dingtalk-reader -v           输出裸版本号
  dingtalk-reader -V           输出裸版本号
  dingtalk-reader --version    输出裸版本号
  dingtalk-reader version --verbose  输出详细构建单行

每个子命令都支持 --help，包含完整参数、时间格式与示例。
列表与详情类命令支持 --fields 追加字段、--full 关闭正文截断。

` + timeHelp + `

` + globalHelp + `

常见组合:
  dingtalk-reader sync
  dingtalk-reader conversations --unread-only
  dingtalk-reader unread --max-messages 5
  dingtalk-reader messages --date today --limit 20
  dingtalk-reader messages g1 --around 12345 --context 3
  dingtalk-reader search "部署 失败" --from -7
  dingtalk-reader message g1 12345 --full
  dingtalk-reader schema messages
  dingtalk-reader sql "SELECT cid, count(*) AS n FROM messages GROUP BY cid ORDER BY n DESC LIMIT 10"
`

const syncUsage = `用法:
  dingtalk-reader sync [--force]

把钉钉账号目录中的加密 dingtalk.db 与 WAL 解密为不可变明文快照。
源库大小和修改时间未变化时跳过解密（status: unchanged、skipped: true）。
绝不写入钉钉源目录。

参数:
  --force   忽略指纹短路，强制重建快照

示例:
  dingtalk-reader sync
  dingtalk-reader sync --force

` + globalHelp + `
`

const statusUsage = `用法:
  dingtalk-reader status [--fields LIST]

只读查看当前快照：快照路径、账号 UID、同步时间、最新消息时间、
会话/未读/用户/消息计数。不创建或修改数据目录。

参数:
  --fields LIST   追加字段：synced_at_ms, latest_message_time, all

示例:
  dingtalk-reader status
  dingtalk-reader status --fields all

` + globalHelp + `
`

const versionUsage = `用法:
  dingtalk-reader version [--verbose]

输出版本号，默认输出单行裸版本号。

参数:
  --verbose   输出详细构建单行（版本、commit、构建时间与 Go 版本）

示例:
  dingtalk-reader version
  dingtalk-reader version --verbose
  dingtalk-reader --version

` + globalHelp + `
`

const conversationsUsage = `用法:
  dingtalk-reader conversations [参数]

列出会话，默认置顶优先、再按最后活跃时间倒序。默认列:
  cid, kind, title, unread, last_at（kind 为 single|group|project|bot）

参数:
  --keyword K          关键词；匹配会话名、cid，单聊还匹配对方姓名、昵称、拼音与别名
  --type single|group  只列单聊或群聊
  --project-only       只列项目群
  --no-bots            排除机器人会话
  --unread-only        只列桌面端未读数大于 0 的会话
  --awaiting-reply     只列等待我回复的会话，追加 awaiting_sender, awaiting_at, awaiting_text
  --awaiting-since T   待回复的时间下限，默认 -7；all 表示不限
  --no-top             忽略置顶排序，全部按最后活跃时间倒序
  --active-since T     只列 T 之后有活动的会话
  --include-archived   包含已归档会话（默认排除）
  --limit N            默认 50，0 表示不限制
  --offset N           默认 0
  --fields LIST        追加字段：member_count, is_top, is_archived, owner_id,
                       other_uid, create_at, last_modify, all
  --full               不截断 awaiting_text（默认 300 字）
  --sync               先同步再读

示例:
  dingtalk-reader conversations --keyword 项目 --type group
  dingtalk-reader conversations --awaiting-reply --full
  dingtalk-reader conversations --fields member_count,is_top

` + timeHelp + `

` + globalHelp + `
`

const unreadUsage = `用法:
  dingtalk-reader unread [参数]

列出桌面端未读数大于 0 的会话及最近未读正文。默认会话列:
  cid, kind, title, unread, flags, last_at；消息列: mid, at, sender, text

参数:
  --max-messages N   每个会话最多返回的未读正文条数，默认 5
  --no-bots          排除机器人会话
  --full             不截断正文（默认 300 字）
  --sync             先同步再读

示例:
  dingtalk-reader unread
  dingtalk-reader unread --max-messages 10 --full

` + globalHelp + `
`

const contactsUsage = `用法:
  dingtalk-reader contacts [QUERY] [参数]

搜索联系人。默认列: uid, name, single_cid, groups_count
QUERY 匹配姓名、昵称、拼音、别名或 uid；省略时列出联系人。

参数:
  --no-bots          排除机器人
  --limit N          默认 50，0 表示不限制
  --offset N         默认 0
  --fields LIST      追加字段：groups（共同群）, alias, aliases, all
  --sync             先同步再读

示例:
  dingtalk-reader contacts 张三
  dingtalk-reader contacts zhang --fields alias,groups
  dingtalk-reader contacts --limit 200

` + globalHelp + `
`

const membersUsage = `用法:
  dingtalk-reader members <cid> [参数]

列出群成员、群昵称与发言次数。默认列: uid, name, role, messages

参数:
  --keyword K        过滤姓名、昵称、别名、群昵称或 uid
  --limit N          默认 100，0 表示不限制
  --offset N         默认 0
  --fields LIST      追加字段：group_nick, alias, aliases, is_owner, is_bot, all
  --sync             先同步再读

示例:
  dingtalk-reader members g1
  dingtalk-reader members g1 --keyword 张 --fields group_nick,is_owner

` + globalHelp + `
`

const messagesUsage = `用法:
  dingtalk-reader messages [<cid>] [参数]

读取消息。给出 <cid> 时按时间正序；省略时跨会话按时间倒序。
默认列: 单会话 mid, at, sender, text；跨会话 mid, cid, conv, at, sender, text

参数:
  --date D            指定某一天（仅日期）
  --from T            起始时间（含）
  --to T              结束时间（不含）
  --sender S          发送者姓名、别名、昵称、拼音或 UID
  --mentions-me       只看 @我 的消息
  --mentions-all      只看 @所有人 的消息
  --around MID        以指定消息为中心取前后上下文，必须同时给出 <cid>
  --context N         --around 的前后条数，默认 5，0 表示只取该条
  --before-count N    --around 前侧条数（0-50），与 --context 显式互斥
  --after-count N     --around 后侧条数（0-50），与 --context 显式互斥
  --content-type LIST 按 content_kind 过滤，逗号分隔（--around 时仅过滤邻近消息）
  --quote-chain       --around 时沿引用关系展开锚点的向上引用链（默认最多 10 层）
  --no-bots           排除机器人会话与机器人发送的消息
  --group-by-conv     按会话分组
  --include-recalled  包含已撤回消息（默认过滤）
  --limit N           默认 50，0 表示不限制
  --offset N          默认 0
  --fields LIST       追加字段：sender_id, content_type, created_at, quote, card,
                       attachments, images, reactions, at_ids, flags, all
  --full              不截断正文（列表默认 300 字，--around 默认 1000 字）
  --sync              先同步再读

--date 与 --from/--to 互斥；--around 与 --date/--from/--to/--sender/
--mentions-me/--mentions-all/--group-by-conv 互斥，且不应用 --limit/--offset。
--before-count/--after-count 仅用于 --around，未传的一侧沿用 --context（默认 5）。

` + timeHelp + `

` + globalHelp + `

示例:
  dingtalk-reader messages g1 --date 2026-12-11
  dingtalk-reader messages g1 --from -2h --fields sender_id
  dingtalk-reader messages --from today --mentions-me
  dingtalk-reader messages --group-by-conv --limit 100
  dingtalk-reader messages g1 --around 12345 --context 3
  dingtalk-reader messages g1 --around 12345 --before-count 8 --after-count 2
  dingtalk-reader messages g1 --around 12345 --quote-chain --content-type file,card
`

const searchUsage = `用法:
  dingtalk-reader search <词...> [参数]

全库搜索消息正文、卡片、引用原文、合并转发摘要、名片与附件描述。
多个参数按 AND 匹配；引号包住的一个参数表示精确短语。
默认列与跨会话 messages 相同: mid, cid, conv, at, sender, text

参数:
  --cid CID           只搜指定会话
  --type single|group 只搜单聊或群聊
  --content-type LIST 按 content_kind 过滤，逗号分隔
  --no-bots           排除机器人会话与机器人发送的消息
  --from T            起始时间（含）
  --to T              结束时间（不含）
  --sender S          发送者姓名、别名、昵称、拼音或 UID
  --mentions-me       只看 @我 的消息
  --include-recalled  包含已撤回消息（默认过滤）
  --limit N           默认 50，0 表示不限制
  --offset N          默认 0
  --fields LIST       追加字段：sender_id, content_type, created_at, quote, card,
                       attachments, images, reactions, at_ids, flags, all
  --snippet-chars N   未传 --full 时围绕首个命中位置截取 N 字（1-2000，默认 300）
  --context N         每条命中内联返回同会话前后 N 条邻近消息（0-6，默认 0）
  --fallback or       仅 AND 零命中时放宽为 OR 重试，触发时输出 fallback: or
  --full              不截断正文
  --sync              先同步再读

` + timeHelp + `

` + globalHelp + `

示例:
  dingtalk-reader search 部署 失败
  dingtalk-reader search "部署 失败" --from -7
  dingtalk-reader search 周报 --cid g1 --sender 张三
  dingtalk-reader search 部署 失败 --fallback or --context 2
  dingtalk-reader search 周报 --content-type card,file
`

const messageUsage = `用法:
  dingtalk-reader message <cid> <mid> [参数]

按 (cid, mid) 读取单条消息详情，不过滤机器人与已撤回消息。
已撤回等状态标在 flags；元数据（quote/card/attachments/images/
reactions/media/contact/ding/at_ids）按需展示。默认正文截断 1000 字。

参数:
  --full         输出完整正文，不截断
  --quote-chain  沿 (quote_cid, quote_mid) 向上展开引用链（默认最多 10 层）
  --sync         先同步再读

示例:
  dingtalk-reader message g1 12345
  dingtalk-reader message g1 12345 --full
  dingtalk-reader message g1 12345 --quote-chain

` + globalHelp + `
`

const schemaUsage = `用法:
  dingtalk-reader schema [table]

不带参数时列出全部公开表（meta、conversations、users、group_members、
messages、message_mentions、message_links）的用途与行数；带表名时输出
字段名、类型、约束、索引与 2 条常用只读 SQL 示例。

示例:
  dingtalk-reader schema
  dingtalk-reader schema messages
  dingtalk-reader schema message_links

` + globalHelp + `
`

const sqlUsage = `用法:
  dingtalk-reader sql "<SELECT/WITH>" [选项]

执行单条只读 SQL 查询（SELECT/WITH）。禁止写/DDL/ATTACH/DETACH/
SAVEPOINT/REINDEX/ANALYZE 与多语句；仅允许一条语句，尾部可带空白与注释。
输出 TOON：count、columns[]、rows[]、truncated、stale（仅过期时）、help[]。

参数:
  --param V           绑定一个 ? 位置参数，可重复
  --limit N           返回行数上限（1-1000，默认 200）
  --full              关闭单元格 300 字截断
  --sync              先同步再读

示例:
  dingtalk-reader sql "SELECT count(*) AS n FROM messages"
  dingtalk-reader sql "SELECT mid, text FROM messages WHERE cid = ? AND content_kind = ? LIMIT 5" --param g1 --param file
  dingtalk-reader sql "WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<5) SELECT x FROM n"

` + globalHelp + `
`
