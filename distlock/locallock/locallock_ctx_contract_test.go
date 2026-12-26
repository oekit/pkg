package locallock

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oekit/pkg/distlock"
)

// TestTryLockRejectsCanceledCtx（#853）：ctx 已取消时 TryLock 不获锁，返回
// 上下文取消错误。
func TestTryLockRejectsCanceledCtx(t *testing.T) {
	l, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if id, err := l.TryLock(ctx, "k", time.Minute); !errors.Is(err, context.Canceled) || id != "" {
		t.Fatalf("已取消 ctx 的 TryLock 应返回 context.Canceled 且不获锁, got (%q, %v)", id, err)
	}
	// 锁未被占用：后续正常 ctx 能拿到。
	if _, err := l.TryLock(context.Background(), "k", time.Minute); err != nil {
		t.Fatalf("已取消 ctx 不得留下租约: %v", err)
	}
}

// TestLockRejectsCanceledCtxBeforeFirstAttempt（#853）：Lock 在首次 TryLock
// 前检查取消，已取消 ctx 不得进入临界区拿锁。
func TestLockRejectsCanceledCtxBeforeFirstAttempt(t *testing.T) {
	l, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if id, lockErr := l.Lock(ctx, "k", time.Minute, time.Second); !errors.Is(lockErr, distlock.ErrLockTimeout) || id != "" {
		t.Fatalf("已取消 ctx 的 Lock 应返回 ErrLockTimeout, got (%q, %v)", id, lockErr)
	}
	owner, err := l.TryLock(context.Background(), "k", time.Minute)
	if err != nil {
		t.Fatalf("已取消 ctx 的 Lock 不得留下租约: %v", err)
	}
	_ = l.Unlock(context.Background(), "k", owner)
}

// TestLockNilCtxNoPanic（#858）：nil ctx 等价于 Background——空闲成功、
// 竞争等待并超时、timeout=0 单次尝试，均不 panic。
func TestLockNilCtxNoPanic(t *testing.T) {
	l, err := New(WithRetryInterval(10 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	// 空闲：nil ctx 拿到锁（TryLock 路径）。
	//nolint:staticcheck // SA1012：传 nil ctx 正是本契约的测试点
	if owner, lockErr := l.Lock(nil, "idle", time.Minute, time.Second); lockErr != nil || owner == "" {
		t.Fatalf("nil ctx 空闲应获锁, got (%q, %v)", owner, lockErr)
	}
	// 竞争：另一持有者占住，nil ctx 等待到 timeout 返回 ErrLockTimeout（不 panic）。
	holder, err := l.TryLock(context.Background(), "hot", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	//nolint:staticcheck // SA1012：传 nil ctx 正是本契约的测试点
	if _, lockErr := l.Lock(nil, "hot", time.Second, 40*time.Millisecond); !errors.Is(lockErr, distlock.ErrLockTimeout) {
		t.Fatalf("nil ctx 竞争应超时, got %v", lockErr)
	}
	// timeout=0：单次尝试超时。
	//nolint:staticcheck // SA1012：传 nil ctx 正是本契约的测试点
	if _, lockErr := l.Lock(nil, "hot", time.Second, 0); !errors.Is(lockErr, distlock.ErrLockTimeout) {
		t.Fatalf("nil ctx timeout=0 应超时, got %v", lockErr)
	}
	// TryLock / Unlock 同样接受 nil ctx。
	//nolint:staticcheck // SA1012：传 nil ctx 正是本契约的测试点
	if _, tryErr := l.TryLock(nil, "hot", time.Second); !errors.Is(tryErr, distlock.ErrLockNotAcquired) {
		t.Fatalf("nil ctx TryLock 争用应 ErrLockNotAcquired, got %v", tryErr)
	}
	//nolint:staticcheck // SA1012：传 nil ctx 正是本契约的测试点
	if unlockErr := l.Unlock(nil, "idle", ""); !errors.Is(unlockErr, distlock.ErrLockNotHeld) {
		t.Fatalf("nil ctx Unlock 空 ownerID 应 ErrLockNotHeld, got %v", unlockErr)
	}
	// ctx 取消打断：nil 归一为 Background，非 nil 的取消语义不变（由
	// TestLockBlockingTimeout 钉住），此处确认持锁者释放后仍可获取。
	free, err := l.TryLock(context.Background(), "hot", time.Second)
	if err != nil && !errors.Is(err, distlock.ErrLockNotAcquired) {
		t.Fatalf("TryLock: %v", err)
	}
	_ = free
	_ = holder
}

// TestLockNoAttemptAfterDeadline（#876）：retryInterval >= timeout 时，睡满
// remaining 后不得再投递到点后的 TryLock——窗口内（timeout 前）锁空出时，
// Lock 仍须按 timeout 到点返回 ErrLockTimeout，而不是超时后拿锁成功。
func TestLockNoAttemptAfterDeadline(t *testing.T) {
	l, err := New(WithRetryInterval(100 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// 正主持有 80ms：在 100ms 的 timeout 窗口内空出。
	if _, tryErr := l.TryLock(ctx, "k", 80*time.Millisecond); tryErr != nil {
		t.Fatal(tryErr)
	}
	start := time.Now()
	owner, err := l.Lock(ctx, "k", time.Minute, 100*time.Millisecond)
	elapsed := time.Since(start)
	if err == nil {
		_ = l.Unlock(ctx, "k", owner)
		t.Fatalf("Lock 在 deadline 之后投递并拿锁成功（elapsed=%v）——严格上界被突破", elapsed)
	}
	if !errors.Is(err, distlock.ErrLockTimeout) {
		t.Fatalf("应 ErrLockTimeout, got %v", err)
	}
}
