package cache

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// TestCheckerRefreshContextBounded（#860）：Checker 共享刷新跑在
// WithoutCancel + sharedLoadTimeout 上界上——refresh 收到的 ctx 有
// deadline（剩余预算落在 (0, sharedLoadTimeout] 内），且 leader 取消不传播。
func TestCheckerRefreshContextBounded(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var (
		got          context.Context
		hasDeadline  bool
		remaining    time.Duration
		errInRefresh error
	)
	c := NewChecker(func(ctx context.Context) error {
		got = ctx
		var deadline time.Time
		deadline, hasDeadline = ctx.Deadline()
		remaining = time.Until(deadline)
		close(started)
		<-release
		errInRefresh = ctx.Err()
		return nil
	}, time.Minute, 0)

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Check(leaderCtx) }()
	<-started

	if !hasDeadline {
		t.Fatal("共享刷新 ctx 缺 deadline——WithoutCancel 剥掉 deadline 后无上界（#860）")
	}
	if remaining <= 0 || remaining > sharedLoadTimeout {
		t.Fatalf("共享刷新剩余预算 = %v，应在 (0, %v] 内", remaining, sharedLoadTimeout)
	}

	// leader 取消：不得传播到共享刷新 ctx。
	cancelLeader()
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Check: %v", err)
	}
	if got == nil || errInRefresh != nil {
		t.Fatalf("leader 取消传播到了共享刷新 ctx: %v", errInRefresh)
	}
}

// TestCheckerHungRefreshReleasedAtBound（#860）：随 ctx.Done() 退出的挂死
// refresh 到达上界即返回（flight 键释放，后续 Check 可重新刷新），不会永久
// 占住 flight 键。用包内 refreshTimeout 短上界验证（生产缺省 30s）。
func TestCheckerHungRefreshReleasedAtBound(t *testing.T) {
	c := NewChecker(func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}, time.Minute, 0)
	c.refreshTimeout = 30 * time.Millisecond

	done := make(chan error, 1)
	go func() { done <- c.Check(context.Background()) }()
	select {
	case err := <-done:
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("挂死 refresh 应随上界返回 context.DeadlineExceeded，got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("挂死 refresh 未被上界解开——flight 键被永久占用")
	}

	// flight 键已释放：强制缓存未命中后，下一次 Check 触发新的刷新并成功。
	var calls atomic.Int32
	c2 := NewChecker(func(ctx context.Context) error {
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}, time.Minute, 0)
	c2.refreshTimeout = 30 * time.Millisecond
	if err := c2.Check(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("首次挂死刷新应超时，got %v", err)
	}
	c2.mu.Lock()
	c2.validUntil = time.Time{} // 清缓存窗口，迫使再次进入 flight
	c2.mu.Unlock()
	if err := c2.Check(context.Background()); err != nil {
		t.Fatalf("上界释放 flight 键后二次 Check 应触发新刷新成功，got %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("refresh 调用数 = %d, want 2", calls.Load())
	}
}
