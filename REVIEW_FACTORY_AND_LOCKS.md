# T4 · SQL 基类、工厂与 26 个 locks 封装一致性审查

审查时间：2026-12-25　范围：`go-sql-based-storage`、`go-sqldb-storage`、26 个 `go-*-locks`。
对照文档：[`REVIEW_CONTRACTS.md`](REVIEW_CONTRACTS.md)、[`REVIEW_BACKENDS.md`](REVIEW_BACKENDS.md)。

结论先行：

1. **SQL 基类的反锁语义完全符合契约**，没有任何一个方法把"记录已存在"报成"版本不匹配"
   或反过来；错误码口径已在方言层收口（postgresql/snowflake 唯一键冲突归一 `ErrLockAlreadyExists`）。
2. **26 个 locks 封装全部只做薄封装**，没有一个自己实现锁算法或降低一致性要求；
   所有新增能力（`Sweep`/`ListLocks`/`Inspect`/`Waiters`/`Subscribe`/`WithLock`）都可达。
3. **本轮修掉的缺陷**：8 个封装仓新增 Storage 选项透传入口（此前调用方无法指定
   KeyPrefix 或显式覆盖时间源）；23 个仓的导出句柄入口补 nil 校验（此前直接把 nil 交给
   BeanFactory，初始化时 nil 解引用 panic）。全部带回归测试，26 仓 + 基类测试全绿。

---

## 一、`go-sql-based-storage` 逐项结论

对照 `go-storage/storage.go` 的 `Storage` 接口契约与 `go-storage-lock` 的错误语义。

| 方法 | 实现（`sql_based_storage.go`） | 结论 |
|------|------------------------------|------|
| `Capabilities()` | :39 返回 CAS + ReliableTime + **Watch**，**不声明** AtomicDelete | 正确。SQL 的 `DELETE ... WHERE version=?` 本身是条件删除，但基类没有依赖它做释放语义（释放走墓碑 Update），声明 AtomicDelete 会让上层选到未验证的路径；保守不声明是对的 |
| `Init` | :57 走 `SqlProvider.CreateTableSql`；方言可覆写 | 正确，建表方言无关 |
| `Get` | :161 无行 → `ErrLockNotFound` | 符合契约 |
| `CreateWithVersion` | :98 受影响 0 行 → **`ErrLockAlreadyExists`** | 符合契约（:122 注释说明是按契约而非历史行为） |
| `UpdateWithVersion` | :80 受影响 0 行 → `ErrVersionMiss` | 符合契约（:93），对应"版本不匹配或不存在" |
| `DeleteWithVersion` | :129 受影响 0 行 → `ErrVersionMiss` | 与 Update 口径一致；未声明 AtomicDelete，核心层不会走这条释放路径 |
| `GetTime` | :184 注入 `options.TimeProvider` 则直连；否则 `SqlProvider.NowTimestampSql` + `QueryContext`，结果 `time.Unix(秒,0)` | 可用；**精度只有秒级**（已在 capability.go 与环境文档说明）。`Sweep` 走 `storage.GetTime`，所以这里的时间源决定了 Sweep 的口径 |
| `Close` | 空实现（连接交给 ConnectionManager） | 正确，资源归属清晰 |
| `List` | `NewSqlRowsIterator` | 正确 |
| `Watch` | `NewPollingLockWatcher(x, 500ms)` | 能力声明真实（可用），实现是轮询降级；`CURRENT_CAPABILITIES.md` 已写明 |
| `Schema/重试` | 无自动重试 | 设计选择：重试在 `StorageLock` 的 `Lock()` 重试循环里做（`storage_lock_lock.go:62`），存储层不重试可避免把"真错误"放大成延迟 |

### 1.1 `CreateWithVersion` 的错误码口径

只有 `snowflake` 的 provider 用非裸 INSERT 写法（`MERGE ... WHEN NOT MATCHED`，见
`go-snowflake-storage/snowflake_sql_provider.go:42`），其余 12 个方言都是裸 INSERT 撞唯一键、
由方言子类按驱动错误消息归一。因此：

