import ael
import ael.impl
import ael.ref

ael.Component("cli") {
    runtime = "subprocess_cli"
    title = "命令行入口"
    statement = "解析子命令与全局参数，打开快照后输出 JSON 或文本，并把失败映射为退出码。"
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
    description = "调用脚本依赖退出码区分失败类别；帮助与 version 仍返回 0。"
}

ael.Operation(ref.component("cli"), "dispatch") {
    title = "命令分发"
    statement = "解析全局参数与子命令，调用对应命令并把错误映射为退出码。"
    effects = { has = ["io"] }
    pre = ["参数列表允许省略子命令；省略时打印根帮助。"]
    post = [
        "未知命令、非法参数与互斥参数返回 2。"
        "运行期失败返回 1，无快照返回 3。"
    ]
    errors = {
        UsageError = "未知子命令或 flag 解析失败时打印用法并返回 2。"
        RuntimeError = "命令执行返回错误时打印到 stderr 并返回 1。"
    }
    preserves = [ref.invariant("exit_code_contract")]
}

ael.Operation(ref.component("cli"), "sync") {
    title = "同步命令"
    statement = "执行一次快照同步并按 JSON 或文本输出同步摘要。"
    calls = [ref.component("vault").operation("sync")]
    effects = { has = ["io", "blocking"] }
    post = [
        "成功时输出 skipped、耗时、WAL 帧数与库内统计。"
        "无账号、数据目录重叠或解密失败时返回对应错误与退出码 1。"
    ]
    errors = {
        SyncError = "同步返回错误时透传消息并返回 1。"
    }
    preserves = [ref.invariant("exit_code_contract")]
}

ael.Operation(ref.component("cli"), "query") {
    title = "查询命令"
    statement = "打开当前快照并执行会话、消息、搜索、未读、联系人查询，输出结果与分页信息。"
    calls = [
        ref.component("reader").operation("conversations")
        ref.component("reader").operation("messages")
        ref.component("reader").operation("search")
        ref.component("reader").operation("unread")
    ]
    effects = { has = ["io"] }
    pre = ["除 --sync 外，命令只读当前快照，不触发解密。"]
    post = [
        "输出包含过滤后的 total、当前页数据与分页参数。"
        "无快照时提示先运行 sync 并返回 3。"
    ]
    errors = {
        NoSnapshot = "当前指针缺失时返回无快照错误与退出码 3。"
        QueryError = "查询参数非法时返回 2，SQLite 失败时返回 1。"
    }
    preserves = [ref.invariant("exit_code_contract")]
}

ael.Operation(ref.component("cli"), "status") {
    title = "状态命令"
    statement = "只读展示当前快照路径、账号、同步时间与库内会话、用户、消息计数。"
    calls = [
        ref.component("vault").operation("open_read_only")
        ref.component("vault").operation("current")
        ref.component("reader").operation("open")
    ]
    effects = { has = ["io"] }
    post = [
        "不加 --sync 时不访问钉钉源库，也不创建数据目录。"
        "无快照时返回 3。"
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
    code = [impl.symbol("run")]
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
    ]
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
