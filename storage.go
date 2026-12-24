package storage

import (
	"context"
	"github.com/golang-infrastructure/go-iterator"
)

// Version 表示一个锁的版本号，锁在每次被更改状态，比如每次被持有释放的时候都会增加版本号
type Version uint64

// StorageCapability 表示存储介质支持的能力
type StorageCapability string

const (
	// CapabilityCAS 表示存储介质支持 CAS（Compare-And-Set）操作
	// 这是分布式锁的必要条件之一，要求：
	//   - CreateWithVersion：如果 lockId 已存在则必须失败（唯一约束）
	//   - UpdateWithVersion：如果版本号不匹配则必须失败（条件更新）
	//   - DeleteWithVersion：如果版本号不匹配则必须失败（条件删除）
	// 如果存储不支持此能力，则无法保证锁的互斥性，不能用于生产环境
	//
	// ⚠️⚠️ 关键且极易被误判：CAS 必须是【线性一致（linearizable）】的，而不仅仅是
	// "语法上支持条件写"。也就是说，"检查版本 + 写入"这一步必须是全局串行化的原子操作，
	// 任意时刻对同一个 lockId 的并发 CAS 只能有一个成功，且成功后对所有客户端立即可见。
	//
	// 【最危险的陷阱】很多存储提供的是"副本级/最终一致"的条件写：两个客户端打到不同副本，
	// 各自本地校验版本都通过、都写入成功，之后才异步收敛——此时互斥性已被破坏，而按本文档
	// "版本不匹配则失败"的字面描述去声明 CapabilityCAS 看似合规，实则错误。声明此能力前必须
	// 确认底层是【强一致的条件写】，典型正确配置：
	//   - 关系型数据库（MySQL/PG/...）：单主 + 唯一索引/事务，天然满足
	//   - MongoDB：对 lockId 建唯一索引，写走 primary（majority writeConcern），findAndModify 条件更新
	//   - Cassandra/ScyllaDB：必须用 LWT（INSERT ... IF NOT EXISTS / UPDATE ... IF，SERIAL 一致性），
	//     普通 QUORUM 写【不满足】
	//   - DynamoDB：必须用 ConditionExpression 的条件写（其条件写本身是强一致的），
	//     但普通 GetItem 需强一致读
	//   - Redis：单实例/单主同步满足；Redis Cluster 或异步副本故障切换【不满足】（即 Redlock 争议点）
	//   - S3/OSS 等对象存储：需支持强读写一致 + 条件 PUT（If-Match ETag / If-None-Match），
	//     现代 S3 默认强一致可满足；老式最终一致对象存储【不满足】
	// 判断准则：能否保证"同一 key 的并发条件写全局只成功一个"。不确定就【不要】声明此能力。
	CapabilityCAS StorageCapability = "cas"

	// CapabilityReliableTime 表示存储介质能够提供可靠的时间源
	// 这是分布式锁的必要条件之一，要求：
	//   - GetTime 返回的时间必须单调递增（不能出现时钟回拨）
	//   - 不同节点的时钟偏差必须远小于锁的 LeaseExpireAfter
	// 如果存储不支持此能力，则在时钟漂移较大的场景下可能破坏锁的互斥性
	// ⚠️ 注意：此能力可由"外部注入的 TimeProvider"替代满足，而非必须由 Storage 自身提供。
	// 例如对象存储（S3/OSS）、纯 HTTP 存储没有服务端时钟，无法自身满足此能力，
	// 但可通过在创建锁时注入外部 NTP 时间源（go-ntp-time-provider）来满足必要条件。
	// 详见 NewStorageLockWithOptions 的能力校验逻辑。
	CapabilityReliableTime StorageCapability = "reliable-time"

	// CapabilityAtomicDelete 表示存储介质支持原子的"条件删除"（DeleteWithVersion）
	// 这是一个"增强能力"而非"硬性必要条件"：
	//   - 支持此能力时，释放锁走 DeleteWithVersion 真正删除记录，语义最清晰
	//   - 不支持此能力时（如对象存储只有"条件 PUT" If-Match ETag，没有"条件 DELETE"），
	//     释放锁会降级为用 UpdateWithVersion 写入一个"墓碑"标记（LockCount=0、已释放），
	//     下次获取锁时走 lockExists → lockReleased 分支识别并抢占，互斥性依然由 CAS 保证
	// 因此，不支持此能力的存储介质仍可接入分布式锁，只是释放路径不同。
	// 真正不可降级的是 CapabilityCAS——墓碑写入本身就是一次 UpdateWithVersion 的原子 CAS。
	CapabilityAtomicDelete StorageCapability = "atomic-delete"

	// CapabilityWatch 表示存储介质支持锁状态变更的监听/通知能力。
	// 这不是锁互斥性的必要条件；不实现时上层可降级为轮询检测。
	CapabilityWatch StorageCapability = "watch"

	// CapabilityAtomicBatch 表示存储能把多个 key 的条件写放进同一次线性一致提交。
	// 全部条件成立才一起生效，任一条件不成立则一个 key 都不改。
	// 这是跨 key 全有全无锁的必要条件。单 key CAS 再顺序组合只能给出 best-effort，
	// 不能靠声明本能力蒙混过去。不实现时，多锁获取必须拒绝，而不是假装原子。
	CapabilityAtomicBatch StorageCapability = "atomic-batch"
)

