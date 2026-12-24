---
name: dingtalk-reader
description: 只读查看本机钉钉会话、未读与消息，不联网、不写钉钉源目录。查询命令默认自动同步，输出 TOON。
---

# dingtalk-reader

`dingtalk-reader — 只读钉钉消息读取 CLI`

## 命令速查
- `dingtalk-reader sync [--force]` — 解密最新钉钉数据，生成只读明文快照
- `dingtalk-reader status [--fields LIST]` — 查看当前快照路径、账号、同步时间与统计
- `dingtalk-reader conversations [QUERY] [参数]` — 列出会话（关键词、未读、待回复、项目群等过滤）
- `dingtalk-reader unread [参数]` — 未读会话与最近未读正文速览
- `dingtalk-reader contacts [QUERY...] [参数]` — 搜索联系人（可多词批量核对）
- `dingtalk-reader members <cid> [参数]` — 列出群成员、群昵称与发言次数
- `dingtalk-reader messages [<cid>[,<cid>...]] [参数]` — 读取消息：单/多会话或跨会话消息流，可跳转上下文
- `dingtalk-reader search <词...> [参数]` — 全库搜索（多词 AND，--any 为 OR，引号短语）
- `dingtalk-reader message <cid> <mid> [参数] | message <mid> [参数]` — 读取单条消息详情（支持单参 mid、--body-only）
- `dingtalk-reader schema [table]` — 查看公开表清单与表结构
- `dingtalk-reader sql "<SELECT/WITH>" [选项]` — 执行只读 SELECT/WITH 查询
- `dingtalk-reader version [--verbose]` — 输出版本
- `dingtalk-reader help [命令]` — 查看帮助

## 全局参数
- `--data DIR` 数据目录（默认 $DINGTALK_READER_DATA 或 ~/.local/share/dingtalk-reader-cli）
- `--dingtalk-dir DIR` 钉钉账号目录（默认自动查找，可用 DINGTALK_DIR）
- `--uid UID` 钉钉数字 UID（默认自动识别，可用 DINGTALK_UID）
- `--verbose` 输出调试日志到 stderr
- `--no-sync` 跳过查询前自动同步，仅读取现有快照
- `-h, --help` 查看帮助

## 输出与行为
- 输出统一为 TOON；版本输出、帮助与 message --body-only 为纯文本。
- 退出码: 0 成功，1 运行错误，2 参数错误，3 尚无快照
- 查询命令默认自动同步（无锁指纹快检，源库变化时加锁重建；离线无源库时降级只读已有快照）；`--no-sync` 跳过自动同步，`sync --force` 强制重建。
- 列表默认 300 字、单条与上下文默认 1000 字截断，`--full` 关闭；`--fields` 追加字段或 `all`。
- 长消息正文用 `message <cid> <mid> --body-only` 输出纯多行正文；引用链用 `message <cid> <mid> --quote-chain`。
- 批量能力：`messages cid1,cid2` 或 `--cid cid1,cid2`、`contacts 张三 李四`、`search 词1 词2 --any`。

## 常用工作流
```
dingtalk-reader conversations --unread-only
dingtalk-reader unread --max-messages 5
dingtalk-reader messages g1,g2 --from -7
dingtalk-reader messages g1 --around 12345 --context 3
dingtalk-reader search "部署 失败" --from -7
dingtalk-reader search 部署 失败 --any
dingtalk-reader message g1 12345 --fields all --full
dingtalk-reader message 12345 --body-only
dingtalk-reader contacts 张三 李四 --fields groups
dingtalk-reader schema messages
```
