import ael
import ael.impl
import ael.ref

ael.Component("snapshot") {
    runtime = "in_process_go_package"
    title = "规范化快照投影"
    statement = "解析解密后的钉钉原库与元表，投影生成单一规范化不可变只读快照（7 张公开表与基础索引），并提供快照 meta 读取与 schema_version 校验。"
    uses = [
        ael.Use(ref.component("sqlitex")) {
            purpose = "只读打开解密后的原库并创建规范化快照。"
        }
    ]
    forbids = [
        ael.Forbid(ref.component("cli")) {
            reason = "投影包不感知命令行参数与输出格式。"
        }
        ael.Forbid(ref.component("reader")) {
            reason = "投影包在同步阶段生成规范化模型，查询层只消费结果。"
        }
        ael.Forbid(ref.component("vault")) {
            reason = "投影包不承担账号发现、密钥派生与解密流程。"
        }
    ]
}

ael.Operation(ref.component("snapshot"), "build") {
    title = "投影规范化快照"
    statement = "一次性解析 128 张 tbmsg_* 表与元表，写入 meta、conversations、users、group_members、messages、message_mentions、message_links 及 4 个基础索引，原子绑定全部快照元数据后校验完整性与消息计数。"
    effects = { has = ["io", "blocking"] }
    pre = ["调用方已解密并完成 WAL 页大小、校验和与完整性验证。"]
    post = [
        "输出快照文件权限 0600，包含 7 张公开表与基础索引。"
        "meta 记录 schema_version、projection_version、uid、source_fingerprint、source_dir、synced_at_ms、latest_message_ms。"
        "latest_message_ms 按排除已撤回消息后的可见消息取最大时间，与读取层 status 口径一致。"
        "group_members 只写入当前群成员，历史发言者不计入当前成员关系。"
        "图片与附件记录保留候选本地路径，供读取层按当前可用文件重新选择。"
        "校验失败时删除半成品并返回错误。"
    ]
    errors = {
        ProjectionError = "原库表结构、消息解析或写入失败时返回，不留下半成品。"
        VerifyError = "quick_check、meta 校验或消息计数不一致时返回，不留下半成品。"
    }
}

ael.Operation(ref.component("snapshot"), "read_meta") {
    title = "读取快照元数据"
    statement = "以只读 immutable 模式读取快照 meta 表并校验 schema_version；缺失时返回旧格式提示要求重新 sync。"
    effects = { has = ["io"] }
    post = ["返回 meta 键值；schema_version 缺失或不支持时返回明确错误。"]
    errors = {
        LegacySnapshot = "缺少 meta.schema_version 时返回旧格式快照错误。"
        OpenError = "快照无法只读打开时返回错误。"
    }
}

impl.Bind(ref.component("snapshot")) {
    owns = [impl.glob("internal/snapshot/**")]
}

impl.Bind(ref.component("snapshot").operation("build")) {
    code = [impl.symbol("Build", file = "internal/snapshot/project.go")]
}

impl.Bind(ref.component("snapshot").operation("read_meta")) {
    code = [
        impl.symbol("ReadMeta", file = "internal/snapshot/schema.go")
        impl.symbol("ValidateMeta", file = "internal/snapshot/schema.go")
    ]
}
