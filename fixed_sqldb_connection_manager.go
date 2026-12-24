package storage

import (
	"context"
	"database/sql"
	"sync"
)

// FixedSqlDBConnectionManager 每次创建连接都返回固定的 *sql.DB 实例，用于在其他地方已经创建了一个*sql.DB的时候与其共享连接资源
//
// ⚠️ 所有权：它不拥有这个 *sql.DB。但 Shutdown 会按 ConnectionManager 的统一契约关闭
// 底层连接池 —— 如果你把同一个 *sql.DB 共享给多个 Storage/Factory，第一个 Shutdown
// 就会把它关掉，其余使用方随即失效。共享场景请由创建者负责生命周期，
// 不要让任何一方调用本管理器的 Shutdown。
type FixedSqlDBConnectionManager struct {
	db *sql.DB

	mu       sync.Mutex
	shutdown bool
}

var _ ConnectionManager[*sql.DB] = &FixedSqlDBConnectionManager{}

func NewFixedSqlDBConnectionManager(db *sql.DB) *FixedSqlDBConnectionManager {
	return &FixedSqlDBConnectionManager{
		db: db,
	}
}

const FixedSqlDBConnectionManagerName = "fixed-sql-db-connection-manager"

func (x *FixedSqlDBConnectionManager) Name() string {
	return FixedSqlDBConnectionManagerName
}

// Take 返回固定的 *sql.DB。Shutdown 之后返回 ErrConnectionManagerShutdown，
// 不会交出一个已关闭的池（否则调用方会拿到 "sql: database is closed" 这种难以归因的错误）。
func (x *FixedSqlDBConnectionManager) Take(ctx context.Context) (*sql.DB, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.shutdown {
		return nil, ErrConnectionManagerShutdown
	}
	return x.db, nil
}

func (x *FixedSqlDBConnectionManager) Return(ctx context.Context, db *sql.DB) error {
	return nil
}

func (x *FixedSqlDBConnectionManager) Shutdown(ctx context.Context) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.shutdown = true
	if x.db != nil {
		return x.db.Close()
	}
	return nil
}
