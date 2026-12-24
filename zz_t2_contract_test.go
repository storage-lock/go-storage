package storage

import (
	"context"
	"testing"
	"time"
)

func fmtWrap(err error) error { return wrappedSentinel{err} }

type wrappedSentinel struct{ err error }

func (w wrappedSentinel) Error() string { return "w: " + w.err.Error() }
func (w wrappedSentinel) Unwrap() error { return w.err }

func TestSentinelErrorHelpers(t *testing.T) {
	if !isSentinel(ErrVersionMiss, ErrVersionMiss) ||
		!isSentinel(ErrLockNotFound, ErrLockNotFound) ||
		!isSentinel(ErrLockAlreadyExists, ErrLockAlreadyExists) ||
		!isSentinel(ErrEmptyLockInformation, ErrEmptyLockInformation) {
		t.Fatal("helper must match its own sentinel")
	}
	if isSentinel(ErrVersionMiss, ErrLockNotFound) || isSentinel(ErrLockNotFound, ErrVersionMiss) ||
		isSentinel(ErrLockAlreadyExists, ErrVersionMiss) || isSentinel(ErrEmptyLockInformation, ErrLockNotFound) {
		t.Fatal("sentinels must stay distinct")
	}
	if !isSentinel(fmtWrap(ErrVersionMiss), ErrVersionMiss) {
		t.Fatal("wrapped sentinel must still match")
	}
	if isSentinel(nil, ErrVersionMiss) {
		t.Fatal("nil must not match a sentinel")
	}
}

func TestIsVersionMissAliases(t *testing.T) {
	if !IsVersionMiss(ErrVersionMiss) || IsVersionMiss(ErrLockNotFound) {
		t.Fatal("IsVersionMiss mismatch")
	}
}

// 参数校验：NewPollingLockWatcher 不应把非法间隔直接交给 time.NewTicker 触发 panic。
func TestPollingLockWatcher_NonPositiveIntervalDoesNotPanic(t *testing.T) {
	store := newPollingMockStorage()
	w := NewPollingLockWatcher(store, 0)
	defer w.Close()
	if w.pollPeriod <= 0 {
		t.Fatalf("pollPeriod 应被替换为默认值，实际 %v", w.pollPeriod)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := w.Watch(ctx, "x")
	if err != nil {
		t.Fatal(err)
	}
	// 让它至少跑一轮 ticker，确认没有 panic。
	store.put("x", &LockInformation{LockId: "x", Version: 1})
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
}

func TestPollingLockWatcher_NilStorageReturnsError(t *testing.T) {
	w := NewPollingLockWatcher(nil, time.Millisecond)
	defer w.Close()
	ch, err := w.Watch(context.Background(), "x")
	if err == nil || ch != nil {
		t.Fatal("nil storage 应返回错误而不是启动监听")
	}
}