- 基类 :119 的 `affected == 0 → ErrLockAlreadyExists` 是给 MERGE 这类写法的统一出口；
- 方言层：`postgresql_storage.go:113`、`snowflake_storage.go:39` 都把"duplicate/unique"
  归一为 `ErrLockAlreadyExists`，**与 mysql/oracle/db2 等口径一致**。
- `REVIEW_BACKENDS.md` 第七节曾把该项列为 T4 遗留，**现已收口**：全仓
  `grep CreateWithVersion` 只有上述三处覆写，全部返回 `ErrLockAlreadyExists`。

对互斥性的影响：无。`Lock()` 的循环（`storage_lock_lock.go:62-70`）在
`ErrVersionMiss` 与 `ErrLockAlreadyExists` **两者**都会重试；`TryLock` 两者都归一为 `ErrLockBusy`。
所以这个错误码只影响可重试判定之外的诊断精度，不影响正确性——但统一口径仍然值得做，
因为 `lockNotExists` 的竞态分支（:323）只把 `ErrVersionMiss` 当抢占失败、其它一律当硬错误。

---

## 二、`go-sqldb-storage` 工厂分发

| 入口 | 行为 | 结论 |
|------|------|------|
| `NewStorageBySqlDb(db, cm)` | 无 options，等价 `NewStorageBySqlDbWithOptions(..., nil)` | 保留，向后兼容 |
| `NewStorageBySqlDbWithOptions(ctx, db, cm, opts)` | :50 用 `GetDriverNameForSqlDb` 反射识别驱动 → 分发 | 正确 |
| `GetDriverNameForSqlDb` | :151 只识别 mysql/pq/mssql/sqlite3 四种 `*sql.DB` 实现 | **已知边界**：oracle/db2/… 等无 `*sql.DB` 驱动可判别时返回错误。这些方言应走各自的 `go-xxx-storage` 构造（它们都提供 `NewXxxStorageWithOptions`） |
| `NewStorageByDriverNameWithOptions` | :116 按驱动名分支，未识别 → 错误 | 正确，但错误信息区分了"驱动不支持"与"options 非法" |

`<driver>.SetTimeProvider` 一致性核对（本轮实测）：

| 方言仓 | 有 `SetTimeProvider` | 备注 |
|--------|---------------------|------|
| mysql / mariadb / tidb / sqlserver / postgresql / sqlite3 | 有 | sqlite3 覆写 `GetTime`（`STRFTIME`），其余继承基类的 `NowTimestampSql` |
| snowflake | 有（直接复用 `sql_based_storage.SqlBasedStorageOptions.SetTimeProvider`） | `Sql92Provider` 的裸 INSERT 不保证 CAS，已用 MERGE；`zz_t4_timeprovider_test.go` 有「注入后 GetTime 不查库」的用例 |
| oracle / db2 / dameng / access / firebird / sybase / teradata | 有 | `REVIEW_BACKENDS.md` 已记录，`NowTimestampSql` 方言化 |

---

## 三、26 个 locks 封装逐条结论

共同判定标准（全部 26 仓都过了）：

- **只薄封装**：没有任何一个仓自己实现 CAS/续租/队列，全部委托 `go-storage-lock` +
  底层 `Storage`；
- **不降低一致性要求**：没有任何一个仓把 TimeProvider 写成固定值绕过能力校验
  （此前 s3/oss/obs/bos/cassandra/dynamodb 硬编码 `LocalTimeProvider`，本轮改为包级可替换，
  见第四节）；
- **能力可达**：见第五节。

### 3.1 按能力分三组

**A 组｜有服务端时钟，包级默认时间源 = nil（即用服务端时间），10 仓**

`mysql` `mariadb` `tidb` `sqlserver` `postgresql` `sqldb`（6 个 SQL 类）、
`etcd`（storage 缺省 `time.Now()`）、`zookeeper`（缺省 `localTimeProvider`）、
`mongodb`（服务端 hello.localTime 优先，失败退回 TimeProvider）、`memcache`（见下）

