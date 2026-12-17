import ael
import ael.impl
import ael.ref

ael.Component("reader") {
    runtime = "in_process_go_package"
    title = "只读查询层"
    statement = "把明文快照当作只读 SQLite 库，提供会话、消息（含按 (cid, mid) 单条查询、引用链与邻近消息）、联系人、群成员、搜索、未读查询，以及 schema 自省与四层只读护栏的 sql 逃生舱，并在读取边界按当前可用文件重新选择图片与附件候选。"
    uses = [
        ael.Use(ref.component("sqlitex")) {
            purpose = "以只读 immutable 模式打开快照。"
        }
        ael.Use(ref.component("snapshot")) {
            purpose = "读取快照 meta 并校验 schema_version。"
        }
    ]
    forbids = [
        ael.Forbid(ref.component("vault")) {
            reason = "查询层只接收快照路径，不承担账号发现、密钥派生或解密。"
        }
    ]
    consumes = [ref.interface("snapshot_format")]
    satisfies = [ref.requirement("readonly_cli")]
    preserves = [ref.invariant("half_open_time_window"), ref.invariant("sql_readonly_sandbox")]
}

ael.Invariant("half_open_time_window") {
    category = "safety"
    scope = [ref.component("reader")]
    title = "时间窗半开区间"
    statement = "时间过滤包含起点、排除终点，纯日期的 --to 取次日零点。"
    description = "From 与 To 都以毫秒比较；只有日期的 To 在解析时推进到次日零点；--from 晚于 --to 时返回参数错误而不静默互换。"
}

ael.Operation(ref.component("reader"), "open") {
    title = "打开快照"
    statement = "以 mode=ro&immutable=1 打开规范化快照，校验 meta.schema_version 并加载会话、用户、群成员与消息表。"
    effects = { has = ["io"] }
    pre = ["调用方传入已发布的明文快照绝对路径。"]
    post = [
        "Reader 只持有只读连接，任何写语句被 SQLite 拒绝。"
        "旧格式快照缺少 meta.schema_version 时返回提示要求重新 sync，不修改快照。"
        "表结构与已知 schema_version 不符时返回错误，不修改快照。"
    ]
    errors = {
        OpenError = "快照不存在或不是可读 SQLite 库时返回。"
        LoadError = "会话表或用户表加载失败时关闭连接并返回。"
    }
}

ael.Operation(ref.component("reader"), "conversations") {
    title = "列出会话"
    statement = "按关键词、类型、项目群、未读、待回复与活跃时间过滤会话，并按置顶与活跃时间排序。"
    pre = ["查询过滤条件与排序参数互不冲突。"]
    post = [
        "返回当前页会话与过滤后的总数。"
        "关键词匹配会话名、cid，单聊还匹配对方姓名、昵称、拼音与别名。"
    ]
    errors = {
        InvalidQuery = "互斥过滤条件同时出现或时间无法解析时返回。"
        QueryError = "SQLite 查询失败时返回。"
    }
    preserves = [ref.invariant("half_open_time_window")]
}

ael.Operation(ref.component("reader"), "messages") {
    title = "读取消息"
    statement = "读取单会话或跨会话消息流，支持时间窗、发送者、@ 过滤、content_kind 类型过滤与 around 上下文（含非对称窗口与引用链）。"
    pre = ["around 模式下必须给出 cid。"]
    post = [
        "单会话按时间正序返回，跨会话按时间倒序返回。"
        "时间窗遵守半开区间，分页边界外的消息不进入结果。"
        "--around 锚点在存在且可见（受 include-recalled 控制）时始终保留在结果窗口内，--no-bots 等过滤仅作用于前后邻近消息。"
        "--content-type 与现有过滤条件正交组合；--around 时仅过滤邻近消息，显式锚点不因类型不符被滤除。"
        "--around 支持 --before-count/--after-count（0..50），未传一侧沿用 --context 且与显式 --context 互斥；--quote-chain 在锚点行附加沿 (quote_cid, quote_mid) 向上展开的引用链，内置已访问集合防环与默认深度 10，缺失目标自然终止。"
        "图片与附件候选按读取时本地文件可用性重新选择，不依赖同步时的选择。"
    ]
    errors = {
        InvalidQuery = "around 缺少 cid、参数互斥或 --from 晚于 --to 时返回。"
        QueryError = "SQLite 查询失败时返回。"
    }
    preserves = [ref.invariant("half_open_time_window")]
}

