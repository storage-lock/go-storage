package storage

// 适配层合约用到的哨兵错误。
//
// 历史背景：这些符号原先只存在于 go-storage-lock（ErrVersionMiss / ErrLockNotFound /
// ErrLockAlreadyExists），但 Storage 接口其实是把它们写进了本包的文档里
// （见 storage.go 中 UpdateWithVersion / DeleteWithVersion 的 "Returns: 如果是版本
// 不匹配，则返回错误 ErrVersionMiss"）。更糟的是，53 个后端为了返回这些错误，
// 不得不反向依赖 go-storage-lock —— 适配层和算法层互相依赖，语义边界被彻底打散。
//
// 现在本包成为真正的契约中心：这里定义这三个哨兵错误，上层 go-storage-lock 把同名的
// 变量**别名**到它们（同一个错误对象），因此 errors.Is 在两边等价，已有调用方不受影响。
var (
	// ErrVersionMiss 版本未命中：条件写（CAS）比较的版本与存储中的当前版本不一致。
	//
	// 对上层锁算法的含义是"前提已不成立，可以重试"：可能是别人先改了记录，
	// 也可能是记录已经被删。只有本错误是可重试的 CAS 失败；
	// 其它错误都应视为存储故障，不能当成"锁不存在"去抢占。
	ErrVersionMiss = errString("compare and set miss")

	// ErrLockNotFound 目标记录不存在。
	//
	// 注意区分使用场景：
	//   - Get：记录不存在时返回本错误（而不是空字符串 + nil）。空字符串同时可能表示
	//     "记录存在但内容为空"或"某个后端自己对缺失的映射"，无法表达真实状态；
	//     用哨兵错误才能让"不存在"和"存储故障"泾渭分明。为了兼容早期的实现，
	//     上层对 Get 返回空字符串 + nil 仍按不存在处理，但新实现应返回本错误。
	//   - DeleteWithVersion：记录不存在时返回本错误（硬错误，不可重试的语义）。
	//   - UpdateWithVersion：记录不存在时【不要】返回本错误，应返回 ErrVersionMiss ——
	//     对条件写而言"记录不在了"与"版本不匹配"是同一件事：期望的前提已不成立，
	//     调用方应重试而不是当成故障。
	ErrLockNotFound = errString("lock not found")

	// ErrLockAlreadyExists 记录已经存在，条件创建（唯一约束）失败。
	// 上层把它当作"锁被别人持有"处理，与 ErrVersionMiss 一起归入可重试 / BUSY 语义。
	ErrLockAlreadyExists = errString("lock already exists")

	// ErrEmptyLockInformation 存储里的锁记录内容为空字符串。
	// 空内容无法当作锁信息使用，与"不存在"一样不可信：既不能看作已释放的墓碑
	// （墓碑一定带 JSON 内容），也不能看作持有中。上层应当重新读取或按不存在处理。
	ErrEmptyLockInformation = errString("lock information is empty")
)

// IsVersionMiss 判断错误是否为 CAS 版本未命中（含被包装的情况）。
func IsVersionMiss(err error) bool { return isSentinel(err, ErrVersionMiss) }

// IsLockNotFound 判断错误是否为"记录不存在"（含被包装的情况）。
func IsLockNotFound(err error) bool { return isSentinel(err, ErrLockNotFound) }

// IsLockAlreadyExists 判断错误是否为"记录已存在"（含被包装的情况）。
func IsLockAlreadyExists(err error) bool { return isSentinel(err, ErrLockAlreadyExists) }

func isSentinel(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