// Storage 表示一个存储介质的实现，要实现四个增删改查的方法和一个初始化的方法，以及能够提供Storage的日期，
// 因为在分布式系统中日期很重要，必须保证参与分布式运算的各个节点使用相同的时间
//
// # 必要条件
//
// 要正确实现分布式锁，Storage 实现必须满足以下两个必要条件：
//
// 1. CAS（Compare-And-Set）原子性
//
// 所有写操作（CreateWithVersion、UpdateWithVersion、DeleteWithVersion）必须是原子的：
//   - 检查条件（版本号/唯一性）和执行操作必须在同一次存储访问中完成
//   - 不允许"先读取检查再操作"的 Check-Then-Act 模式，因为两步之间存在竞态条件
//   - 底层介质本身没有条件写（如只有无条件 PUT 的旧对象存储、纯追加日志）时才不能声明此能力；
//     文件系统（rename/O_EXCL/CAS 系统调用）、支持条件 PUT 的对象存储、单主 SQL、单实例 Redis、
//     支持 LWT 的 Cassandra 等都可以满足，关键是"同一 key 的并发条件写全局只成功一个"。
//
// 2. 可靠的时间源
//
// 时间必须满足：
//   - 单调递增：不能出现时钟回拨，否则可能导致未过期的锁被判为过期
//   - 节点间一致：所有参与分布式锁的节点看到的时间偏差应远小于 LeaseExpireAfter
//   - 推荐：使用存储服务器自身的时间（单实例数据库），或 NTP 同步良好的时间源
//
// 时间源不必由 Storage 自身提供。若 Storage 没有服务端时钟（对象存储、HTTP 存储），
// 可在创建锁时通过 options.TimeProvider 注入外部时间源（如 go-ntp-time-provider）。
// 只要"Storage 声明 CapabilityReliableTime"与"外部注入了 TimeProvider"满足其一即可。
//
// # 不满足必要条件的后果
//
// | 条件不满足 | 后果 |
// |-----------|------|
// | 不支持 CAS | 互斥性被破坏：多个节点可能同时持有同一把锁 |
// | 时间源不可靠（时钟回拨） | 互斥性被破坏：锁可能被提前释放，多个节点同时抢占 |
// | 时间源不可靠（时钟漂移） | 活性受影响：锁可能延迟释放，但互斥性不受影响 |
// | 不支持 CapabilityAtomicDelete | 无后果，仅释放路径降级为写墓碑标记，互斥性不受影响 |
type Storage interface {

	// GetName Storage的名称，用于区分不同的Storage的实现
	// Returns:
	//     string: Storage的名字，应该返回一个有辨识度并且简单易懂的名字，名字不能为空，否则认为是不合法的Storage实现
	GetName() string

	// Capabilities 声明此存储介质支持的能力
	// 存储实现必须返回自己支持的能力列表，至少应该包含 CapabilityCAS 和 CapabilityReliableTime
	// 如果缺少必要能力，上层代码应该给出警告或拒绝使用
	// Returns:
	//     []StorageCapability: 支持的能力列表
	Capabilities() []StorageCapability

	// Init 初始化操作，比如创建存储锁的表，需要支持多次调用，每次创建Storage的时候会调用此方法初始化
	// Params:
	//     ctx:
	// Returns:
	//    error: 初始化发生错误时返回对应的错误
	Init(ctx context.Context) error

	// UpdateWithVersion 如果存储的是指定版本的话，则将其更新
	// ⚠️ 必要条件：此操作必须是原子的 CAS 操作，检查版本号和更新必须在同一次存储访问中完成
	// 不允许先 Get 再 Update 的 Check-Then-Act 模式
	// 记录不存在时返回 ErrVersionMiss（不是 ErrLockNotFound）：对条件写而言
	// "记录不在了"与"版本不匹配"是同一件事——期望的前提已不成立，调用方应重试。
	// Params:
	//     lockId 表示锁的ID
	//     exceptedVersion 仅当存储中的当前版本是这个时才进行更新
	//     newVersion 更新为的新版本号（由调用方用 storage 时间源推进，必须递增）
	//     lockInformation 更新后的完整锁信息，需与 newVersion 一致
	// Returns:
	//    error: 如果是版本不匹配（含记录不存在），则返回错误 ErrVersionMiss，如果是其它类型的错误，依据情况自行返回
	UpdateWithVersion(ctx context.Context, lockId string, exceptedVersion, newVersion Version, lockInformation *LockInformation) error

	// CreateWithVersion 尝试将锁的信息插入到存储介质中，返回是否插入成功，底层存储的时候应该将锁的ID作为唯一ID，不能重复存储
	// 也就是说这个方法仅在锁不存在的时候才能执行成功，其它情况应该插入失败返回对应的错误
	// ⚠️ 必要条件：lockId 的唯一性检查必须是原子的，不能先查询是否存在再插入
	// 记录已存在时返回 ErrLockAlreadyExists；其它故障原样返回。
	// version 必须大于 0：版本 0 是"不存在"的哨兵值（见 CASOp），
	// 存下一个版本为 0 的记录会让 Get 与上层误以为"记录不存在"。
	// Params:
	//     ctx:
	//     lockId:
	//     version: 新记录的初始版本号，必须大于 0
	//     lockInformation:
	// Returns:
	//     error: 已存在时 ErrLockAlreadyExists
	CreateWithVersion(ctx context.Context, lockId string, version Version, lockInformation *LockInformation) error

	// DeleteWithVersion 如果锁的当前版本是期望的版本，则将其删除
	// ⚠️ 必要条件：此操作必须是原子的 CAS 操作，检查版本号和删除必须在同一次存储访问中完成
	// 如果是版本不匹配，则返回错误 ErrVersionMiss，如果是其它类型的错误，依据情况自行返回
	//
	DeleteWithVersion(ctx context.Context, lockId string, exceptedVersion Version, lockInformation *LockInformation) error

	// Get 获取锁之前存储的值。正常返回时是 LockInformation 的 JSON 字符串。
	//
	// 记录不存在时必须返回 ErrLockNotFound —— 不要返回 ("", nil)。
	// 空字符串无法区分"不存在""存在但内容为空""后端映射错误"三种情况，上层会把
	// 不存在的记录当成"已释放的空壳"或直接对 nil 解引用。历史上这条注释写的是
	// "没有的话则返回空字符串"，与实际实现不符（53 个后端里没有一个是这样做的）。
	// 上层为兼容旧实现，仍把 ("", nil) 当作不存在处理，但这只是过渡，不是契约。
	//
	// 存储故障（网络、权限、服务端错误）必须原样返回，绝不能翻译成 ErrLockNotFound ——
	// 上层会把"不存在"当成可以抢占，把故障当成不存在就会破坏互斥。远程代理层
	// （go-remote-storage）的错误映射有专门的回归测试守着这一点。
	// Params:
	//     ctx: 用来做超时控制之类的
	//     lockId: 要查询的锁的ID
	// Returns:
	//    string: LockInformation 的 JSON 字符串
	//    error: 不存在时 ErrLockNotFound；其它故障原样返回
	Get(ctx context.Context, lockId string) (string, error)

	// TimeProvider 分布式锁的话时间必须使用统一的时间，这个时间推荐是以Storage的时间为准，Storage要能够提供时间查询的功能
	// 这是因为分布式锁的算法需要根据时间来协调推进，而当时间不准确的时候算法可能会失效从而导致锁失效
	// ⚠️ 必要条件：返回的时间必须单调递增，不能出现时钟回拨
	// Params:
	//     ctx: 用来做超时控制之类的
	// Returns:
	//     time.Time: 返回Storage的当前时间
	//     error: 获取时间失败时则返回对应的错误
	TimeProvider

	// Close 关闭此存储介质，一般在系统退出释放资源的时候调用一下
	// Params:
	//     ctx: 用来做超时控制之类的
	// Returns:
	//     error: 如果关闭失败，则返回对应的错误
	Close(ctx context.Context) error

	// List 列出当前的Storage所持有的所有的锁的信息，因为数量可能会比较多，所以这里使用了一个迭代器模式
	// 虽然实际上可能用channel会更Golang一些，但是迭代器会比较易于实现并能够绑定一些内置的方法便于操作
	//
	// 实现指引（早期 SQL 实现踩过的坑，现在已经修好，但新实现仍要注意）：
	//   - rows 中途出错（连接断开、扫描失败）必须通过 Err()/ValueE() 暴露出来，
	//     不能被当成"正常遍历结束"而静默丢记录 —— 清理（Sweep）与查询都依赖 List
	//     的完整性。
	//   - 单条记录反序列化失败不应中断整轮列出，跳过该条并继续，同时把错误记在
	//     迭代器的 Err() 里。
	//   - 遍历完（或提前关闭）必须释放底层资源（rows、游标）。
	// Params:
	//     ctx: 用来做超时控制之类的
	// Returns:
	//     iterator.Iterator[*LockInformation]: 迭代器用来承载当前所有的锁
	//     error: 如果列出失败，则返回对应类型的错误
	List(ctx context.Context) (iterator.Iterator[*LockInformation], error)
}

