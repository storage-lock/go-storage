# 53 个存储后端逐条审查（T3）

> 审查日期 2026-12-25。范围：`go-storage` 抽象层之下的 **53 个具体后端**（不含
> `go-storage` 抽象基类、`go-sql-based-storage` 公共实现、`go-sqldb-storage` 工厂、
> `go-remote-storage` 远程代理）。
>
> 结论口径沿用 `REVIEW_CONTRACTS.md`：
> **合格** = 声明与实现一致、契约满足、有回归守护；**缺陷** = 行为与契约不符或静默失败；
> **已修** = 本批已修复并带回归测试；**已知限制** = 结构性限制，记录在案暂不修（附理由）。
>
> 机器可复核的数字由 `go-storage-lock/scripts/verify_capabilities.py` 产出，不手抄。

## 零、总账

```bash
$ python3 -I go-storage-lock/scripts/verify_capabilities.py --workspace .
storage_repos 57   concrete_backends 53
by_kind {native: 34, conditional: 2, wrapper: 16, unknown: 1}
usable_as_lock 49  locks_repos 26
not_usable ['go-berkeleydb-storage', 'go-bos-storage', 'go-firebase-storage', 'go-hbase-storage']
with_atomic_delete 12  with_atomic_batch ['go-memory-storage']
without_watch ['go-firebase-storage']
```

| 结论 | 数量 | 后端 |
|------|-----:|------|
| 已修（带回归测试） | 8 | `firebase` `filesystem` `s3` `oss` `obs` `bos` `etcd` `ledisdb` |
| 合格（无需改动） | 45 | 其余全部（其中 `s3`/`obs` 本轮又补了 `nil` 守卫，见 §4.7） |
| 虚标已摘 | 1 | `firebase`（此前声明 `AtomicDelete`，实现不是条件删除） |
| 缺漏已补 | 2 | `etcd` / `ledisdb`：原先**没有 `TimeProvider` 注入点**，已补齐 |
| 工具缺陷已修 | 1 | `verify_capabilities.py`：`"examples" in root` 子串判断漏掉单数 `example/`，把各仓 example 里的包外引用误判成"内嵌自己"（§五） |
| 已知限制（记录不修） | 3 类 | List 迭代器无法携带错误（P2）、Watch 多为轮询（A4）、SQL 家族秒级时间（A5） |
| 不能用作锁后端 | 4 | `berkeleydb` `hbase`（缺默认 `ReliableTime`）、`bos`（缺 `CAS`）、`firebase`（四个能力全无） |

`usable_as_lock = 49` 的算术：`53 - 4`。其中 `berkeleydb`/`hbase` 注入 `TimeProvider`
后可用（能力条件化），`bos`/`firebase` 必须换介质。

---

## 一、53 行矩阵

`声明` 列是各仓 `Capabilities()` 的**源码实际返回**（不是注释）。
`Watch实测` 列是 `Watch()` 方法体的实现方式，用来对照"`Watch` 能力"这个声明到底是什么。