ael.Operation(ref.component("reader"), "search") {
    title = "全库搜索"
    statement = "直接查询规范化 messages.search_text，按 AND 匹配多个词与引号短语（可选 OR 回退），检索正文、卡片、引用、转发、名片与附件描述，并支持 content_kind 过滤与邻近消息内联。"
    pre = ["至少有一个非空搜索词。"]
    post = [
        "多个参数按 AND 过滤，引号包裹的参数作为精确短语。"
        "结果可按会话、类型、时间、发送者与提及继续过滤。"
        "--content-type 按 content_kind 枚举过滤；--fallback or 仅在严格 AND 零命中时重试 OR 并在结果标注 fallback；N>0 时每条命中内联同会话前后 N 条邻近消息。"
        "命中消息的图片与附件候选同样按读取时本地文件可用性重新选择。"
    ]
    errors = {
        InvalidQuery = "过滤条件互斥或时间无法解析时返回。"
        QueryError = "SQLite 查询失败时返回。"
    }
    preserves = [ref.invariant("half_open_time_window")]
}

ael.Operation(ref.component("reader"), "unread") {
    title = "未读速览"
    statement = "列出未读计数大于零的会话，并附带每个会话最近若干条未读正文。"
    post = [
        "排序为 @我、单聊、群聊、机器人，同级按最后活跃时间倒序。"
        "每个会话最多返回请求的正文条数，不修改未读计数。"
        "未读正文的图片与附件候选同样按读取时本地文件可用性重新选择。"
    ]
    errors = {
        QueryError = "SQLite 查询失败时返回。"
    }
}

ael.Operation(ref.component("reader"), "contacts") {
    title = "搜索联系人"
    statement = "按姓名、昵称、拼音、别名或 UID 过滤联系人，返回 limit/offset 截断前的真实匹配总数与当前页列表。"
    post = [
        "total 在应用 limit/offset 前统计，受关键词与机器人过滤影响。"
        "结果包含共同群、别名与别名列表；共同群与群数量只统计当前群成员关系，历史发言者不计入。"
    ]
    errors = {
        QueryError = "SQLite 查询失败时返回。"
    }
}

ael.Operation(ref.component("reader"), "members") {
    title = "列出群成员"
    statement = "按群 cid 与关键词过滤群成员，返回 limit/offset 截断前的真实匹配总数、群昵称、角色与发言次数。"
    pre = ["仅群聊会话支持成员查询。"]
    post = [
        "total 在应用 limit/offset 前统计，受关键词过滤影响。"
        "发言次数忽略已撤回与系统消息；已退群的历史发言者仍列出，其发言次数由 messages 表推导保留。"
    ]
    errors = {
        InvalidQuery = "传入非群聊会话时返回参数错误。"
        QueryError = "SQLite 查询失败时返回。"
    }
}

ael.Operation(ref.component("reader"), "message") {
    title = "读取单条消息"
    statement = "按 (cid, mid) 直接查询单条消息，不过滤机器人与已撤回消息，撤回状态由 flags 标注，并可按需展开向上引用链。"
    post = [
        "命中时返回完整结构化消息与元数据。"
        "指定 (cid, mid) 不存在时返回 ErrNotFound。"
        "--quote-chain 沿 (quote_cid, quote_mid) 递归向上展开引用链，内置已访问集合防环与默认深度 10，不发明向下分支。"
        "图片与附件候选同样按读取时本地文件可用性重新选择。"
    ]
    errors = {
        NotFound = "指定会话与消息不存在时返回 ErrNotFound。"
        QueryError = "SQLite 查询失败时返回。"
    }
}

ael.Operation(ref.component("reader"), "schema") {
    title = "自省公开表结构"
    statement = "列出 7 张公开表的用途与行数，或读取指定表的字段、约束、索引与 2 条只读 SQL 示例。"
    effects = { has = ["io"] }
    pre = ["表名必须属于 7 张固定公开表。"]
    post = [
        "表清单保持固定顺序并返回每表用途与当前行数。"
        "单表详情包含字段名、类型、not_null、default、primary_key、索引列与 examples。"
    ]
    errors = {
        InvalidQuery = "未知表名时返回 ErrInvalidQuery 并列出可用表。"
        QueryError = "读取 pragma 表信息或行数失败时返回。"
    }
}

