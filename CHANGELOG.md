# Changelog

## Unreleased

### 修复（抽象层审查 T2）

- `LockInformationFromJsonString("")` 返回 `ErrEmptyLockInformation` 而不是一个零值锁信息；
  显式 `"null"` 仍返回 `(nil, nil)`。空内容不再被当成一把有 `lock_id = ""` 的锁。
- `SqlRowsIterator` 不再丢失 `rows.Err()`：SQL 中途出错会记到 `Err()`，而不是被当成
  "正常遍历结束"（此前 List 中断会被静默吞掉）。同时实现
  `iterator.ErrorableIterator`（`NextE`/`ValueE`），一行坏数据由 `ValueE` 报告、遍历继续。
  新增 `Close()`，遍历结束/提前退出都会关闭 rows。
- `DsnConnectionManager.Shutdown` 现在置位关闭状态：之后 `Take` 返回
  `ErrConnectionManagerShutdown`，不再交出一个已关闭的 `*sql.DB`，也不会重新 `sql.Open`。
- `FixedSqlDBConnectionManager` 同样遵守这条契约（并补充了它不拥有 `*sql.DB` 所有权的说明）。
- `PollingLockWatcher`：`pollPeriod <= 0` 回落到 `DefaultPollingInterval`（此前会把非法值
  直接交给 `time.NewTicker` 触发 panic，直接打死进程）；`storage == nil` 返回错误。

### 变更（契约中心下沉）

- `ErrVersionMiss` / `ErrLockNotFound` / `ErrLockAlreadyExists` 现在**定义在 go-storage**，
  `go-storage-lock` 把同名变量别名到它们（同一个错误对象）。此前 Storage 接口文档里写的
  `ErrVersionMiss` 在本包根本不存在，53 个后端为了返回这些错误不得不反向依赖
  `go-storage-lock`：适配层与算法层循环依赖，错误语义无法集中。现在后端只需依赖 go-storage。
- 补充 `ErrEmptyLockInformation` 与 `IsVersionMiss` / `IsLockNotFound` / `IsLockAlreadyExists`
  辅助函数（按 `Unwrap` 链匹配，等价于 `errors.Is`）。
- 文档修正：`Get` 记录不存在返回 `ErrLockNotFound`（历史上写的是"返回空字符串"，与实际
  实现不符）；`UpdateWithVersion` 记录不存在返回 `ErrVersionMiss`；`List` 的错误传播约定；
  `CompareAndSwapBatch` 的失败与参数校验约定。Storage 接口的必要条件段落也不再错误地把
  文件系统/对象存储整体列为"无法保证互斥"。


## v0.1.0
_发布日期：2026-11-18_

- feat: 增加 Extra/Until 字段与跨 key 原子批量接口

## v0.0.3
_发布日期：2026-10-12_

- 更新 go-storage
- fix(connection-manager): 漏洞4 + 文档化抽象语义边界
- docs: 明确 CapabilityCAS 必须是线性一致，堵住"最终一致条件写"误声明陷阱
- 修复理论漏洞：TimeProvider 解绑 + 删除可降级为墓碑
- feat: 编码分布式锁两个必要条件(CAS+可靠时间源)到 Storage 接口

## v0.0.2
_发布日期：2023-08-07_

- 修改接口方法名称

## v0.0.1
_发布日期：2023-08-07_

- 完善文档
