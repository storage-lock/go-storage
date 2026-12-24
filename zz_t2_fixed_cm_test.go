package storage

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFixedSqlDBConnectionManager_TakeAfterShutdownFails(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.ExpectClose()

	cm := NewFixedSqlDBConnectionManager(db)
	require.NoError(t, cm.Shutdown(context.Background()))

	got, err := cm.Take(context.Background())
	require.ErrorIs(t, err, ErrConnectionManagerShutdown)
	assert.Nil(t, got, "关闭后不能交出一个已关闭的 *sql.DB")
}

func TestFixedSqlDBConnectionManager_ShutdownIdempotent(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	// database/sql 的 (*sql.DB).Close 只关闭一次，重复调用返回 nil。
	mock.ExpectClose()

	cm := NewFixedSqlDBConnectionManager(db)
	require.NoError(t, cm.Shutdown(context.Background()))
	require.NoError(t, cm.Shutdown(context.Background()), "Shutdown 必须可重复调用")
}