| # | 后端 | 家族 | 声明 | 可用 | Watch 实测 | 时间源 | 结论 |
|--:|------|------|------|:----:|-----------|--------|------|
| 1 | `go-access-storage` | SQL | CAS RT W | Y | 轮询 500ms | 继承基类（Access 方言 SQL） | 合格 |
| 2 | `go-berkeleydb-storage` | 嵌入式 KV | CAS W（条件化 +RT） | N | 轮询 500ms | **仅注入**，未注入时 `GetTime` 报错 | 合格（范式正确） |
| 3 | `go-bos-storage` | 对象存储 | RT W | N | 轮询 500ms | 本机 / 可注入 | **已修**（错误分类）＋**缺陷**（缺 CAS，见 §2.2） |
| 4 | `go-cassandra-storage` | NoSQL | AD CAS RT W | Y | 轮询 500ms | 本机 / 可注入 | 合格（LWT 正确） |
| 5 | `go-ceph-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 6 | `go-dameng-storage` | SQL | CAS RT W | Y | 轮询 500ms | 达梦方言 SQL（秒级） | 合格（见 A5） |
| 7 | `go-db2-storage` | SQL | CAS RT W | Y | 轮询 500ms | DB2 方言 SQL（秒级） | 合格（见 A5） |
| 8 | `go-dynamodb-storage` | NoSQL | AD CAS RT W | Y | 轮询 500ms | 本机 / 可注入 | 合格（条件写正确） |
| 9 | `go-etcd-storage` | 共识 | AD CAS RT W | Y | **原生 Watch** | 本机 / **本轮新增可注入** | **已修**（补 TimeProvider） |
| 10 | `go-fastdfs-storage` | S3 包装 | 转发 s3 | Y | 轮询 500ms | 继承本机 / 可注入 | 合格 |
| 11 | `go-filesystem-storage` | 文件系统 | AD CAS RT W（flock 平台条件化） | Y | 轮询 500ms | 本机 | **已修**（lockId 路径穿越） |
| 12 | `go-firebase-storage` | NoSQL | **空** | N | 轮询 1s | 本机 | **已修**（虚标摘除＋`null` 翻译＋NotFound 映射） |
| 13 | `go-firebird-storage` | SQL | CAS RT W | Y | 轮询 500ms | Firebird 方言 SQL（秒级） | 合格（见 A5） |
| 14 | `go-glusterfs-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 15 | `go-hbase-storage` | NoSQL | CAS W（条件化 +RT） | N | 轮询 500ms | **仅注入**，未注入时 `GetTime` 报错 | 合格（范式正确） |
| 16 | `go-hdfs-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 17 | `go-http-storage` | 进程内 | AD CAS RT W | Y | 轮询 500ms | `time.Now()` | 合格 |
| 18 | `go-juicefs-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 19 | `go-kodo-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 20 | `go-ks3-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 21 | `go-kv-storage` | 进程内 | AD CAS RT W | Y | 轮询 500ms | `time.Now()` | 合格 |
| 22 | `go-ledisdb-storage` | 服务端 KV | AD CAS RT W | Y | 轮询 500ms | 本机 / **本轮新增可注入** | **已修**（补 TimeProvider） |
| 23 | `go-leofs-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 24 | `go-leveldb-storage` | 嵌入式 KV | AD CAS RT W | Y | 轮询 500ms | 本机 | 合格 |
| 25 | `go-mariadb-storage` | SQL | 转发 mysql（nil 守卫） | Y | 轮询 500ms | 继承 MySQL 方言 SQL | 合格 |
| 26 | `go-memcache-storage` | 服务端 KV | CAS RT W（**不声明 AD**） | Y | 轮询 500ms | **NTP 默认**，可注入 | 合格（AD 摘除理由充分） |
| 27 | `go-memory-storage` | 进程内 | **AB** AD CAS RT W | Y | 轮询 500ms | `time.Now()` | 合格（唯一 AtomicBatch） |
| 28 | `go-minio-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 29 | `go-mongodb-storage` | NoSQL | CAS RT W | Y | 轮询 500ms | **服务端 `hello` localTime**，回退 NTP | 合格 |
| 30 | `go-moosefs-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 31 | `go-mysql-storage` | SQL | CAS RT W | Y | 轮询 500ms | MySQL 方言 SQL（秒级） | 合格（见 A5） |
| 32 | `go-object-based-storage` | S3 包装 | 转发 s3 | Y | 轮询 500ms | 继承本机 / 可注入 | 合格 |
| 33 | `go-obs-storage` | 对象存储 | CAS RT W | Y | 轮询 500ms | 本机 / 可注入 | **已修**（错误分类） |
| 34 | `go-oceanbase-storage` | SQL | CAS RT W | Y | 轮询 500ms | OceanBase 方言 SQL（秒级） | 合格（见 A5） |
| 35 | `go-oracle-storage` | SQL | CAS RT W | Y | 轮询 500ms | `NowTimestampSql`（秒级） | 合格（见 A5） |
| 36 | `go-oss-storage` | 对象存储 | CAS RT W | Y | 轮询 500ms | 本机 / 可注入 | **已修**（错误分类） |
| 37 | `go-percona-storage` | SQL | CAS RT W | Y | 轮询 500ms | Percona 方言 SQL（秒级） | 合格（见 A5） |
| 38 | `go-postgresql-storage` | SQL | CAS RT W | Y | 轮询 500ms | **`CURRENT_TIMESTAMP` 服务端时钟** | 合格 |
| 39 | `go-qingcloud-object-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 40 | `go-redis-storage` | 服务端 KV | AD CAS RT W | Y | **原生 Pub/Sub→Keyevent** | **`TIME` 服务端时钟** | 合格 |
| 41 | `go-riak-s2-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 42 | `go-rocksdb-storage` | 嵌入式 KV | AD CAS RT W | Y | 轮询 500ms | 本机 / 可注入 | 合格 |
| 43 | `go-s3-storage` | 对象存储 | CAS RT W | Y | 轮询 500ms | 本机 / 可注入 | **已修**（错误分类 ×2 处） |
| 44 | `go-snowflake-storage` | SQL | CAS RT W | Y | 轮询 500ms | `DATE_PART('epoch_second', …)`（秒级） | 合格（MERGE 保 CAS，见 A5） |
| 45 | `go-sqlite3-storage` | SQL | CAS RT W | Y | 轮询 500ms | `STRFTIME('%s','now')`（**秒级**） | 合格（见 A5） |
| 46 | `go-sqlserver-storage` | SQL | CAS RT W | Y | 500ms 轮询 | **`CURRENT_TIMESTAMP` 服务端时钟** | 合格 |
| 47 | `go-sybase-storage` | SQL | CAS RT W | Y | 轮询 500ms | Sybase 方言 SQL（秒级） | 合格（见 A5） |
| 48 | `go-teradata-storage` | SQL | CAS RT W | Y | 轮询 500ms | Teradata 方言 SQL（秒级） | 合格（见 A5） |
| 49 | `go-tidb-storage` | SQL | 转发 mysql（nil 守卫） | Y | 轮询 500ms | 继承 MySQL 方言 SQL | 合格 |
| 50 | `go-us3-storage` | S3 包装 | 转发 s3 | Y | 轮询 500ms | 继承本机 / 可注入 | 合格 |
| 51 | `go-uss-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 52 | `go-zenko-storage` | S3 包装 | 继承 s3 | Y | 继承轮询 | 继承本机 / 可注入 | 合格 |
| 53 | `go-zookeeper-storage` | 共识 | AD CAS RT W | Y | 轮询 500ms | 本机 / 可注入 | 合格（见 A4） |

缩写：`CAS`=CAS 线性一致条件写、`RT`=ReliableTime、`AD`=AtomicDelete、`W`=Watch、
`AB`=AtomicBatch。所有后端的 `GetTime`/`Capabilities()` 行号见 §六。

