import ael
import ael.impl
import ael.ref

ael.Component("cli") {
    runtime = "subprocess_cli"
    title = "命令行入口"
    statement = "按子命令建立独立 pflag FlagSet，在触碰 vault/SQLite 前校验参数，输出纯 TOON（版本与 --help 为纯文本），并把失败以 TOON 写 stdout 与退出码映射；包含 schema 自省与 sql 只读逃生舱。"
    uses = [
        ael.Use(ref.component("vault")) {
            purpose = "打开数据目录、读取当前快照并执行同步。"
        }
        ael.Use(ref.component("reader")) {
            purpose = "对当前快照执行会话、消息、搜索与未读查询。"
        }
    ]
    implements = [ref.interface("cli_api")]
    satisfies = [
        ref.requirement("readonly_cli")
        ref.requirement("cli_output_contract")
    ]
    preserves = [ref.invariant("exit_code_contract")]
}

ael.Invariant("exit_code_contract") {
    category = "safety"
    scope = [ref.component("cli")]
    title = "退出码契约"
    statement = "命令成功返回 0，运行错误返回 1，参数错误返回 2，尚无快照返回 3。"
    description = "调用脚本依赖退出码区分失败类别；错误以 TOON error/code/help 输出到 stdout，帮助与 version 返回 0，stderr 仅保留 --verbose 调试日志。"
}

ael.Operation(ref.component("cli"), "dispatch") {
    title = "命令分发"
    statement = "解析全局参数与子命令，裸跑输出只读首页，短路裸 -v/-V/--version，按子命令分发并把错误映射为退出码。"
    effects = { has = ["io"] }
    pre = [
        "参数列表允许省略子命令；省略时输出 Content-first TOON 首页，无快照也优雅降级返回 0。"
        "显式 --format 与未知参数在触碰 vault/SQLite 前拒绝。"
    ]
    post = [
        "成功输出 TOON；版本输出与 --help 输出纯文本；未知命令、非法参数与互斥参数返回 2。"
        "运行期失败返回 1，无快照返回 3。"
        "裸 -v/-V/--version 输出裸版本号并返回 0；子命令误传 -v 返回 2 并提示 --verbose。"
    ]
    errors = {
        UsageError = "未知子命令、非法或未知 flag、显式 --format 时以 stdout TOON VALIDATION_ERROR 与退出码 2 返回。"
        RuntimeError = "命令执行返回错误时以 stdout TOON 错误与退出码 1 返回；--verbose 调试日志可写 stderr。"
        NoSnapshot = "尚无快照时返回 stdout TOON NO_SNAPSHOT 与退出码 3，并附 sync 提示。"
    }
    preserves = [ref.invariant("exit_code_contract")]
}

ael.Operation(ref.component("cli"), "sync") {
    title = "同步命令"
    statement = "执行一次快照同步并输出 TOON 同步摘要（status、skipped、duration_ms、wal_frames、latest_message_at、conversations、users）。"
    calls = [ref.component("vault").operation("sync")]
    effects = { has = ["io", "blocking"] }
    post = [
        "成功时输出 skipped、耗时、WAL 帧数与库内统计；无变化时输出 status: unchanged、skipped: true 并返回 0。"
        "latest_message_at 与 status/首页一致，按排除已撤回消息后的最新可见消息时间输出。"
        "查询命令默认按源库指纹自动触发同步，sync 保留为手动入口并支持 --force 忽略指纹重建；全局 --no-sync 跳过自动同步。"
        "无账号、数据目录重叠或解密失败时返回对应错误与退出码 1。"
    ]
    errors = {
        SyncError = "同步返回错误时透传消息并返回 1。"
    }
    preserves = [ref.invariant("exit_code_contract")]
}

