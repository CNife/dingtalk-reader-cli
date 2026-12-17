import ael
import ael.impl
import ael.ref

ael.Component("sqlitex") {
    runtime = "in_process_go_package"
    title = "SQLite 助手"
    statement = "把路径转成 file URI 并按给定查询参数打开 SQLite，提供只读 Authorizer 安装助手，只依赖标准库与纯 Go 驱动。"
    forbids = [
        ael.Forbid(ref.component("cli")) {
            reason = "叶子助手不感知命令行参数与输出格式。"
        }
        ael.Forbid(ref.component("reader")) {
            reason = "叶子助手不依赖查询模型，读者只传入路径与查询参数。"
        }
        ael.Forbid(ref.component("vault")) {
            reason = "叶子助手不感知账号发现与解密流程。"
        }
    ]
}

ael.Operation(ref.component("sqlitex"), "uri") {
    title = "构造 file URI"
    statement = "把绝对路径转成 file URI，并转义百分号、空格、井号与问号。"
    effects = { forbids = ["io", "blocking"] }
    post = ["返回的 URI 以 file:// 开头，路径部分为绝对路径。"]
}

ael.Operation(ref.component("sqlitex"), "open") {
    title = "打开数据库"
    statement = "按 URI 与查询参数打开 database/sql 连接，驱动固定为 modernc.org/sqlite。"
    effects = { has = ["io"] }
    pre = ["路径可解析为绝对路径。"]
    post = [
        "返回 *sql.DB，连接在调用方 Close 前保持打开。"
        "驱动注册由包内空白导入完成。"
    ]
    errors = {
        OpenError = "路径无法转换为 URI 或驱动打开失败时返回。"
    }
}

ael.Operation(ref.component("sqlitex"), "authorize_readonly") {
    title = "安装只读 Authorizer"
    statement = "在单个物理连接的 Prepare 期安装 SQLite Authorizer Denylist，拒绝写、DDL、ATTACH/DETACH、SAVEPOINT、REINDEX、ANALYZE 动作。"
    effects = { has = ["io"] }
    pre = ["连接由 modernc.org/sqlite 打开且尚未执行用户查询。"]
    post = ["拒绝动作返回 SQLITE_DENY，读、递归 CTE 与 pragma 表值函数默认放行。"]
}

impl.Bind(ref.component("sqlitex")) {
    owns = [impl.glob("internal/sqlitex/**")]
}

impl.Bind(ref.component("sqlitex").operation("uri")) {
    code = [impl.symbol("URI")]
}

impl.Bind(ref.component("sqlitex").operation("open")) {
    code = [impl.symbol("Open", file = "internal/sqlitex/sqlitex.go")]
}

impl.Bind(ref.component("sqlitex").operation("authorize_readonly")) {
    code = [impl.symbol("InstallReadOnlyAuthorizer")]
}