---

## 二、本批修复（8 个后端，逐条附证据）

### 2.1 `go-firebase-storage` —— 虚标 + 两处契约违反

三处缺陷，全部修复：

1. `Capabilities()` 返回 `[AtomicDelete]` 是**虚标**。`DeleteWithVersion` 是
   `GET` 校验版本 → 无条件 `DELETE` 两步，中间别人可能已改成新版本，不是条件删除
   （`firebase_storage.go:98` 起）。改为返回空切片并写明理由。
   后果核对：核心层从不读 `CapabilityAtomicDelete`（全工作区 grep 无消费方），
   释放路径统一走墓碑 `UpdateWithVersion`，所以摘除声明**不影响任何行为**，只是让
   `verify_capabilities.py` 的 `usable_as_lock` 变准（此前 firebase 被算作"可用"，
   实际 `NewStorageLock` 一直拒绝它）。
2. `Get` 不翻译 Firebase REST 的 `200 + 字面量 null`。记录不存在时 REST 返回 `null`
   而不是 404，原实现把 `"null"` 当正常 JSON 字符串返回，上层拿到 `lock_id=""`
   的零值记录（`firebase_storage.go:156` 起）。现在 `bytes.TrimSpace` 后为空或
   `"null"` 一律 `ErrLockNotFound`。
3. `DeleteWithVersion` 遇到不存在时抛 `ErrLockNotFound`（硬错误），而契约要求条件写
   返回 `ErrVersionMiss`（`firebase_storage.go:220` 起）。

回归测试 `zz_capabilities_test.go`（httptest 假 Firebase，6 个用例）：

```
$ cd go-firebase-storage && GOWORK=off go test ./... -count=1
ok  github.com/storage-lock/go-firebase-storage  0.014s
```

- `TestCapabilitiesHonest`：断言 caps 为空、`SupportsAtomicDelete==false`、
  `NewStorageLockWithOptions` 返回 `ErrStorageCapabilityMissing`
- `TestGetMissingReturnsErrLockNotFound` / `TestGetExistingRecordRoundTrip`
- `TestDeleteWithVersionMissingReturnsVersionMiss` / `TestUpdateWithVersionMissingReturnsVersionMiss`
- `TestGetDoesNotSwallowServerError`：503 不得变成 NotFound

### 2.2 `go-bos-storage` —— 缺 CAS（判定：不能修，如实下降）

BOS 的 `CreateWithVersion` 用 `x-bce-forbid-overwrite` 服务端原子防覆盖（这是真 CAS），
但 `UpdateWithVersion` 是 GET → `PutObjectFromBytes`，**SDK 未暴露 `If-Match` 条件头**，
所以"读版本+覆盖写"不是一次线性一致提交（`bos_storage.go:158` 起，注释已写明）。
因此本仓**不声明 `CAS`**，`usable=false`，`NewStorageLock` 会拒绝它——这是正确行为。

本批实际修的是它的**错误分类**（`bos_connection_manager.go`）：`isBosPreconditionError`
/ `isBosNotFoundError` 改为 `errors.As(&bce.BceServiceError)`（`EPRECONDITION_FAILED`
/ `Code` / `StatusCode`），字符串回退删掉宽泛的 `"condition"` 与裸 `"404"`。
理由与 s3/oss/obs 相同：宽泛匹配把真实故障当 CAS 冲突无限重试，或把网关 404
当"锁不存在"去抢占。

### 2.3 `go-filesystem-storage` —— `lockId` 路径穿越（可写到 workspace 之外）

`lockId` 被直接拼进目录名与 flock 文件名（`storage-lock-<id>.lock`）。探针实测
`lockId="../../escape"` 时 `CreateWithVersion` 返回 `nil`，锁目录建到 workspace
**之外**，父目录还多出 `escapeflock.lock` —— 属于任意路径写入。

