# go-storage 抽象层契约审查（T2）

> 审查日期 2026-12-25。范围：`go-storage` 包的全部公开接口与实现，以及它们在
> 上层（go-storage-lock / 各后端 / 服务端）被依赖的实际方式。
> 结论口径：**合格** = 契约明确、实现与文档一致、有回归守护；**缺陷** = 行为与契约不符
> 或静默失败；**已修** = 本批已修复并带回归测试。

## 一、核心接口 `Storage`

| 方法 | 结论 | 说明 |
|------|------|------|
| `GetName` | 合格 | 名字非空的约束由上层使用方检查；无缺陷。 |
| `Capabilities` | 合格 | 五种能力的语义与前置条件写得比较完整（线性一致 CAS、TimeProvider 可替代 ReliableTime、AtomicDelete 可降级墓碑、Watch 可选、AtomicBatch 全有全无）。 |
| `Init` | 合格 | 要求可重复调用，无状态泄漏；各后端实现满足。 |
| `UpdateWithVersion` | 已修（文档） | 文档原先说记录不存在返回 `ErrVersionMiss`、版本不匹配也返回 `ErrVersionMiss`，但没有说明"记录不存在"属于前者。实现侧 11 个后端都按 `ErrVersionMiss` 映射（已核实），文档已写明；契约本身正确。 |
| `CreateWithVersion` | 已修（文档） | 补充 `ErrLockAlreadyExists` 与 `version > 0` 的硬约束（版本 0 是"不存在"哨兵）。 |
| `DeleteWithVersion` | 已修（文档） | 补充"记录不存在返回 `ErrLockNotFound`"（硬错误，不重试）。 |
| `Get` | **已修（文档 + 上层）** | 文档原先写"没有的话返回空字符串"，与 53 个后端的实际实现（全部返回 `ErrLockNotFound`）完全不符，且空字符串同时可表示"不存在/空内容/映射错误"。现在：契约要求 `ErrLockNotFound`；上层 `getLockInformation` 只在 `errors.Is(err, ErrLockNotFound)` 时走"锁不存在"，其它错误原样上抛（此前任何 Get 错误都被无差别当成 NotFound）。`("", nil)` 仅作历史兼容。 |
| `TimeProvider` | 合格 | 单调不回拨的要求明确，外部注入路径（NTP）在上层有解绑逻辑。 |
| `Close` | 合格 | "关闭资源，之后不可用"，由工厂按顺序调用（Storage.Close → ConnectionManager.Shutdown）。 |
| `List` | **已修（实现 + 文档）** | 新增错误传播约定；修掉 `SqlRowsIterator` 的静默丢错（见下）。 |

## 二、能力声明 `StorageCapability`

| 能力 | 结论 | 说明 |
|------|------|------|
| `CapabilityCAS` | 已修（文档） | 原文把错误写成"文件系统、对象存储无法保证互斥性"，与实际情况矛盾（filesystem 用 CAS 系统调用、S3 用条件 PUT，生态里这些后端都在用）。改为判断准则"同一 key 并发条件写全局只成功一个"，并保留最终一致副本条件的陷阱说明。 |
| `CapabilityReliableTime` | 合格 | 已明确可由外部 `TimeProvider` 替代。 |
| `CapabilityAtomicDelete` | 合格 | 已明确属于增强能力、缺失时降级墓碑、互斥性不受影响。 |
| `CapabilityWatch` | 合格 | 可选能力，上层可降级轮询。 |
| `CapabilityAtomicBatch` | 已修（文档） | 补充 `CompareAndSwapBatch` 的失败码（`ErrVersionMiss`/`ErrLockAlreadyExists`/参数错误）与"一个 key 都不写"的原子性口径。 |

## 三、连接管理器

| 接口/实现 | 结论 | 说明 |
|------|------|------|
| `ConnectionManager` | 已修（文档） | 四条职责边界写得很清楚（不承担互斥、池型 Return 为 no-op、Take 时机因实现而异、Shutdown 与并发不安全）。补充了"Shutdown 后 Take 应返回 `ErrConnectionManagerShutdown`、Shutdown 可重复、不得复活"。 |
| `DsnConnectionManager` | **已修（实现）** | `Shutdown` 原先只关 `db`，不清 `initialized`：之后 `Take` 继续返回已关闭的 `*sql.DB`（调用方收到 `sql: database is closed`，难以归因），且并发下 `x.db` 读写无保护。现在 shutdown 状态受同一把 `initMu` 保护，`Take` 在关闭后返回 `ErrConnectionManagerShutdown`；失败仍不缓存 err（漏洞4 的修复保留）。 |
| `FixedSqlDBConnectionManager` | **已修（实现 + 文档）** | 同 DsnConnectionManager 的关闭语义；并补充"它不拥有 `*sql.DB`，共享场景不要由任一方 Shutdown"。 |
| `FuncConnectionProvider` | 合格 | builder 语义（Set 后并发不安全）已文档化；`Take` 未设置 takeFunc 时返回错误而非 panic。 |

