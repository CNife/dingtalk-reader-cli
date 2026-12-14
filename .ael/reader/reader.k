import ael
import ael.impl
import ael.ref

ael.Component("reader") {
    runtime = "in_process_go_package"
    title = "只读查询层"
    statement = "把明文快照当作只读 SQLite 库，提供会话、消息、联系人、搜索与未读查询。"
    uses = [
        ael.Use(ref.component("sqlitex")) {
            purpose = "以只读 immutable 模式打开快照。"
        }
    ]
    forbids = [
        ael.Forbid(ref.component("vault")) {
            reason = "查询层只接收快照路径，不承担账号发现、密钥派生或解密。"
        }
    ]
    consumes = [ref.interface("snapshot_format")]
    satisfies = [ref.requirement("readonly_cli")]
    preserves = [ref.invariant("half_open_time_window")]
}

ael.Invariant("half_open_time_window") {
    category = "safety"
    scope = [ref.component("reader")]
    title = "时间窗半开区间"
    statement = "时间过滤包含起点、排除终点，纯日期的 --to 取次日零点。"
    description = "From 与 To 都以毫秒比较；只有日期的 To 在解析时推进到次日零点。"
}

ael.Operation(ref.component("reader"), "open") {
    title = "打开快照"
    statement = "以 mode=ro&immutable=1 打开明文快照并加载用户、会话与消息表索引。"
    effects = { has = ["io"] }
    pre = ["调用方传入已发布的明文快照绝对路径。"]
    post = [
        "Reader 只持有只读连接，任何写语句被 SQLite 拒绝。"
        "表结构与已知钉钉版本不符时返回错误，不修改快照。"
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
    statement = "读取单会话或跨会话消息流，支持时间窗、发送者、@ 过滤与 around 上下文。"
    pre = ["around 模式下必须给出 cid。"]
    post = [
        "单会话按时间正序返回，跨会话按时间倒序返回。"
        "时间窗遵守半开区间，分页边界外的消息不进入结果。"
    ]
    errors = {
        InvalidQuery = "around 缺少 cid 或参数互斥时返回。"
        QueryError = "SQLite 查询失败时返回。"
    }
    preserves = [ref.invariant("half_open_time_window")]
}

ael.Operation(ref.component("reader"), "search") {
    title = "全库搜索"
    statement = "按 AND 匹配多个词与引号短语，检索正文、卡片、引用、转发、名片与附件描述。"
    pre = ["至少有一个非空搜索词。"]
    post = [
        "多个参数按 AND 过滤，引号包裹的参数作为精确短语。"
        "结果可按会话、类型、时间、发送者与提及继续过滤。"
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
    ]
    errors = {
        QueryError = "SQLite 查询失败时返回。"
    }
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

impl.Bind(ref.invariant("half_open_time_window")) {
    verified_by = [
        impl.symbol("TestNonPositiveDateBounds", purpose = "边界消息验证起点包含、次日零点排除。")
        impl.symbol("TestCLIMessageFlow")
    ]
}