修复：新增导出函数 `CheckLockId`（`file_system_storage.go:171`）拒绝空串、`.`、`..`、
含 `/` `\` NUL、以及 `filepath.Base(id) != id` 的 id；在 `UpdateWithVersion`、
`CreateWithVersion`、`DeleteWithVersion`、`Get`、`Watch` 五个入口开头调用。
哨兵错误在 `errors_t3.go`（`ErrEmptyLockId` / `ErrInvalidLockId`）。

回归测试 `zz_t3_lockid_test.go`（9 个恶意 id + 6 个正常 id + 单元级）：

```
$ cd go-filesystem-storage && GOWORK=off go test ./... -count=1
ok  github.com/storage-lock/go-filesystem-storage  3.067s
```

### 2.4 `go-s3-storage` —— 错误分类宽泛（两处）

`isPreconditionError` 原先用 `strings.Contains(errStr, "Condition")` 兜底——任何带
"Condition" 字样的错误（含 `ConditionalWrite failed`）都被翻译成 `ErrVersionMiss`，
上层据此当"CAS 没抢到"无限重试，真实故障被永久掩盖。改为优先
`errors.As(&minio.ErrorResponse)` 判 412/`PreconditionFailed`，字符串回退只保留
精确短语。`isNotFoundError` 同理：裸 `"404"` 会把网关 404 页面当"对象不存在"。

另外 `UpdateWithVersion` 的 `obj.Stat()` 分支仍残留
`strings.Contains(err.Error(), "NoSuchKey") || strings.Contains(err.Error(), "404")`
（`s3_storage.go:207` 起），本批改为复用 `isNotFoundError` —— `Stat` 内部是同一次
HEAD 请求，错误同样是 `minio.ErrorResponse`，没有理由降级到裸字符串。

回归测试 `zz_t3_errclass_test.go`：类型化 412 命中、`502/BadGateway` 不命中、
`connection reset: ConditionalWrite failed` 不命中、`upstream returned 404 page` 不命中。

### 2.5 `go-oss-storage` / `2.6 go-obs-storage` —— 同 2.4

- OSS 用 `oss.ServiceError`（**值类型**，实测 SDK 返回的是值）：412/409 或
  `PreconditionFailed`/`ConditionNotMatch`/`FileAlreadyExists`/`ForbidOverwrite`；
  `isNotFoundError` 用 404/`NoSuchKey`。去掉 `"condition"`、`"Conflict"`、裸 `"404"`。
- OBS 走 S3 兼容客户端，用 `minio.ErrorResponse`；5 处 404 字符串判断全部换成
  `isNotFoundError`。

既有测试的假错误一并换成类型化错误，并把"宽泛子串**不再**命中"作为显式断言
（`oss_branches_test.go:109-113`）——这正是修复要守住的行为：

```
$ go test ./... -count=1
ok  github.com/storage-lock/go-oss-storage  0.007s
ok  github.com/storage-lock/go-obs-storage  5.039s
```

### 2.7 `go-etcd-storage` / `2.8 go-ledisdb-storage` —— 完全没有时间源注入点

两者都声明 `CapabilityReliableTime`（靠本机时间代偿），但 `StorageOptions` **没有
`TimeProvider` 字段**，用户无法注入 NTP —— 与 `go-storage` 契约里"ReliableTime 可
由外部 `TimeProvider` 替代"的路径冲突，等于把"本机时钟恰好同步"这个假设写死。

修复：两个 options 新增 `TimeProvider` + `SetTimeProvider`
（`etcd_storage_option.go:18-46`、`ledisdb_storage_option.go:18-45`），`GetTime`
改为注入优先、否则回退 `time.Now()`（并对 `options == nil` 容错）。
`Capabilities()` 上方补注释写清"本机时间代偿，跨机部署须注入"。

回归测试 `zz_t3_timeprovider_test.go`（两仓各一份）：注入固定时间被采用、未注入回退
本机 ±1s、`options=nil` 不 panic。

```
$ go test ./... -count=1
ok  github.com/storage-lock/go-etcd-storage    0.111s
ok  github.com/storage-lock/go-ledisdb-storage 0.004s
```

---

## 三、能力自述 ≠ 证明：三个口径问题（不改代码，写清楚）

### A4｜`CapabilityWatch` 在 53 个后端里有 52 个声明，只有 2 个是原生

实测：`Watch()` 方法体里 `NewPollingLockWatcher(500ms)` 的有 **50 个**（含全部 SQL、
全部对象存储、全部 S3 包装、memory/kv/http/filesystem/leveldb/rocksdb/zookeeper/
memcache/mongodb/cassandra/dynamodb/hbase/berkeleydb）；原生只有：

- `go-etcd-storage`：`client.Watch(ctx, key)`（`etcd_storage.go:298`）
- `go-redis-storage`：Pub/Sub 优先、失败退 Keyevent（`redis_storage.go:246/260/304`）

结论：`CapabilityWatch` 的实际语义是"**有变更检测能力（可能是 500ms 轮询）**"，
不是"原生推送"。这不算虚标（契约里 `CapabilityWatch` 只要求"能监听"，轮询也是监听），
但**任何文档/注释把它写成"原生通知"都是错的**，尤其：

- `go-postgresql-storage/postgresql_storage.go:64` 注释写"支持 LISTEN/NOTIFY 作为 Watch
  能力"，实现是 `NewPollingLockWatcher` —— **注释与实现不符**（代码不改，此处记录）；
- `go-mongodb-storage/mongodb_storage.go:111` 注释写"支持 Change Streams"，实现是轮询；
- `go-redis-storage/redis_storage.go:98` 的 Keyspace Notifications 说法是对的（实现确实先试
  Pub/Sub）—— 但注意它**不是** keyspace notification，是先自建 channel 再退 keyevent，
  措辞应改为"Pub/Sub 通知（失败退 keyevent）"。

已在 `CURRENT_CAPABILITIES.md` 把该行改写为"声明 Watch（仅 etcd/Redis 为原生，其余为
500ms 轮询降级）"。

### A1｜`CapabilityReliableTime` 在 9 个无服务端时钟介质上被宽松声明

`s3` `oss` `obs` `bos` `cassandra` `dynamodb` `zookeeper` `ledisdb` `etcd` 都声明 RT，
但都只能在"客户端时钟同步良好"的前提下成立（对象存储/NoSQL/共识系统不提供时间 API，
Cassandra 的 `WRITETIME` 是写入时间戳不是当前时间）。**本轮不做的是**改声明——
26 个 locks 封装与已发布版都按这些声明建锁，改声明等于全线降级。做的是：

1. 每个后端 `Capabilities()` 注释写明"本机时间代偿；跨机部署须注入 NTP"；
2. 补齐所有后端的注入点（`etcd`/`ledisdb` 本轮新增，其余本来就有；
   逐仓核对 `SetTimeProvider` 存在于 s3/oss/obs/bos/cassandra/dynamodb/zookeeper/rocksdb 的 options）；
3. ~~9 个 locks 封装硬编码注入 `&XxxStorage.LocalTimeProvider{}`~~ **已在 T4 修复**。
   这 9 处（`go-s3-locks` 两处、`go-oss-locks` 两处、`go-obs-locks` 两处、
   `go-bos-locks`、`go-cassandra-locks`、`go-dynamodb-locks`）此前把"本机时间"写死进工厂
   构造函数，调用方无法注入 NTP。修复方式：改为包级可替换默认时间源
   （`currentTimeProvider`/`SetDefaultTimeProvider`，默认仍为本机时间以保持向后兼容），
   并新增 `*WithStorageOptions` 入口允许按工厂实例显式指定时间源与 KeyPrefix/Region。
   T4 一并补齐的还有 `etcd`/`zookeeper`/`mongodb`/`memcache`/`sqldb` 五个仓
   （memcache 因 storage 缺省是公共 NTP，包级默认改为注入本机时间）。逐仓结论见
   [`REVIEW_FACTORY_AND_LOCKS.md`](REVIEW_FACTORY_AND_LOCKS.md)。

`CapabilityReliableTime` 的替代语义（`go-storage/capability.go`）是"可被外部 TimeProvider
替代"，而不是"Storage 自己一定有时钟"。所以严格说这些后端声明 RT 是"**声明了一个需要
外部条件才成立的假设**"，不是"撒谎"，但必须在清单里把它标成条件性成立。已在
`CURRENT_CAPABILITIES.md` 中写明。

### A5｜SQL 家族与 SQLite3 的时间源只有**秒级精度**

`go-sql-based-storage.GetTime`（`sql_based_storage.go:186-228`）执行
`NowTimestampSql` 并把结果 `time.Unix(sec, 0)`——**秒级截断**，`RAND`/`RUNNING` 的
亚秒偏差被抹平。同样秒级的还有 sqlite3（`STRFTIME('%s','now')`）、oracle/db2/dameng/
access/firebird/sybase/teradata/snowflake/percona/mysql/oceanbase（Unix 秒）。
只有 postgresql / sqlserver 用 `CURRENT_TIMESTAMP` 直接拿 `time.Time`（亚秒）。

影响：`LeaseExpireAfter` 默认 5min、续租 30s，秒级精度相对可接受（误差 ≤1s）；
但若用户把 `LeaseExpireAfter` 调到 3s（options 允许的下限），秒级时间会让"剩余租约"
抖动 ~1/3。记录在案，不改实现（改成亚秒要逐方言改 `NowTimestampSql` 返回类型，
13 个方言全要真实驱动验证，成本/收益不匹配）。`go-storage/capability.go` 已写明
"时间偏差应远小于 `LeaseExpireAfter`"，属用户侧的部署约束。

### P2｜List 无法把"单条坏记录"的错误带出来（结构性限制）

53 个后端里有 15 个在 `List()` 里用 `continue` 跳过坏记录（s3=5、obs=5、oss=4、bos=4、
memcache=4、filesystem=4、etcd=3、dynamodb=3、ledisdb=3、redis=3、zookeeper=3、
hbase=2、leveldb=2、rocksdb=1、cassandra=1）；其余（berkeleydb/kv/http/memory/mongodb/
sqlite3/sqlserver/sql-based）遇坏记录直接返回错误。**跳过本身不是缺陷**（一条损坏记录
不该让整轮清理中断），问题是跳过的错误**没有任何通道上报**：

- `go_iterator.Iterator[T]` 只有 `Next/Value`；`ErrorableIterator[T]` 才有 `NextE/ValueE`，
  而各后端的 `List` 返回静态类型是 `Iterator`，`go_iterator.FromSlice` 也无法携带错误；
- 四个调用方（`sweep.go:195` 前的遍历、`lock_query.go:21`、`go-remote-storage/server/handler.go:381`、
  `server/retention.go:191/246`）全部用 `iter.Next()`，**从不检查迭代器错误**——
  即便后端把错误记进了 `ErrorableIterator`，调用方也读不到。

要修必须**同时**改 53 个后端的 List 返回类型（改用 `ErrorableIterator`）+ 4 个调用方
+ `go-iterator` 上游（`FromSlice` 无错误携带版）。这是一个跨仓库的 API 变更，本轮不做，
作为 T5 的能力清单遗留项 P2 记录：**运维视角的 List 可能漏显示损坏记录，且无日志**。
短期缓解：`Sweep` 的 `Failed` 计数已能反映"删除失败"，但"根本没被 List 出来"的记录
依然不可见。

---

## 四、能力声明的逐项核验（#2：无虚标、无漏标）

### 4.1 CAS：逐个确认是"线性一致条件写"而不是"Check-Then-Act"

| 介质 | 机制 | 结论 |
|------|------|------|
| SQL（15 个） | 单条 `UPDATE … WHERE version=?` / `INSERT` 撞唯一约束 / Snowflake `MERGE` | 真 CAS |
| SQLite3 | 同上（本地单文件，`UPDATE … WHERE version=?`） | 真 CAS |
| filesystem | `flock` 排他 + 临界区内"读版本+校验+rename 写" | 真 CAS（Linux/macOS；非 Unix 平台不声明） |
| leveldb / rocksdb | 单进程写批 + 进程内互斥 | 真 CAS（单进程语义，多进程共用同一目录不安全——见 options 注释） |
| memory / kv / http | `sync.RWMutex` / 单锁内先查后写 | 真 CAS |
| redis / ledisdb | Lua 脚本原子"比版本+写" | 真 CAS |
| memcache | `Add`（创建）+ `Gets`→`CompareAndSwap`（更新） | 真 CAS（CAS 冲突映射 `ErrVersionMiss`） |
| etcd | Txn `Compare(CreateRevision/ModRevision)` | 真 CAS |
| zookeeper | `Create` 独占 + `Set/Delete` 带 `dataVersion` | 真 CAS |
| cassandra | LWT `IF NOT EXISTS` / `IF version=?` / `DELETE IF version=?` | 真 CAS |
| dynamodb | `ConditionExpression`（`attribute_not_exists` / `Version = :v`） | 真 CAS |
| mongodb | 唯一 `_id` + `findAndModify` 式条件更新，判定用 `MatchedCount` | 真 CAS |
| hbase | `CheckAndMutate`（空串比较） | 真 CAS（条件化声明） |
| berkeleydb | 单进程 bucket 内比较+写 | 真 CAS（条件化声明） |
| s3 / oss / obs | 条件 PUT（`If-None-Match:*` / `If-Match:<ETag>`） | 真 CAS（线性一致的对象存储） |
| **bos** | 创建原子（`x-bce-forbid-overwrite`），**更新非原子**（GET→PUT 无条件） | **不声明 CAS**（正确） |
| 16 个 S3 包装 | 转发内嵌 `*s3_storage.S3Storage` 的 `Capabilities()` | 与 s3 同源（ceph/fastdfs/glusterfs/hdfs/juicefs/kodo/ks3/leofs/minio/moosefs/object-based/qingcloud/riak-s2/us3/uss/zenko） |
| firebase | `UpdateWithVersion` = GET→PUT | **不声明 CAS**（正确） |

### 4.2 AtomicDelete：12 个声明，逐个核对是"单语句条件删除"

`cassandra`（LWT `DELETE IF version=?`）、`dynamodb`（`DeleteItem` + ConditionExpression）、
`etcd`（Txn Delete on ModRevision）、`filesystem`（flock 内 校验+`RemoveAll`）、
`http`/`kv`/`memory`（单锁内校验+删 map）、`ledisdb`（Lua `HDEL`）、`leveldb`/`rocksdb`
（单进程校验+删）、`redis`（Lua `DEL`）、`zookeeper`（`Delete(path, dataVersion)`）—— 全部
满足"检查+删除必须在同一次存储访问内完成"。

**摘除的虚标**：`firebase`（GET→DELETE 两步）、`memcache`（"CAS 写删除标记 + 单独 DEL"
两步，`memcache_storage.go:73` 注释写明理由）。`s3`/`oss`/`obs`/`bos` 从来没有声明（正确）。

### 4.3 Watch：见 §3 A4（52 声明 / 2 原生 / 50 轮询）。`firebase` 不声明。

### 4.4 AtomicBatch：只有 `memory` 声明，`CompareAndSwapBatch` 在**单个 `storageLock` 写临界区**
内先逐 key 校验再统一写入——真原子。其余 52 个不声明，`MultiLock` 会拒绝
（`go-storage-lock/multi_lock.go:49`）。无虚标、无漏标。

### 4.5 ReliableTime：52 个声明，其中 2 个是"条件化"声明

`berkeleydb`/`hbase` 的构造器先声明 `[CAS, Watch]`，再在**注入 `TimeProvider` 后**
`append` `ReliableTime`；不注入时 `GetTime` 直接报错，`ReliableTime` 也不在声明里
——这是唯一正确的"缺服务端时钟"范式，`verify_capabilities.py` 把这类归类为
`conditional`（`by_kind.conditional = 2`）。

只有 `firebase` 不做任何声明（`Capabilities()` 返回空切片），已修（§2.1）。

其余 50 个都在**同一份声明里**给 `ReliableTime`：`redis`/`postgresql`/`sqlserver`/
`mongodb` 是服务端时钟，名字名副其实；`s3`/`oss`/`obs`/`bos`/`cassandra`/`dynamodb`/
`zookeeper`/`ledisdb`/`etcd` 以及秒级的 SQL 家族是**本机时间代偿**（可注入 NTP）。
这类声明不是"撒谎"（契约只要求"可被外部 `TimeProvider` 替代"），但必须在清单里说明
它是条件成立，见 §3 A1。

### 4.6 错误映射（`ErrVersionMiss` / `ErrLockNotFound`）

`go-storage/storage.go:133/159-163/167-175` 的契约：
- `UpdateWithVersion`：版本不匹配**或记录不存在** → `ErrVersionMiss`（可重试）
- `DeleteWithVersion`：版本不匹配 → `ErrVersionMiss`；记录不存在 → `ErrLockNotFound`/`ErrVersionMiss`
- `Get`：记录不存在 → `ErrLockNotFound`；存储故障**原样返回**

逐个核对 `Get`：53 个后端全部正确映射 `ErrLockNotFound`（SQL 基类
`sql_based_storage.go:174-176` 的 `!rs.Next()` 分支、对象存储的 `isNotFoundError`、
内存/map 类后端的 `exists` 判定、etcd/zk/cassandra/dynamodb 的类型化判定）。
`firebase` 此前是唯一例外（§2.1 第 2 点），已修。

`firebase` 的两个条件写原先抛 `ErrLockNotFound`，已修为 `ErrVersionMiss`（§2.1 第 3 点）。

### 4.7 错误分类函数的 `nil` 守卫（本批补）

`isPreconditionError`/`isNotFoundError` 是"把一次存储错误翻译成哨兵错误"的唯一入口。
`s3`/`obs` 两处缺失 `nil` 前置守卫：`minio.ErrorResponse.Error()` 是**值接收者**，
`errors.As(nil, &resp)` 对 nil 接口返回 `true` 并把零值 `ErrorResponse` 赋给 `resp`，
于是 `isNotFoundError(nil)` 判成 `true` —— 一个 nil 错误被翻译成"记录不存在"。

现有调用点都先判 `err != nil` 再进分类函数，所以不是线上 bug；但函数本身必须自洽，
否则任何"包装后再判"的新调用点都会中招。已给 s3/obs 补守卫，`oss`/`bos` 本来就有，
并加 `TestErrorClassifierNilSafe`（s3）与 `TestIsPreconditionErrorTypeFirst` 的 `nil` 用例（obs）。

---

## 五、回归与验证证据（#4）

每个仓单独执行 `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1`
（`GOWORK=off` 强制走已发布依赖，排除工作区联编掩盖问题）。批量脚本与原始日志
`/tmp/t3_batch.log`：

```
53/53  BUILD OK
53/53  VET OK
53/53  TEST rc=0
```

完整逐仓输出（节选，含耗时）：

```
ok  go-access-storage          0.005s    ok  go-filesystem-storage    3.067s
ok  go-berkeleydb-storage      0.038s    ok  go-firebase-storage      0.014s
ok  go-bos-storage            10.521s    ok  go-oss-storage           0.007s
ok  go-cassandra-storage       0.016s    ok  go-obs-storage           5.039s
ok  go-etcd-storage            0.111s    ok  go-redis-storage           …
ok  go-hbase-storage           0.007s    ok  go-s3-storage            5.027s
ok  go-ledisdb-storage         0.004s    ok  go-zookeeper-storage    17.384s
ok  go-leveldb-storage         0.082s    ok  go-memory-storage        0.215s
ok  go-memcache-storage        0.511s    ok  go-sqlite3-storage          …
ok  go-mongodb-storage         0.005s    ok  go-postgresql-storage       …
```

能力校验脚本（validate 命令）：

```
$ python3 -I go-storage-lock/scripts/verify_capabilities.py --workspace . | tail -5
concrete_backends 53   usable_as_lock 49
not_usable ['go-berkeleydb-storage','go-bos-storage','go-firebase-storage','go-hbase-storage']
with_atomic_delete 12  with_atomic_batch ['go-memory-storage']  without_watch ['go-firebase-storage']
```

脚本本身的修复：加了 `strip_go_comments()`，避免把注释里的能力名当成声明
（此前因此误判 `go-bos-storage` 虚标 CAS，而实际它只是注释里解释了为什么**不**声明）。

---

## 六、可复核索引：每个后端的 `Capabilities()` 与时间源

> 行号取自 2026-12-25 本轮修复后的源码（`grep -n "^func (.*) Capabilities()"` 实测，
> 每个都在生成时用 `sed -n "<n>p"` 复核过确实是该函数定义行）。

| 后端 | `Capabilities()` | `GetTime()` |
|------|------------------|-------------|
| access | `access_storage.go:48` | 继承 `SqlBasedStorage`（Access 方言） |
| berkeleydb | `berkeleydb_storage.go:82` | `berkeleydb_storage.go:207`（无注入则报错） |
| bos | `bos_storage.go:67` | `bos_storage.go:247` |
| cassandra | `cassandra_storage.go:62` | `cassandra_storage.go:162` |
| dameng | `dameng_storage.go:53` | 继承基类（达梦方言） |
| db2 | `db2_storage.go:56` | 继承基类（DB2 方言） |
| dynamodb | `dynamodb_storage.go:62` | `dynamodb_storage.go:181` |
| etcd | `etcd_storage.go:67` | `etcd_storage.go:251` |
| filesystem | `file_system_storage.go:82` | `file_system_storage.go:375` |
| firebase | `firebase_storage.go:98` | `firebase_storage.go:299`（返回本机时间，但无 CAS） |
| firebird | `firebird_storage.go:54` | 继承基类（Firebird 方言） |
| hbase | `hbase_storage.go:84` | `hbase_storage.go:231`（无注入则报错） |
| http | `http_storage.go:36` | `http_storage.go:94` |
| kv | `kv_storage.go:37` | `kv_storage.go:97` |
| ledisdb | `ledisdb_storage.go:104` | `ledisdb_storage.go:195` |
| leveldb | `leveldb_storage.go:66` | `leveldb_storage.go:216` |
| mariadb | `mariadb_storage.go:52` | 继承 MySQL 方言 |
| memcache | `memcache_storage.go:79` | `memcache_storage.go:275`（默认 NTP） |
| memory | `memory_storage.go:42` | `memory_storage.go:138` |
| mongodb | `mongodb_storage.go:112` | `mongodb_storage.go:264`（服务端 `hello`） |
| mysql | `mysql_storage.go:60` | 继承 MySQL 方言 |
| obs | `obs_storage.go:97` | `obs_storage.go:296` |
| oceanbase | `oceanbase_storage.go:57` | 继承基类（OceanBase 方言） |
| oracle | `oracle_storage.go:57` | 继承基类（Oracle 方言） |
| oss | `oss_storage.go:68` | `oss_storage.go:246` |
| percona | `percona_storage.go:54` | 继承 MySQL 方言 |
| postgresql | `postgresql_storage.go:65` | `postgresql_storage.go:125`（`CURRENT_TIMESTAMP`） |
| redis | `redis_storage.go:99` | `redis_storage.go:192`（`TIME`） |
| rocksdb | `rocksdb_storage.go:49` | `rocksdb_storage.go:200` |
| s3 | `s3_storage.go:106` | `s3_storage.go:309` |
| snowflake | `snowflake_storage.go:56` | 继承基类（`DATE_PART` 方言） |
| sqlite3 | `sqlite3_storage.go:46` | `sqlite3_storage.go:209`（`STRFTIME`） |
| sqlserver | `sql_server_storage.go:65` | `sql_server_storage.go:224`（`CURRENT_TIMESTAMP`） |
| sybase | `sybase_storage.go:54` | 继承基类（Sybase 方言） |
| teradata | `teradata_storage.go:55` | 继承基类（Teradata 方言） |
| tidb | `tidb_storage.go:42` | 继承 MySQL 方言 |
| zookeeper | `zookeeper_storage.go:67` | `zookeeper_storage.go:279` |
| ceph…zenko（16 个包装） | 除 3 个外均继承 `s3_storage.go:106`；`fastdfs`/`object_based`/`us3` 自写 `Capabilities()` 并委托 `x.S3Storage.Capabilities()`（`fastdfs_storage.go:30`、`object_based_storage.go:30`、`us3_storage.go:34`），另带各自的轮询 `Watch`（:34/:34/:38） | 继承 `s3_storage.go:309` |

---

## 七、交给 T4 / T5 的遗留

| 项 | 归属 | 说明 |
|----|------|------|
| 9 个 locks 封装硬编码 `LocalTimeProvider` | **已完成（T4）** | 改为包级 `SetDefaultTimeProvider` + `*WithStorageOptions` 入口，调用方可注入 NTP 或按实例覆盖；另补 etcd/zookeeper/mongodb/memcache/sqldb 五仓（§3 A1 第 3 点，详见 `REVIEW_FACTORY_AND_LOCKS.md`） |
| Create 冲突错误码不统一（`ErrLockAlreadyExists` vs `ErrVersionMiss`） | **已完成（T4）** | postgresql（`postgresql_storage.go:113`）与 snowflake（`snowflake_storage.go:39`）已把唯一键冲突归一为 `ErrLockAlreadyExists`，与 mysql/oracle/db2 等口径一致；基类 `affected == 0 → ErrLockAlreadyExists` 覆盖 MERGE 写法。对 `Lock()`/`TryLock` 本无互斥影响（核心层两者都当可重试），现语义亦统一 |
| List 迭代器无法携带错误（P2） | T5 | 见 §3 P2；跨 53 后端 + 4 调用方的 API 变更 |
| 工厂 `Shutdown` 是否关掉调用方传入的连接（三向不一致） | T5 | sqldb/方言仓/beego/sqlx/gorp/etcd/zk/mongo/redis/leveldb **会关**；gorm/xorm 是**空实现**（漏释放）。`ShutdownAllFactories` 后不能拿同一个 db/client 复用。详见 `REVIEW_FACTORY_AND_LOCKS.md` §3.2 |
| 23 个封装仓导出句柄入口的 nil 校验 | **已修复（T4）** | 此前 `GetXxxLockFactoryByClient(ctx, nil)` 把 nil 交给 BeanFactory，初始化时 nil 解引用 panic；现已全部入口即返回错误，带 `zz_t4_nil_test.go` / `zz_t4_storage_options_test.go` 回归（删守卫即 FAIL 已手工验证） |
| 8 个封装仓缺 Storage 选项透传入口 | **已修复（T4）** | s3/obs/oss/bos/cassandra/dynamodb/redis/leveldb 此前无法按工厂实例指定 KeyPrefix/Region/TableName 或显式覆盖时间源；现已补 `*WithStorageOptions` |
| Watch 原生/轮询措辞 | **已完成（T4）** | `CURRENT_CAPABILITIES.md` 已改；两处后端注释也已改（`postgresql_storage.go:65`、`mongodb_storage.go:111` 均改为"轮询降级并说明为何不用 LISTEN/NOTIFY / Change Streams"），随 `go-postgresql-storage`/`go-mongodb-storage` v0.1.2 发布 |
| 真实介质语义验证（≥5 后端） | **已完成（T5）** | 2026-12-25 用独立容器（sl-sem：MySQL 8 / PostgreSQL 15 / Redis 7 / etcd 3.5 / MongoDB 7 / ZooKeeper 7.4 / memcached 1.6）+ LevelDB 跑 `go-storage-lock-test` 六套语义用例，**8 个后端 × 34 子用例 = 272 全 PASS**（含每后端四条命令的实测输出已记入证据）；memory/filesystem/sqlite3 由根模块 `TestLocalBackends` 覆盖。未覆盖：S3 族（无 minio 镜像）、Cassandra/DynamoDB/OSS/OBS/BOS/HDFS 系/RocksDB（需 librocksdb）/LedisDB（镜像已下线） |
| `HealthCheckable` 未接线 | **已完成（T5）** | HTTP 服务端 `/health` 已接线（实现接口的后端探测失败回 503，未实现保持 200 + `health_storage=unsupported`）；53 个存储后端仍**未实现**该可选接口，属部署侧按需补（见 `REVIEW_CONTRACTS.md` §四） |