ael.Operation(ref.component("reader"), "sql") {
    title = "只读 SQL 沙箱"
    statement = "校验单条 SELECT/WITH 前缀与单语句，在 mode=ro&immutable=1 连接上安装 Authorizer Denylist 并带 15 秒超时执行只读查询。"
    effects = { has = ["io"] }
    pre = [
        "查询前缀为 SELECT 或 WITH（去前导空白与注释），仅允许一条语句且分号后只可跟空白/注释。"
        "--limit 在 1..1000，--param 数量与 ? 占位符一致。"
    ]
    post = [
        "Authorizer 在 Prepare 期拒绝写、DDL、ATTACH/DETACH、SAVEPOINT、REINDEX、ANALYZE 动作，允许递归 CTE 与 pragma_table_info TVF。"
        "返回列名、按 limit 截断的行与 truncated 标志；快照与连接保持只读。"
    ]
    errors = {
        InvalidQuery = "前缀非法、多语句、Authorizer 拒绝、语法错误或参数绑定失败时返回 ErrInvalidQuery。"
        QueryError = "查询超时或底层连接失败时返回。"
    }
    preserves = [ref.invariant("sql_readonly_sandbox")]
}

ael.Invariant("sql_readonly_sandbox") {
    category = "safety"
    scope = [ref.component("reader")]
    title = "只读 SQL 护栏"
    statement = "sql 逃生舱固定使用 mode=ro&immutable=1，并以 SELECT/WITH 前缀、单语句校验、Prepare 期 Authorizer Denylist 与 15 秒超时四层保护，写操作不能执行或修改快照。"
    description = "不依赖关键字正则，字面量与注释中的 update/delete 不误杀；Authorizer 只返回 SQLITE_DENY。"
}

impl.Bind(ref.component("reader")) {
    owns = [impl.glob("internal/reader/**")]
}

impl.Bind(ref.component("reader").operation("open")) {
    code = [impl.symbol("Open", file = "internal/reader/reader.go")]
}

impl.Bind(ref.component("reader").operation("conversations")) {
    code = [impl.symbol("Reader::Conversations")]
}

impl.Bind(ref.component("reader").operation("messages")) {
    code = [
        impl.symbol("Reader::Messages")
        impl.symbol("Reader::Around")
        impl.symbol("Reader::AroundWindow")
        impl.symbol("Reader::Neighbors")
    ]
}

impl.Bind(ref.component("reader").operation("search")) {
    code = [
        impl.symbol("Reader::Search")
        impl.symbol("Reader::SearchTerms")
    ]
}

impl.Bind(ref.component("reader").operation("unread")) {
    code = [impl.symbol("Reader::Unread")]
}

impl.Bind(ref.component("reader").operation("contacts")) {
    code = [impl.symbol("Reader::Contacts")]
}

impl.Bind(ref.component("reader").operation("members")) {
    code = [impl.symbol("Reader::Members")]
}

impl.Bind(ref.component("reader").operation("message")) {
    code = [
        impl.symbol("Reader::Message")
        impl.symbol("Reader::QuoteChain")
    ]
}

impl.Bind(ref.component("reader").operation("schema")) {
    code = [
        impl.symbol("Reader::SchemaTables")
        impl.symbol("Reader::SchemaTable")
    ]
}

impl.Bind(ref.component("reader").operation("sql")) {
    code = [
        impl.symbol("Reader::QuerySQL")
        impl.symbol("ValidateSQL")
    ]
}

impl.Bind(ref.invariant("sql_readonly_sandbox")) {
    verified_by = [
        impl.symbol("TestCLIPhase2SQLGuards", purpose = "拒绝写/DDL/多语句/PRAGMA 语句并验证快照字节不变。")
    ]
}

impl.Bind(ref.invariant("half_open_time_window")) {
    verified_by = [
        impl.symbol("TestNonPositiveDateBounds", purpose = "边界消息验证起点包含、次日零点排除。")
        impl.symbol("TestCLIMessageFlow")
    ]
}