ael.Operation(ref.component("cli"), "query") {
    title = "查询命令"
    statement = "打开当前快照并执行会话（含可选位置 QUERY）、消息（含多 cid 批量、around、类型过滤与分组）、搜索（含 context、--any OR 与类型过滤）、未读、联系人（支持多词批量查询）、群成员与单条 message 查询（含单参 mid、--fields 与 --body-only），输出 TOON 结果、全量 count 与上下文 help[]。"
    calls = [
        ref.component("reader").operation("conversations")
        ref.component("reader").operation("messages")
        ref.component("reader").operation("search")
        ref.component("reader").operation("unread")
        ref.component("reader").operation("contacts")
        ref.component("reader").operation("members")
        ref.component("reader").operation("message")
    ]
    effects = { has = ["io"] }
    pre = [
        "查询命令默认先做无锁源库指纹快检：指纹变化或显式 UID 切换时加锁同步；源库未变化或本机无源库但已有快照时降级只读；--no-sync 跳过自动同步，仅在新建快照时创建数据目录。"
        "全部参数在触碰 vault/SQLite 前完成校验。"
    ]
    post = [
        "输出包含全量 count（受 limit/offset 截断时为 N of M total）、当前页数据与上下文 help[]。"
        "列表默认 300 rune、单条与上下文默认 1000 rune 截断；search 未传 --full 时围绕首个命中位置居中截取 --snippet-chars 窗口（默认 300，范围 1–2000，前后按需补 ... 并保留总字数提示）；--full 输出完整原文与完整结构化元数据并保留原始空白与 @ 原文；仅实际截断时附保留原查询具体条件的 --full 提示。"
        "--from 晚于 --to 返回 VALIDATION_ERROR（退出码 2）；--around 显式锚点存在且可见时始终保留，--no-bots 仅过滤前后邻近消息。"
        "search --context 0..6 在命中行内联 context[]；多词默认 AND，--any 改为 OR；messages/search --content-type 按 content_kind 过滤，--around 时仅过滤邻近消息。"
        "messages 兼容位置 cid 与 --cid（多 cid 逗号分隔批量读取，--around 仅限单个 cid）；contacts 支持多位置参数批量查询；conversations 兼容位置 QUERY。"
        "message 兼容 (cid, mid) 与单参 mid（跨会话唯一命中直接返回，多会话同 mid 返回 candidates）；--fields 追加结构化字段；--body-only 输出未转义纯多行正文且与 --full 互斥；正文含换行且超过 400 字时在 help[] 提示 --body-only。"
        "message --quote-chain 沿 (quote_cid, quote_mid) 向上展开引用链，默认深度 10 并防环。"
        "0 命中输出带生效过滤条件的中文零结果说明；顶层不再输出 stale 字段。"
    ]
    errors = {
        NoSnapshot = "当前指针缺失时输出 stdout TOON NO_SNAPSHOT 与退出码 3，并提示先运行 sync。"
        QueryError = "查询参数非法（含时间倒置与 --snippet-chars 越界）时返回 2；旧格式快照、NOT_FOUND 与 SQLite 等运行错误返回 1。"
    }
    preserves = [ref.invariant("exit_code_contract")]
}

ael.Operation(ref.component("cli"), "schema") {
    title = "自省命令"
    statement = "输出 7 张公开表的清单、用途与行数，或指定表的字段、约束、索引与 2 条常用只读 SQL 示例。"
    calls = [ref.component("reader").operation("schema")]
    effects = { has = ["io"] }
    pre = [
        "表名与参数在触碰 vault/SQLite 前校验，仅允许 meta、conversations、users、group_members、messages、message_mentions、message_links。"
    ]
    post = [
        "无表名输出 tables[]（name、purpose、rows）与 help[]。"
        "指定表输出 table、purpose、rows、columns[]、indexes[]、examples[] 与 help[]。"
        "查询前与其它查询命令一样按指纹自动同步；无源库且已有快照时降级只读。"
    ]
    errors = {
        ValidationError = "非法表名、多余位置参数或未知 flag 以 stdout TOON VALIDATION_ERROR 与退出码 2 返回，并列出可用表或合法参数。"
        NoSnapshot = "尚无快照时返回 NO_SNAPSHOT 与退出码 3。"
    }
    preserves = [ref.invariant("exit_code_contract")]
}

