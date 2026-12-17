import ael
import ael.impl
import ael.ref

ael.Component("vault") {
    runtime = "in_process_go_package"
    title = "快照仓库"
    statement = "发现钉钉账号、派生密钥并把加密主库与 WAL 解密成不可变明文快照。"
    uses = [
        ael.Use(ref.component("sqlitex")) {
            purpose = "打开生成的明文快照并读取库内统计。"
        }
        ael.Use(ref.component("snapshot")) {
            purpose = "把解密后的原库投影为规范化只读快照并读取快照 meta。"
        }
    ]
    forbids = [
        ael.Forbid(ref.component("reader")) {
            reason = "解密与同步路径独立于查询模型，避免读取层反向渗入凭据与 WAL 处理。"
        }
    ]
    implements = [ref.interface("snapshot_format")]
    satisfies = [ref.requirement("readonly_cli")]
    preserves = [
        ref.invariant("source_untouched")
        ref.invariant("private_data_dir")
        ref.invariant("wal_page_size_bound")
        ref.invariant("wal_checksum_verified")
        ref.invariant("failed_snapshot_cleanup")
        ref.invariant("atomic_publish")
        ref.invariant("single_sync")
        ref.invariant("snapshot_metadata")
    ]
}

ael.Invariant("source_untouched") {
    category = "safety"
    scope = [ref.component("vault")]
    title = "只读钉钉源目录"
    statement = "同步路径只读钉钉账号目录，数据目录与账号目录重叠时直接拒绝。"
    description = "发现账号、读取主库与 WAL 都经过只读打开；任何创建、截断或 rename 都只发生在数据目录内。"
}

ael.Invariant("private_data_dir") {
    category = "security"
    scope = [ref.component("vault")]
    title = "明文数据私有"
    statement = "数据目录以 0700、其中文件以 0600 创建，明文快照不对其他用户开放。"
}

ael.Invariant("wal_page_size_bound") {
    category = "consistency"
    scope = [ref.component("vault")]
    title = "WAL 页大小绑定"
    statement = "回放 WAL 前要求其页大小与主库头一致，不一致时拒绝并删除半成品。"
}

ael.Invariant("wal_checksum_verified") {
    category = "safety"
    scope = [ref.component("vault")]
    title = "WAL 校验和验证"
    statement = "每帧 WAL 在解密前校验 salt 与 checksum，任一帧失败即拒绝整份快照。"
}

ael.Invariant("failed_snapshot_cleanup") {
    category = "consistency"
    scope = [ref.component("vault")]
    title = "失败不留半成品"
    statement = "解密或 WAL 校验失败时删除本轮生成的部分快照，不在数据目录里留下半成品。"
}

ael.Invariant("atomic_publish") {
    category = "consistency"
    scope = [ref.component("vault")]
    title = "原子发布快照"
    statement = "快照写入全新文件名，state 先于 current 保存，current 指针先写临时文件再 rename，读取方只命中已发布的完整快照。"
    description = "快照文件从不覆盖已发布文件；并发读者可能看到旧指针或新指针，但不会看到写了一半的指针文件；state 保存或 current 发布失败时恢复旧 state 并保留旧 current 与旧快照，两者都成功后才清理旧快照。"
}

ael.Invariant("single_sync") {
    category = "consistency"
    scope = [ref.component("vault")]
    title = "同步单写者"
    statement = "同一数据目录使用独立 writer.lock.sqlite 跨进程写租约，以 busy_timeout=0 与 BEGIN IMMEDIATE 获取，短时退避重试默认最多 3 秒，超时返回 ErrBusy。"
    description = "进程崩溃时锁由操作系统或 SQLite 立即释放，不依赖超时删锁；锁只覆盖本机同一数据目录。"
}

ael.Invariant("snapshot_metadata") {
    category = "consistency"
    scope = [ref.component("vault")]
    title = "快照元数据自描述"
    statement = "每次同步在快照内 meta 表写入 schema_version、projection_version、uid、source_fingerprint、source_dir、synced_at_ms 与 latest_message_ms，current 原子 rename 生效后快照与元数据严格一致。"
}

ael.State(ref.component("vault"), "snapshot") {
    form = "store"
    persistence = "disk"
    access = "owner_only"
    concurrency = "immutable"
    consistency = "snapshot"
    title = "明文快照"
    statement = "同步生成的明文 SQLite 快照集合，每个文件发布后只读。"
    preserves = [
        ref.invariant("wal_page_size_bound")
        ref.invariant("wal_checksum_verified")
        ref.invariant("snapshot_metadata")
    ]
}

ael.State(ref.component("vault"), "current_pointer") {
    form = "store"
    persistence = "disk"
    access = "owner_only"
    concurrency = "atomic"
    title = "当前快照指针"
    statement = "current 文件记录当前快照文件名与账号 UID，通过 rename 原子切换。"
    preserves = [ref.invariant("atomic_publish")]
}