| 仓 | 默认时间源 | `SetDefaultTimeProvider` | `ShutdownAllFactories` | 工厂入口 |
|----|-----------|--------------------------|------------------------|---------|
| go-mysql-locks | nil（库时间） | 有 | 有（dsn + sqldb 两套） | `Dsn` / `SqlDb`，各有 `WithStorageOptions` |
| go-mariadb-locks | nil（库时间） | 有 | 有 | 同上 |
| go-tidb-locks | nil（库时间） | 有 | 有 | 同上 |
| go-sqlserver-locks | nil（库时间） | 有 | 有 | 同上 |
| go-postgresql-locks | nil（库时间） | 有 | 有 | 同上 |
| go-sqldb-locks | nil（库时间） | 有 | 有 | `SqlDb` + `WithStorageOptions` |
| go-etcd-locks | nil（本机时间+可注入） | 有 | 有（client + endpoints 两套） | `Client` / `Endpoints`，各有 `WithStorageOptions` |
| go-zookeeper-locks | nil（同上） | 有 | 有 | 同上 |
| go-mongodb-locks | nil（服务端优先） | 有 | 有（client + uri 两套） | `Client` / `Uri`，各有 `WithStorageOptions` |
| go-memcache-locks | **本机时间**（见下） | 有 | 有（client + servers 两套） | `Client` / `Servers`，各有 `WithStorageOptions` |

**memcache 为什么必须默认注入本机时间**：`go-memcache-storage` 缺省时间源是
`ntp_time_provider.NewNTPTimeProvider(nil)`，即**公共 NTP**。便利封装若沿用这个缺省，
调用方在没有外网的环境里会直接拿不到时间、锁永远起不来。所以这里默认注入本机时间
（`localTimeProvider{}`，定义在 `global_time_provider.go`），显式 `SetDefaultTimeProvider`
或 `WithStorageOptions` 可换成真正的 NTP。这是唯一一个"默认值故意与 storage 缺省不同"的仓，
理由已写进该文件头注释。

**B 组｜ORM 内嵌工厂式，5 仓**

`gorm` `beego` `sqlx` `xorm` `gorp`。

特点：`New<X>LockFactory(db)` 直接返回 `*<X>LockFactory`（内嵌 `*StorageLockFactory[*sql.DB]`），
**没有**包级工厂缓存，因此也**没有** `ShutdownAllFactories` / 包级 `SetDefaultTimeProvider`
——工厂生命周期由调用方自己管（`InitGlobal<X>LockFactory` 或自己持有）。

| 仓 | 时间源入口 | 锁入口 |
|----|-----------|--------|
| go-gorm-locks | `NewGormLockFactoryWithOptions(db, *SqlDbStorageOptions)` | `NewGormLock` / `WithOptions` / `WithStorageOptions` |
| go-beego-locks | `NewBeegoLockFactoryWithOptions(db, *SqlDbStorageOptions)` | 同上 |
| go-sqlx-locks | `NewSqlxLockFactoryWithOptions(db, *SqlDbStorageOptions)` | 同上 |
| go-xorm-locks | `NewXormLockFactoryWithOptions(engine, *SqlDbStorageOptions)` | 同上 |
| go-gorp-locks | `NewGorpLockFactoryWithOptions(dbMap, *SqlDbStorageOptions)` + `GetGorpLockFactoryWithOptions`（带 BeanFactory 缓存） | `NewGorpLock` / `WithOptions` / `WithStorageOptions` |

这五个仓的 Storage 都由 `sqldb_storage.NewStorageByDriverNameWithOptions` 或
`NewStorageBySqlDbWithOptions` 建，`SqlDbStorageOptions` 直接透传 → 时间源可达。

**C 组｜无时间源注入点，判定有意不支持，4 仓**