// CASOp 是一次批次条件写里的单个 key。
// ExpectedVersion 为 0 表示该 key 必须尚不存在；非 0 表示当前版本必须正好等于它。
type CASOp struct {
	LockID          string
	ExpectedVersion Version
	NewVersion      Version
	Information     *LockInformation
}

// AtomicBatchStorage 能把多个 key 的条件写放进同一次线性一致提交。
// 全部条件成立才一起生效；任一条件不成立则一个 key 都不改。
// 只有同时声明 CapabilityAtomicBatch 的实现才能被上层当成跨 key 原子锁的后端。
// 不实现本接口的存储仍然是合法的单 key 锁后端。
//
// CompareAndSwapBatch 的约定：
//   - 任一 op 的前提不成立：返回 ErrVersionMiss（期望版本未命中）或
//     ErrLockAlreadyExists（期望不存在但已存在），且一个 key 都没有被写。
//   - 参数本身非法（空 LockID、Information 为 nil、NewVersion 为 0、重复 LockID）：
//     返回参数错误，同样一个 key 都不写。NewVersion 为 0 非法是硬约束 ——
//     版本 0 是"不存在"哨兵，写进去会让后续 Get 误判。
//   - 空 ops：为空操作，返回 nil。
//   - 存储故障：原样返回。
type AtomicBatchStorage interface {
	Storage
	CompareAndSwapBatch(ctx context.Context, ops []CASOp) error
}