ael.State(ref.component("vault"), "sync_state") {
    form = "store"
    persistence = "disk"
    access = "owner_only"
    concurrency = "atomic"
    title = "同步状态"
    statement = "state.json 记录源库指纹、快照文件名、最近消息时间与计数，用于跳过无变化同步。"
}

ael.State(ref.component("vault"), "sync_lock") {
    form = "store"
    persistence = "disk"
    access = "owner_only"
    concurrency = "atomic"
    title = "同步锁"
    statement = "writer.lock.sqlite 以 SQLite BEGIN IMMEDIATE 事务持有跨进程写租约，事务结束或进程退出即释放。"
    preserves = [ref.invariant("single_sync")]
}

ael.Operation(ref.component("vault"), "open") {
    title = "打开数据目录"
    statement = "校验数据目录不与账号目录重叠，创建 0700 目录并加载 state.json。"
    effects = { has = ["io"] }
    pre = ["Options.DataDir 可解析为绝对路径。"]
    post = ["数据目录与 decrypted 子目录存在且权限为 0700。"]
    errors = {
        DataDirOverlap = "数据目录与某个钉钉账号目录互相包含时拒绝打开，不创建任何文件。"
        IoError = "创建目录或加载状态失败时返回错误，不进入同步。"
    }
    preserves = [ref.invariant("source_untouched"), ref.invariant("private_data_dir")]
}

ael.Operation(ref.component("vault"), "open_read_only") {
    title = "只读打开"
    statement = "在不创建、不修改数据目录的前提下加载 state.json。"
    effects = { has = ["io"] }
    post = ["缺失或不存在的目录保持原样，读取方只得到内存中的状态。"]
    errors = {
        DataDirOverlap = "数据目录与账号目录重叠时同样拒绝。"
        StateError = "state.json 不可读时按空状态继续，不写入磁盘。"
    }
    preserves = [ref.invariant("source_untouched")]
}

ael.Operation(ref.component("vault"), "sync") {
    title = "同步快照"
    statement = "在 writer.lock.sqlite 写租约内比较指纹，解密主库与 WAL，投影为规范化不可变快照，再先保存 state 后原子发布 current，并在成功后清理旧快照。"
    writes = [
        ref.component("vault").state("snapshot")
        ref.component("vault").state("current_pointer")
        ref.component("vault").state("sync_state")
        ref.component("vault").state("sync_lock")
    ]
    effects = { has = ["io", "blocking"] }
    pre = ["钉钉账号目录可读，且至少存在一个可识别的账号与 UID。"]
    post = [
        "成功后 current 指向本轮发布的完整快照，快照 meta 与 state 都记录对应指纹与统计。"
        "源库大小、修改时间与 meta.source_fingerprint 未变化、快照携带当前 projection_version 且未加 --force 时跳过解密，只刷新 SyncedAt。"
        "任何失败都删除本轮临时解密库与半成品快照，保持旧 current、旧快照与旧 state 不变。"
    ]
    errors = {
        Busy = "同一数据目录已有同步持锁、等待 3 秒仍未获得写租约时返回 ErrBusy。"
        NoSource = "找不到钉钉库或无法识别 UID 时返回，数据目录保持原样。"
        DecryptError = "主库页解密或页对齐校验失败时返回，删除临时快照。"
        WALError = "WAL 页大小或逐帧校验失败时返回，删除临时快照。"
        StateError = "state.json 写入或 rename 失败时返回错误，不切换 current 并删除本轮快照。"
    }
    preserves = [
        ref.invariant("source_untouched")
        ref.invariant("private_data_dir")
        ref.invariant("wal_page_size_bound")
        ref.invariant("wal_checksum_verified")
        ref.invariant("failed_snapshot_cleanup")
        ref.invariant("atomic_publish")
        ref.invariant("single_sync")
        ref.invariant("snapshot_metadata")
    ]
}

ael.Operation(ref.component("vault"), "current") {
    title = "读取当前快照"
    statement = "读取 current 指针，返回当前快照路径与账号 UID。"
    reads = [ref.component("vault").state("current_pointer")]
    effects = { has = ["io"] }
    post = ["只返回已被 current 引用的快照；指针缺失或为空时返回无快照错误。"]
    errors = {
        NoSnapshot = "current 缺失或内容不完整时返回，调用方应提示先运行 sync。"
    }
    preserves = [ref.invariant("atomic_publish")]
}