| 仓 | 原因（已核实） |
|----|---------------|
| go-leveldb-locks | `LevelDBStorageOptions` 无 `TimeProvider` 字段；`GetTime` = `time.Now()`（嵌入式单机介质无服务端时钟）。本轮补了 `KeyPrefix` 透传入口，但**有意不提供**时间源注入 |
| go-redis-locks | `GetTime` = `client.Time(ctx)`（Redis 服务端时间），天然可靠，没有需要替代的场景。本轮补了 `KeyPrefix` 透传入口，**有意不提供**时间源注入 |
| go-memory-locks | `memory_storage.NewMemoryStorage()` 零参数，`GetTime` = `time.Now()`；进程内语义，跨机时钟同步无从谈起 |
| go-kv-locks / go-http-locks | 同上，零参数构造，`GetTime` = `time.Now()` |

若确实需要在这四类介质上注入外部时间源，正确做法是自己用 `go-<x>-storage` 构造带
`TimeProvider` 的 Storage（这四类 storage 中 leveldb/redis 都不支持，memory/kv/http 也不支持），
或直接用 `StorageLockOptions.TimeProvider`（只作用于 StorageLock 自身与租约判定，
不覆盖 `Sweep`）。这一点在下面第五节展开。

### 3.2 工厂 Shutdown 是否会关掉调用方传入的连接（既有事实，三向不一致）

审查中确认的一个**跨仓不一致**，本轮不改（改语义会破坏已有调用方的资源所有权假设），
只记录：

| 位置 | `Shutdown` 行为 |
|------|----------------|
| `go-storage/fixed_sqldb_connection_manager.go:51`（sqldb-locks 用） | `db.Close()` — **会关** |
| `go-mysql-storage` / `go-postgresql-storage` / `go-sqlserver-storage`（方言仓 dsn/sqldb 入口） | `db.Close()` — **会关** |
| `go-gorm-locks` / `go-xorm-locks` 的 ConnectionManager | 空实现 — **不关**（`gorm_connection_manager.go:41` 仍是 TODO） |
| `go-beego-locks`（`x.db.DB.Close()`）/ `go-sqlx-locks`（`x.db.Close()`）/ `go-gorp-locks`（`x.dbMap.Db.Close()`） | **会关** |
| `go-etcd-locks` | `client.Close()` — **会关** |
| `go-zookeeper-locks` | `conn.Close()` — **会关** |
| `go-mongodb-locks` | `client.Disconnect()` — **会关** |
| `go-s3-locks`/`obs`/`oss`/`bos`/`cassandra`/`dynamodb`/`redis`/`leveldb` | 见各 storage；s3 系只清引用，redis/leveldb 会 `Close` |

含义：**`ShutdownAllFactories` 之后不能继续用同一个 db/client 复用**，对会关的那批仓
必须重新建连接（`go-sqldb-locks/zz_t4_timeprovider_test.go` 的缓存用例就踩到了这一点，
注释里已写明）。gorm/xorm 是唯二"关了也不影响"的仓，反过来说它们会漏掉连接释放。
这条已作为遗留项写入 `REVIEW_BACKENDS.md` 第七节。

---

## 四、本轮修的缺陷（带编号）

### T4-1｜对象存储/NoSQL 封装无法按工厂实例指定 Storage 选项

原状：s3/oss/obs/bos/cassandra/dynamodb 只有 `SetDefaultTimeProvider`（进程级默认），
调用方**无法**为某一套 KeyPrefix / Region / TableName 单独指定，也不能显式覆盖时间源
（`SetDefaultTimeProvider` 影响之后新建的**所有**工厂）。

修复：每仓新增 `global_storage_options.go`，提供两条 `WithStorageOptions` 入口
（有 endpoint 入口的仓再加两条），显式传入的 `*StorageOptions` 优先于包级默认，
其中 `ConnectionManager` 一律被强制替换为"复用入参 client/session"的管理器，
`BucketName`/`TableName`/`Keyspace` 为空时回填入口参数。

```go
GetS3LockFactoryByClientWithStorageOptions(ctx, client, bucket, *s3_storage.S3StorageOptions)
NewS3LockByClientWithStorageOptions(ctx, client, bucket, lockId, *S3StorageOptions, *StorageLockOptions)
GetS3LockFactoryByEndpointWithStorageOptions(ctx, config, *S3StorageOptions)
NewS3LockByEndpointWithStorageOptions(ctx, config, lockId, *S3StorageOptions, *StorageLockOptions)
```