ael.Operation(ref.component("cli"), "sql") {
    title = "只读 SQL 逃生舱"
    statement = "接受单条 SELECT/WITH 查询与 --param/--limit/--full，输出 count、columns[]、rows[]、truncated 与 help[]。"
    calls = [ref.component("reader").operation("sql")]
    effects = { has = ["io"] }
    pre = [
        "SQL 前缀与单语句、--limit 范围（1..1000）与 --param 数量在触碰 vault/SQLite 前校验。"
    ]
    post = [
        "成功输出 count、columns[]、rows[]、truncated 与 help[]；查询前与其它查询命令一样按指纹自动同步。"
        "单元格默认 300 rune 截断，--full 关闭；--limit 默认 200 且硬上限 1000。"
        "越权写/DDL/多语句/PRAGMA 语句/语法错误返回 VALIDATION_ERROR（退出码 2）且不修改快照。"
        "PRAGMA 被拒绝时一条 help[] 直接提示 dingtalk-reader schema <table>；误用 TOON 列名 at/sender/content 时提示 created_at_str/sender_name/text 映射。"
    ]
    errors = {
        ValidationError = "非 SELECT/WITH 前缀、多语句、Authorizer 越权、语法错误、参数不匹配或参数非法时返回 2。"
        NoSnapshot = "尚无快照时返回 NO_SNAPSHOT 与退出码 3。"
        RuntimeError = "查询超时或运行期打开失败返回运行时错误与退出码 1。"
    }
    preserves = [ref.invariant("exit_code_contract")]
}

ael.Operation(ref.component("cli"), "status") {
    title = "状态命令"
    statement = "只读展示当前快照路径、账号、同步时间、最新消息时间、未读聚合与库内会话、用户、消息计数，不触发自动同步。"
    calls = [
        ref.component("vault").operation("open_read_only")
        ref.component("vault").operation("current")
        ref.component("reader").operation("open")
    ]
    effects = { has = ["io"] }
    post = [
        "不读取钉钉源库内容，也不创建数据目录。"
        "快照存在时输出自包含结果并省略 help[]；无快照时返回 3 且不创建数据目录。"
    ]
    errors = {
        NoSnapshot = "current 缺失时返回无快照错误与退出码 3。"
    }
    preserves = [ref.invariant("exit_code_contract")]
}

impl.Bind(ref.component("cli")) {
    owns = [impl.glob("cmd/dingtalk-reader/**")]
}

impl.Bind(ref.component("cli").operation("dispatch")) {
    code = [impl.symbol("run"), impl.symbol("commandHome")]
}

impl.Bind(ref.component("cli").operation("sync")) {
    code = [impl.symbol("commandSync")]
}

impl.Bind(ref.component("cli").operation("query")) {
    code = [
        impl.symbol("commandConversations")
        impl.symbol("commandMessages")
        impl.symbol("commandSearch")
        impl.symbol("commandUnread")
        impl.symbol("commandContacts")
        impl.symbol("commandMembers")
        impl.symbol("commandMessage")
    ]
}

impl.Bind(ref.component("cli").operation("schema")) {
    code = [impl.symbol("commandSchema")]
}

impl.Bind(ref.component("cli").operation("sql")) {
    code = [impl.symbol("commandSQL")]
}

impl.Bind(ref.component("cli").operation("status")) {
    code = [impl.symbol("commandStatus")]
}

impl.Bind(ref.invariant("exit_code_contract")) {
    verified_by = [
        impl.symbol("TestCLIUsage")
        impl.symbol("TestCLIHelpAndValidation")
    ]
}
