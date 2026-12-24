package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// 缺陷 1：LockInformationFromJsonString 对空字符串返回零值而非错误
// ---------------------------------------------------------------------------

func TestLockInformationFromJsonString_EmptyStringIsError(t *testing.T) {
	info, err := LockInformationFromJsonString("")
	require.ErrorIs(t, err, ErrEmptyLockInformation)
	assert.Nil(t, info, "空内容不能被当成一把有效的锁")

	info, err = LockInformationFromJsonString("null")
	require.NoError(t, err)
	assert.Nil(t, info, "显式 null 表示不存在，仍返回 nil,nil")
}

// ---------------------------------------------------------------------------
// 缺陷 2：ToJsonString 吞掉序列化错误，返回空字符串（会被当成墓碑写进存储）
// ---------------------------------------------------------------------------

func TestToJsonString_FailureIsEmptySoUseE(t *testing.T) {
	// 构造一个 JSON 无法编码的时间值（年份越界）。
	bad := &LockInformation{LockId: "x", LockBeginTime: yearOutOfRange()}
	if got := bad.ToJsonString(); got != "" {
		t.Fatalf("序列化失败时 ToJsonString 必须返回空串，实际 %q", got)
	}
	_, err := bad.ToJsonStringE()
	require.Error(t, err, "ToJsonStringE 必须暴露错误")
}

// ---------------------------------------------------------------------------
// 缺陷 3：SqlRowsIterator 不捕获 rows.Err()，中途出错被当成正常结束
// ---------------------------------------------------------------------------

func TestSqlRowsIterator_RowsErrorSurfacedAsErr(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery("SELECT").WillReturnRows(
		sqlmock.NewRows([]string{"json_string"}).
			AddRow(`{"lock_id":"a","version":1}`).
			AddRow(`{"lock_id":"b","version":2}`).
			RowError(1, errors.New("connection broke mid-scan")),
	)

	rows, err := db.Query("SELECT")
	require.NoError(t, err)
	iter := NewSqlRowsIterator(rows)

	assert.True(t, iter.Next())
	info, verr := iter.ValueE()
	require.NoError(t, verr)
	assert.Equal(t, "a", info.LockId)

	// 第二行触发 rows 级错误：Next 停住，Err() 必须报告它。
	assert.False(t, iter.Next(), "rows 出错后不能继续遍历")
	assert.Error(t, iter.Err(), "中途错误不能当成正常结束")
}

func TestSqlRowsIterator_BadRowReportedByValueEAndNextContinues(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery("SELECT").WillReturnRows(
		sqlmock.NewRows([]string{"json_string"}).
			AddRow("not-json").
			AddRow(`{"lock_id":"good","version":1}`),
	)

	rows, err := db.Query("SELECT")
	require.NoError(t, err)
	iter := NewSqlRowsIterator(rows)

	// 第一行坏：Next 仍然 true（游标到了这一行），ValueE 报错。
	assert.True(t, iter.Next())
	_, rowErr := iter.ValueE()
	require.Error(t, rowErr)
	assert.Error(t, iter.Err())

	// 第二行好：可以继续拿到的值。
	assert.True(t, iter.Next())
	good, verr := iter.ValueE()
	require.NoError(t, verr)
	assert.Equal(t, "good", good.LockId)

	assert.False(t, iter.Next())
}

func TestSqlRowsIterator_ClosedOnExhaustionAndCloseIdempotent(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("SELECT").WillReturnRows(sqlmock.NewRows([]string{"json_string"}).AddRow(`{"lock_id":"a"}`))

	rows, err := db.Query("SELECT")
	require.NoError(t, err)
	iter := NewSqlRowsIterator(rows)

	assert.True(t, iter.Next())
	assert.False(t, iter.Next())
	require.NoError(t, iter.Close())
	require.NoError(t, iter.Close(), "重复 Close 必须安全")
}

// ---------------------------------------------------------------------------
// 缺陷 4：DsnConnectionManager.Shutdown 后 Take 仍返回已关闭的 *sql.DB
// ---------------------------------------------------------------------------

func TestDsnConnectionManager_TakeAfterShutdownFails(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.ExpectClose()
	cm := NewDsnConnectionManager("sqlite3", ":memory:")
	cm.initMu.Lock()
	cm.db = db
	cm.initialized = true
	cm.initMu.Unlock()

	require.NoError(t, cm.Shutdown(context.Background()))

	got, takeErr := cm.Take(context.Background())
	require.ErrorIs(t, takeErr, ErrConnectionManagerShutdown)
	assert.Nil(t, got)
}

func TestDsnConnectionManager_ShutdownThenTakeDoesNotResurrect(t *testing.T) {
	cm := NewDsnConnectionManager("nonexistent-driver-xyz", "x")
	require.NoError(t, cm.Shutdown(context.Background()))
	_, err := cm.Take(context.Background())
	require.ErrorIs(t, err, ErrConnectionManagerShutdown, "关闭后不得再尝试 sql.Open")
}