### T4-2｜redis/leveldb 封装没有 Storage 选项入口

修复：同样新增 `global_storage_options.go`，补 `KeyPrefix` 透传。
**时间源仍不提供**——这两个 storage 的 options 里根本没有该字段（见 3.1 C 组）。

### T4-3｜导出句柄入口不校验 nil（23 仓）

原状：`GetXxxLockFactoryByClient(ctx, nil)` / `NewLockBySqlDb(ctx, nil, ...)` 把 nil
直接作为 BeanFactory 的 key，init 时 `client.Xxx()` / `db.Driver()` 直接 panic。
`CreateStorageFor<ORM>WithOptions(ctx, nil, ...)` 同理。

修复：全部在导出口最早返回 `fmt.Errorf("... can not nil")`。涉及 23 个仓
（mysql/mariadb/tidb/sqlserver/postgresql/sqldb、gorm/beego/sqlx/xorm/gorp、
redis/leveldb、s3/obs/oss 的 endpoint 入口）。

**核实方式**：把 leveldb 的守卫临时删掉，`TestT4_StorageOptions_NilInputsRejected`
立刻 FAIL；恢复后 PASS。证明测试真能拦住回归，不是空断言。

### T4-4｜watch 注释与实现不符（postgresql / mongodb）

`postgresql_storage.go:65` 写"支持 LISTEN/NOTIFY"，`mongodb_storage.go:111` 写
"支持 Change Streams"，实际都是 `NewPollingLockWatcher(500ms)`。能力声明本身真实
（Watch 可用），但注释会让使用方误判实时性与部署要求（Change Streams 需副本集）。
已改为如实描述轮询降级及为什么不用原生方案。

---

## 五、能力可达性逐项论证

`StorageLockFactory` 只暴露 `Storage` 与 `ConnectionManager` 两个字段
（`go-storage-lock-factory/storage_lock_factory.go:11`），因此可达性只需看：
① 包级函数是否接受 `storage.Storage`；② `*StorageLock` 上的方法是否覆盖。

| 能力 | 形态 | 如何从封装层到达 | 结论 |
|------|------|-----------------|------|
| `Sweep` / `SweepStale` | 包级函数 `(ctx, storage, opts)` | `factory.Storage` 直接传 | 可达。**但时间口径由 `storage.GetTime` 决定**（`sweep.go:131`），与 `StorageLockOptions.TimeProvider` **不是同一个源**。这就是本轮所有"透传到 Storage 一层"改动的根本原因 |
| `ListLocks` / `CountLocks` | 包级函数 `(ctx, storage, prefix)` | `factory.Storage` | 可达 |
| `Inspect` / `Waiters` / `Subscribe` / `Unsubscribe` / `WithLock` / `BeginLease` / `Renew` / `TTL` / `IsLocked` / `GetOwner` / `GetFencingToken` / `RLock` / `WLock` / `TryUpgrade` / `Downgrade` / `OwnedContext` | `*StorageLock` 方法 | 工厂的 `CreateLock` / `CreateLockWithOptions` 返回 `*StorageLock` | 全部可达 |
| 指标 / 事件 | `events` 包，`StorageLockOptions` 的事件回调 | 锁选项 | 可达 |
| `HealthCheckable` | 独立接口 | 各 storage 是否实现 | 与封装层无关（HTTP 服务端 `/health` 已在 T5 接线，见 `REVIEW_CONTRACTS.md` §四）；53 个后端仍均未实现该可选接口 |

结论：**没有任何一个新增能力被封装层挡住**。封装层能挡住的只有"构造 Storage 时能传什么参数"，
已由第四节补齐。

### 5.1 为什么时间源要落到 Storage 层（论证）

