package playback

import (
	"context"
	"sync"
	"time"

	"litepan/internal/domain"
)

const maximumRangeConcurrency = 8

// acquireTimeout：并发名额被占满时等待的最长时间。
// 一个流（如海报取帧）的并行分片可能占满全部名额，第二个流不应无限等待，
// 否则会拖垮整个拉流（如 FFmpeg 等 30 秒才超时）。超时快速失败让调用方可感知并恢复。
const acquireTimeout = 10 * time.Second

var errRangeLimitTimeout = domain.Errorf(domain.CodeDriverError, "同账号并发拉流名额占满，等待超时")

// accountRangeLimiter 让同一账号的本地代理与 FUSE Range 请求共享驱动声明的并发上限。
type accountRangeLimiter struct {
	mu        sync.Mutex
	accounts  map[int64]chan struct{}
	cooldowns map[int64]time.Time
}

func (l *accountRangeLimiter) coolDown(accountID int64, delay time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cooldowns == nil {
		l.cooldowns = make(map[int64]time.Time)
	}
	until := time.Now().Add(delay)
	if until.After(l.cooldowns[accountID]) {
		l.cooldowns[accountID] = until
	}
}

// waitCoolDown 等待账号冷却结束；没有冷却立即返回，取消上下文时返回取消错误。
func (l *accountRangeLimiter) waitCoolDown(ctx context.Context, accountID int64) error {
	for {
		l.mu.Lock()
		delay := time.Until(l.cooldowns[accountID])
		l.mu.Unlock()
		if delay <= 0 {
			return nil
		}
		if err := waitTransferRetry(ctx, delay); err != nil {
			return err
		}
	}
}

func (l *accountRangeLimiter) acquire(ctx context.Context, accountID int64, limit int) (func(), error) {
	return l.acquireWithTimeout(ctx, accountID, limit, acquireTimeout)
}

// acquireBlocking 用于可持久化的后台传输：名额占满时等待，直到取得名额或任务被取消。
func (l *accountRangeLimiter) acquireBlocking(ctx context.Context, accountID int64, limit int) (func(), error) {
	return l.acquireWithTimeout(ctx, accountID, limit, 0)
}

func (l *accountRangeLimiter) acquireWithTimeout(ctx context.Context, accountID int64, limit int, timeout time.Duration) (func(), error) {
	if accountID <= 0 || limit <= 0 {
		return func() {}, nil
	}
	if limit > maximumRangeConcurrency {
		limit = maximumRangeConcurrency
	}

	l.mu.Lock()
	if l.accounts == nil {
		l.accounts = make(map[int64]chan struct{})
	}
	sem := l.accounts[accountID]
	if sem == nil {
		sem = make(chan struct{}, limit)
		l.accounts[accountID] = sem
	}
	l.mu.Unlock()

	var timeoutCh <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		timeoutCh = timer.C
	}
	select {
	case sem <- struct{}{}:
		return rangeLimitRelease(sem), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timeoutCh:
		return nil, errRangeLimitTimeout
	}
}

func rangeLimitRelease(sem chan struct{}) func() {
	var once sync.Once
	return func() { once.Do(func() { <-sem }) }
}
