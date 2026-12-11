---
name: dingtalk-reader
description: 读取、搜索或汇总本机钉钉聊天记录、会话、未读消息，或提到 dingtalk-reader / DingTalk 时调用：先按快照策略同步，再按会话定位、翻页与格式规则查询。
---

# DingTalk Reader

dingtalk-reader 只读本机钉钉消息：先把加密库解密为不可变明文快照，再从快照查询会话与消息。不写钉钉源目录、不联网；同一轮查询复用同一份快照，不反复触发同步。

## 心智模型

- **本地明文快照**：`sync` 生成 `<data>/decrypted/dingtalk_<时间戳>.db`，`current` 指向当前快照，旧快照同步后自动清理。读取命令默认只读这份快照，不访问钉钉源库。
- **指纹短路**：`sync` 用账号目录、UID 与 `dingtalk.db` / `dingtalk.db-wal` 的大小和修改时间算指纹；未变化直接跳过（输出 `skipped: true`），不重复解密。`--force` 只在怀疑快照异常时强制重建，常规同步不加。
- **自动发现**：账号目录与 UID 默认自动发现（数字 UID 从客户端日志识别）；只有自动识别出错时才显式指定。
- **可见消息**：查询只返回 `recallStatus = 0` 的消息，已撤回消息不会出现，无需自行过滤。
- **排序**：`conversations` 置顶优先、再按最后活跃倒序；`messages` 按时间正序；`search` 按时间倒序。
- **翻页**：`messages --offset 0` 是最近一页，offset 增大向更早移动；`search` 的 offset 同样从最新向更早推进；`conversations` 的 offset 沿既有排序向后取。
- **日期与互斥**：日期按本机时区解析为整日区间（当日 0 点起、次日 0 点止，含起不含止）；`--date` 与 `--from` / `--to` 互斥，不可同时给出。
- **搜索范围**：`search` 覆盖全部会话表，命中文本取自消息正文、卡片、引用原文、合并转发摘要、名片与附件描述；结论以快照内容为准，命令不联网补数据。

## 当前 Agent 的用法

- 查最新数据：读取命令加 `--sync` 先刷新，或先单独执行 `dingtalk-reader sync`；同轮后续查询直接读快照，不重复同步。
- 两步定位：先 `conversations` 拿 cid，再用 `messages <cid>` 或 `search <词> --cid <cid>` 查具体消息。

```sh
dingtalk-reader conversations --keyword 项目 --format text
dingtalk-reader messages <cid> --date 2026-12-07 --format text
```

- 浏览或总结用 `--format text`，输出可读的会话行与消息行，并就地渲染图片缓存状态与附件信息；需要 `total`、卡片结构或引用/回应/媒体等结构化字段时用默认 JSON。
- JSON 的 `total` 是命中总数，配合 `--limit` / `--offset` 判断是否需要继续翻页。
- text 就地渲染消息自身内容：图片显示为 `[图片(原图): 路径]` / `[图片(缩略图): 路径]` / `[图片(未缓存)]`，附件显示为 `[文件: 名称 (大小) 路径]`（仅限带文件名的附件；未下载标 `(未下载)`，无正文时追加到行尾）；`image_info` 与 `attachments[].local_path` / `local_available` 等精确字段只在 JSON 中。
- 汇总类任务先 `conversations --unread-only` 或 `search` 定范围，再按需取消息正文，不逐条遍历所有会话。
- 参数名、取值与完整用法查 `dingtalk-reader --help` 及子命令的 `--help`，本技能不复述参数表。

## 状态不符时

- 退出码 3：尚无快照，先执行 `dingtalk-reader sync`，或给本次命令加 `--sync`。
- 退出码 1 且提示 UID 不一致：快照属于另一账号，重新 `sync` 后再查，不用 `--uid` 绕过。
- 退出码 2 是参数错误，回到 `--help` 核对取值；退出码 1 的运行错误多见于解密失败或数据库损坏。
- 提示并发忙碌：另一个同步正在进行，等它结束后重试，不并发启动多个同步。
- 快照可疑但指纹未变：这时才用 `sync --force` 重建，并确认数据目录与 UID 指向正确账号。

## 排查

- 加 `-v` 看脱敏调试日志（输出到 stderr），定位同步跳过、解密失败与查询异常；日志不打印 UID、盐值、联系人、会话名或消息正文。
- 参数与行为以 `--help` 和退出码为准；仍无法解释时查阅 [项目源码](https://github.com/CNife/dingtalk-reader-cli)。