`StorageLock` 自己做租约判定时用 `x.getTime` → `options.TimeProvider`（未设则 `storage.GetTime`）。
而 `Sweep`/`SweepStale` 是**独立于锁实例**的运维动作，签名只有 `storage.Storage`，
拿不到 `StorageLockOptions`，只能用 `storage.GetTime`。

如果只给 `StorageLockOptions` 补 TimeProvider：锁的租约按注入的 NTP 判定，清理按存储缺省
（可能是本机时间或公共 NTP）判定 → 两者会在"墓碑何时可删"上打架（时钟慢的节点长时间不敢删、
时钟快的节点提前删掉别人还要续租的记录）。所以要覆盖全部时间口径，必须把时间源注入到
Storage 一层——这正是 `SqlDbStorageOptions.SetTimeProvider`、`S3StorageOptions.SetTimeProvider`
等字段存在的意义，也是每个仓都提供 `WithStorageOptions` 入口的原因。

---

## 六、验证证据

```
# 基类（验收标准 validate）
cd go-sql-based-storage && GOWORK=off go test ./... -count=1
ok  github.com/storage-lock/go-sql-based-storage  0.014s
ok  .../examples/use_sql_based_storage            0.012s

# 26 个封装仓（GOWORK=off go test ./... -count=1，全部 ok）
mysql 0.008s  mariadb 0.010s  tidb 0.007s  sqlserver 0.011s  postgresql 0.007s
sqldb 0.038s  gorm 0.023s  beego 0.020s  sqlx 0.021s  xorm 0.015s  gorp 0.016s
etcd 9.016s  memcache 0.015s  mongodb 0.037s  zookeeper 0.013s
redis 0.028s  leveldb 0.048s
s3 10.420s  obs 8.118s  oss 0.017s  bos 0.013s  cassandra 0.012s  dynamodb 0.008s
memory 0.007s(+examples 0.005s)  kv 0.006s  http 0.005s

# 新增回归测试（逐个实跑，非"应可"）
TestT4_StorageOptions_ExplicitWinsOverDefault   PASS  (s3/obs/oss/bos/cassandra/dynamodb)
TestT4_StorageOptions_NilOptionsFallsBack       PASS  (同上)
TestT4_StorageOptions_NilInputsRejected         PASS  (同上 + leveldb/redis + 15 个 nil 回归测试)
TestT4_StorageOptions_LockUsesExplicitTime      PASS  (6 个对象存储/NoSQL 仓，断言 LockBeginTime 来自注入源)
TestT4_StorageOptions_KeyPrefixPassthrough      PASS  (redis/leveldb，直读原始 key 证明前缀生效)
TestT4_TimeProvider_*                           PASS  (etcd/memcache/mongodb/zookeeper/sqldb 上一轮已加)
```

版本：本轮改动的 23 个封装仓打 tag（redis/leveldb `v0.1.1`，其余 `v0.1.2`），
postgresql/mongodb storage `v0.1.2`，全部已 push。

---

## 七、遗留到 T5

| 项 | 说明 |
|----|------|
| 工厂 Shutdown 关连接的三向不一致 | §3.2 已记录。建议后续在 `ConnectionManager` 接口文档里明确"是否拥有连接所有权"，或在 locks 仓统一加 `KeepConnectionManager` 选项。改语义需单独一轮 |
| gorm/xorm 的 ConnectionManager 是空实现 | 漏掉连接释放（`gorm_connection_manager.go:41` TODO）。与上一条同批处理 |
| `HealthCheckable` 未接线 | **已解决（T5）**：HTTP 服务端已接线（见 `REVIEW_CONTRACTS.md` §四）；存储侧未实现属部署按需补 |
| `List` 迭代器无法携带错误 | 见 `REVIEW_BACKENDS.md` §3 P2 |
| 真实介质锁语义套件（≥5 后端） | **已完成（T5）**：8 个真实后端 × 34 子用例 272 全 PASS（MySQL/PG/Redis/etcd/MongoDB/ZooKeeper/memcached/LevelDB），明细见 `go-storage-lock/CURRENT_CAPABILITIES.md` 第七节 |
