package storage

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// PollingLockWatcher 对不支持原生 Watch 的存储提供轮询降级。
//
// 语义边界（消费方必须知道）：
//   - 轮询期间 Get 失败、记录消失、记录内容损坏时，本轮不会推送任何东西。
//     这是有意为之：轮询降级只负责"观察变化"，不能把存储故障变成
//     "锁已被释放"的假信号，否则会凭空唤醒等待者去抢占。故障恢复后的第一轮
//     只要版本变了就会正常推送，所以消费者不需要自己重试。
//   - 轮询间隔是锁变化通知的最大延迟。调用方要求更低延迟时应选支持原生 Watch
//     的存储，而不是把间隔调到很小（每把小锁一把轮询器，间隔过小会变成忙轮询）。
type PollingLockWatcher struct {
	storage    Storage
	pollPeriod time.Duration
	closeOnce  sync.Once
	closed     chan struct{}
}

// DefaultPollingInterval 是未指定（或指定为非正数）轮询间隔时的默认值。
const DefaultPollingInterval = 500 * time.Millisecond

// NewPollingLockWatcher 创建一个轮询 watcher。
// pollPeriod 必须为正；<=0 时取 DefaultPollingInterval，而不是交给
// time.NewTicker 触发 panic（那会直接终止整个进程，而不仅仅是一个监听失败）。
func NewPollingLockWatcher(storage Storage, pollPeriod time.Duration) *PollingLockWatcher {
	if pollPeriod <= 0 {
		pollPeriod = DefaultPollingInterval
	}
	return &PollingLockWatcher{
		storage:    storage,
		pollPeriod: pollPeriod,
		closed:     make(chan struct{}),
	}
}

// Watch 监听指定锁的状态变化。
func (x *PollingLockWatcher) Watch(ctx context.Context, lockId string) (<-chan *LockInformation, error) {
	if x.storage == nil {
		return nil, fmt.Errorf("storage is nil")
	}
	if lockId == "" {
		return nil, fmt.Errorf("lockId is empty")
	}

	out := make(chan *LockInformation)
	go func() {
		defer close(out)
		ticker := time.NewTicker(x.pollPeriod)
		defer ticker.Stop()

		var lastVersion Version
		for {
			select {
			case <-ctx.Done():
				return
			case <-x.closed:
				return
			case <-ticker.C:
			}

			jsonStr, err := x.storage.Get(ctx, lockId)
			if err != nil || jsonStr == "" {
				continue
			}
			info, err := LockInformationFromJsonString(jsonStr)
			if err != nil || info == nil {
				continue
			}
			if info.Version == lastVersion {
				continue
			}
			lastVersion = info.Version
			select {
			case <-ctx.Done():
				return
			case <-x.closed:
				return
			case out <- info:
			}
		}
	}()

	return out, nil
}

// Close 关闭监听器并释放底层资源。
func (x *PollingLockWatcher) Close() error {
	x.closeOnce.Do(func() {
		close(x.closed)
	})
	return nil
}
