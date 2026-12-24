package storage

import (
	"context"
	"database/sql"
	"sync"
)

// ErrConnectionManagerShutdown 表示连接管理器已经 Shutdown，不再提供连接。
var ErrConnectionManagerShutdown = errString("connection manager has been shut down")

// DsnConnectionManager 从DSN维持数据库连接，用于只有一个DSN的情况下创建连接管理器
type DsnConnectionManager struct {
	driverName string

	// DSN
	// "root:123456@tcp(127.0.0.1:3306)/test?charset=utf8mb4"
	DSN string

	// 初始化好的数据库实例
	db *sql.DB

	// initMu 保护下面的初始化与关闭状态。原实现用 sync.Once，但 Once 一旦执行（哪怕失败）
	// 就不再重试，导致 sql.Open 首次失败后整个 ConnectionManager 永久不可用（漏洞4/liveness）。
	// 改为 mutex + initialized 标志：成功后缓存 db 不再重复 Open；失败不缓存 err，可重试。
	//
	// shutdown 置位后 Take 直接返回 ErrConnectionManagerShutdown，而不是交出一个已经
	// 关闭的 *sql.DB（对已关闭的 db 做查询会得到 "sql: database is closed"，
	// 调用方难以区分"服务正在退出"和"存储真的坏了"）。
	initMu      sync.Mutex
	initialized bool
	shutdown    bool
}

var _ ConnectionManager[*sql.DB] = &DsnConnectionManager{}

func NewDsnConnectionManager(driverName, dsn string) *DsnConnectionManager {
	return &DsnConnectionManager{
		driverName: driverName,
		DSN:        dsn,
	}
}

const DSNConnectionManagerName = "dsn-connection-manager"

func (x *DsnConnectionManager) Name() string {
	return DSNConnectionManagerName
}

// Take 获取到数据库的连接
//
// 漏洞4 修复：原用 sync.Once，sql.Open 首次失败后 err 永久缓存，后续 Take 永远返回同一 err，
// 无法重试（对 DNS 抖动/网络瞬断等临时性故障不友好，liveness 问题，不破互斥性——拿不到 db
// 则 CAS 根本无法发起）。改为 mutex + initialized 标志：成功后缓存 db 不再重复 Open；
// 失败不缓存 err，下次 Take 可重试。
//
// Shutdown 之后 Take 返回 ErrConnectionManagerShutdown，不会交出已关闭的连接。
func (x *DsnConnectionManager) Take(ctx context.Context) (*sql.DB, error) {
	x.initMu.Lock()
	defer x.initMu.Unlock()
	if x.shutdown {
		return nil, ErrConnectionManagerShutdown
	}
	if x.initialized {
		return x.db, nil
	}
	db, err := sql.Open(x.driverName, x.DSN)
	if err != nil {
		// 失败不缓存，下次 Take 可重试
		return nil, err
	}
	x.db = db
	x.initialized = true
	return x.db, nil
}

func (x *DsnConnectionManager) Return(ctx context.Context, db *sql.DB) error {
	// 归还的时候啥也不用做
	return nil
}

// Shutdown 关闭底层连接池，并把管理器标记为已关闭（之后的 Take 会失败）。
// 与 ConnectionManager 的职责边界一致：调用方须确保没有并发的 Lock/Unlock 在途。
func (x *DsnConnectionManager) Shutdown(ctx context.Context) error {
	x.initMu.Lock()
	x.shutdown = true
	db := x.db
	x.initialized = false
	x.db = nil
	x.initMu.Unlock()
	if db != nil {
		return db.Close()
	}
	return nil
}
