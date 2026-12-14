import ael
import ael.ref

ael.Requirement("readonly_cli") {
    title = "只读钉钉消息读取"
    statement = "命令只读取本机钉钉数据，不联网、不写回账号目录，也不提供托盘、WebUI 与通知。"
    description = "解密范围限定 dingtalk.db 与 dingtalk.db-wal；calendar_v2.db、HTTP 服务、MCP 与自动更新都在剥离范围之外。"
}

ael.Requirement("cli_output_contract") {
    title = "命令行输出契约"
    statement = "命令默认输出 JSON，--format text 输出文本，-v 调试日志只写 stderr。"
    description = "JSON 字段与退出码是脚本调用方依赖的稳定面，文本输出只服务人读。"
}

ael.Constraint("pure_go_sqlite") {
    category = "platform"
    scope = [ref.component("sqlitex")]
    title = "纯 Go SQLite 驱动"
    statement = "SQLite 访问固定使用纯 Go 的 modernc.org/sqlite，构建链路不引入 CGO。"
    rationale = "单二进制交叉编译与 CI 都更简单，代价是驱动版本与性能由纯 Go 实现决定。"
}

ael.Interface("cli_api") {
    mechanism = "api"
    compatibility = "JSON 字段与退出码在 0.x 内保持向后兼容"
    title = "命令行接口"
    statement = "子命令、参数、JSON 字段与退出码组成 dingtalk-reader 对外命令行契约。"
}

ael.Interface("snapshot_format") {
    mechanism = "format"
    compatibility = "每次同步生成新快照文件，current 指针只引用已完整发布的那一个"
    title = "明文快照格式"
    statement = "数据目录中的 dingtalk_<时间戳>.db 快照与 current 指针构成读取层使用的明文格式。"
    preserves = [
        ref.invariant("atomic_publish")
        ref.invariant("wal_page_size_bound")
        ref.invariant("wal_checksum_verified")
    ]
}

ael.Decision("readonly_scope") {
    title = "只保留只读能力"
    statement = "从 dingtalk-agent 剥离时只保留读取路径，不引入写入、网络、托盘与 WebUI。"
    rationale = "读取工具的风险面越小越可信；写回钉钉库、监听端口与后台常驻都会扩大不可控副作用。"
    governs = [ref.component("cli"), ref.component("vault"), ref.component("reader")]
    rejected_alternatives = {
        keep_webui = "WebUI 需要 HTTP 服务与监听端口，破坏无网络与无后台进程的约束。"
        keep_write_sync = "写回钉钉库会在解密失败或并发同步时损坏源数据，且没有回滚路径。"
        keep_mcp = "MCP 与托盘把工具扩张成常驻服务，超出单次命令读取的用途。"
    }
}

ael.Assumption("stale_sync_lock") {
    title = "十分钟锁可回收"
    statement = "超过十分钟未释放的 sync.lock 来自崩溃残留，可以安全删除后重新同步。"
    if_broken = "活跃同步的锁被另一个进程删除，两个进程同时写同一数据目录并互相覆盖快照。"
}