## 四、可观测与降级组件

| 组件 | 结论 | 说明 |
|------|------|------|
| `LockWatchable` | 合格 | 可选接口，通道关闭/ctx 取消的语义明确。 |
| `PollingLockWatcher` | **已修（实现 + 文档）** | 修掉两处：(1) `pollPeriod <= 0` 直接传给 `time.NewTicker` 会 panic —— 一个监听器的参数错误会打死整个进程；(2) `storage == nil` 时 goroutine 里 nil 解引用。轮询期间"Get 失败/记录消失/内容损坏不推送"是**有意**语义，已写进文档（不能把故障变成"锁已释放"的假信号）。 |
| `SqlRowsIterator` | **已修（实现）** | 原先 `Err()` 只返回 Scan/JSON 错误，**从不读 `rows.Err()`**：SQL 中途连接断/游标失效会被当成"正常遍历结束"，List 静默丢记录（清理与查询都受影响）。现在遍历结束时会检查 `rows.Err()` 并记到 `Err()`；实现 `iterator.ErrorableIterator`；一行坏数据由 `ValueE` 报告而遍历继续；新增 `Close()` 释放 rows。 |
| `TimeProvider` | 合格 | 无缺陷。 |
| `HealthCheckable` | 合格（**已接线**，2026-12-25） | HTTP 服务端 `/health` 已按类型断言接入：实现该接口的存储探测失败回 **503**（探针可据此摘实例），未实现时 200 + `health_storage=unsupported`，不会误摘。回归见 `storage-lock-http-api/admin/health_test.go`。**各存储实现尚未实现该可选接口**（53 个后端逐个核实无 `Health(ctx)`），这是刻意的：真正有效的探测器要看后端协议（ping / 轻量 SELECT），不能由抽象层伪造；部署需要存储级探测时按后端补实现即可，服务端已就绪。 |
| `AtomicBatchStorage` / `ErrAtomicBatchUnsupported` | 合格 | 默认拒绝 + 明确"不得退回逐 key 加锁再宣称原子"。`ErrAtomicBatchUnsupported` 用 `errors.Is` 可识别。 |

## 五、锁信息与错误契约

| 项 | 结论 | 说明 |
|------|------|------|
| `LockInformation` 字段 | 合格 | 读写/重入/写意图/等待者/Extra 的语义完整；旧记录缺字段的行为（`ReadOwners` 空按旧记录、`Until` 零值不等于已崩溃）都写明。 |
| `LockInformationFromJsonString` | **已修（实现）** | 空字符串原先返回一个零值 `LockInformation`（`lock_id=""`、`version=0`），等于凭空造出一把"不存在但存在"的锁；现在返回 `ErrEmptyLockInformation`。`"null"` 仍返回 `(nil, nil)`。 |
| `ToJsonString` | 已修（文档） | 仍吞错误返回空串（兼容保留），文档明确"写路径必须用 `ToJsonStringE`"，否则空串会被当成墓碑写进存储。 |
| `IsExpired` / `IsValid` / `RemainingLease` | 合格 | 与获取/检查路径的 `!now.Before(expire)` 边界一致。 |
| 哨兵错误（VersionMiss / NotFound / AlreadyExists） | **已修（架构）** | 原先只定义在 `go-storage-lock`，但 `Storage` 接口文档引用它们；53 个后端为了返回这些错误反向依赖算法层，形成适配层 ↔ 算法层循环依赖。现在定义在 `go-storage`，算法层用别名指向同一对象，`errors.Is` 两边等价。并新增 `ErrEmptyLockInformation` 与三个 `IsXxx` 辅助函数。 |

## 六、遗留与后续

1. **发布顺序**（详见 `go-storage-lock/RELEASE_PLAN_T2.md`）：go-storage 新 tag → go-storage-lock 去掉
   `replace` 并升级依赖 → 其余仓按依赖顺序更新，然后移除各自的临时 `replace`。
2. 真实介质上的契约验证在 T3/T5 执行；语义套件（`go-storage-lock-test`）已加固
   "Get 缺失记录必须返回 ErrLockNotFound"的一致性断言。
3. `HealthCheckable` 已接线到 HTTP 服务端 `/health`（见 §四）；53 个存储后端均未实现该可选接口，属部署侧按需补实现，不再是服务端缺口。