ael.Operation(ref.component("vault"), "build_snapshot") {
    title = "生成快照"
    statement = "解密主库页与 WAL 帧，校验页大小与 checksum 并回放后一次性解析 tbmsg_* 与元表，投影写入不可变规范化快照并验证完整性与消息计数。"
    writes = [ref.component("vault").state("snapshot")]
    effects = { has = ["io", "blocking"] }
    pre = ["调用方已持有同步锁并解析出账号目录与 UID。"]
    post = [
        "返回的快照路径指向完整文件，所有已校验 WAL 帧都已回放，临时解密原库在投影后被删除。"
        "快照只包含 7 张公开规范化表与基础索引，meta 携带 schema_version、projection_version、uid、fingerprint、source_dir、synced_at_ms 与 latest_message_ms。"
        "页对齐、页大小、checksum 或快照完整性任一项不通过时不发布文件。"
    ]
    errors = {
        DecryptError = "AES 块或 SQLite 页结构不合法时返回，删除临时文件。"
        WALError = "WAL 头、页大小或帧 checksum 不合法时返回，删除临时文件。"
    }
    preserves = [
        ref.invariant("wal_page_size_bound")
        ref.invariant("wal_checksum_verified")
        ref.invariant("failed_snapshot_cleanup")
        ref.invariant("snapshot_metadata")
    ]
}

ael.Decision("immutable_snapshot") {
    title = "不可变明文快照"
    statement = "每次同步发布新的规范化不可变只读快照（7 张公开表 + meta），读取方直接查询规范化表，旧快照随后清理。"
    rationale = "查询不重复解密，读取层与密钥材料隔离；规范化表为二期 SQL/查询接口提供单一稳定模型，不可变文件避免读写并发损坏。"
    governs = [ref.component("vault"), ref.component("reader")]
    rejected_alternatives = {
        decrypt_per_query = "每次查询现场解密会重复计算，并让读取进程长期持有密钥和源库句柄。"
        overwrite_in_place = "原地覆盖会让并发读取看到半新半旧的数据，失败时也没有回退快照。"
    }
}

ael.Decision("wal_replay_bound") {
    title = "WAL 绑定主库页大小"
    statement = "WAL 只在页大小与主库头一致且逐帧 checksum 通过时回放。"
    rationale = "钉钉 WAL 可能滞后或损坏；放宽校验会把静默错误写进快照。"
    governs = [ref.component("vault")]
    rejected_alternatives = {
        replay_without_checksum = "跳过 checksum 会把撕裂帧当成有效消息，错误在查询时才暴露。"
        trust_wal_page_size = "直接信任 WAL 头会在主库与 WAL 页大小不一致时读出错位页。"
    }
}

impl.Bind(ref.component("vault")) {
    owns = [impl.glob("internal/vault/**")]
}

impl.Bind(ref.component("vault").operation("open")) {
    code = [impl.symbol("Open", file = "internal/vault/vault.go")]
}

impl.Bind(ref.component("vault").operation("open_read_only")) {
    code = [impl.symbol("OpenReadOnly", file = "internal/vault/vault.go")]
}

impl.Bind(ref.component("vault").operation("sync")) {
    code = [impl.symbol("Vault::Sync", file = "internal/vault/vault.go")]
}

impl.Bind(ref.component("vault").operation("current")) {
    code = [impl.symbol("Vault::Current", file = "internal/vault/vault.go")]
}

impl.Bind(ref.component("vault").operation("build_snapshot")) {
    code = [impl.symbol("buildSnapshot", file = "internal/vault/decrypt.go")]
}

impl.Bind(ref.invariant("source_untouched")) {
    verified_by = [
        impl.symbol("TestCLIReadsV3", purpose = "同步后逐文件比较源目录的大小、时间与权限。")
    ]
}

impl.Bind(ref.invariant("private_data_dir")) {
    verified_by = [
        impl.symbol("TestCLIPrivateDataDir")
        impl.symbol("TestCLIReadsV3")
    ]
}

impl.Bind(ref.invariant("wal_page_size_bound")) {
    verified_by = [
        impl.symbol("TestBuildSnapshotBindsWALToMainDBPageSize")
        impl.symbol("TestDecryptWALRejectsInvalidPageSize")
    ]
}

impl.Bind(ref.invariant("wal_checksum_verified")) {
    verified_by = [
        impl.symbol("TestKnownVectorRejectsTamperedFrame")
        impl.symbol("TestCLIWALChecksum")
    ]
}

impl.Bind(ref.invariant("failed_snapshot_cleanup")) {
    verified_by = [
        impl.symbol("TestBuildSnapshotBindsWALToMainDBPageSize::mismatch")
        impl.symbol("TestBuildSnapshotRejectsAESAlignedButPageMisalignedDatabase")
    ]
}

impl.Bind(ref.invariant("single_sync")) {
    verified_by = [
        impl.symbol("TestWriterLeaseBlocksConcurrentWriterAndReleases")
        impl.symbol("TestCLIWriterLeaseBusyAndCrashRelease")
    ]
}

impl.Bind(ref.invariant("snapshot_metadata")) {
    verified_by = [
        impl.symbol("TestCLINormalizedSnapshotSchema")
    ]
}
