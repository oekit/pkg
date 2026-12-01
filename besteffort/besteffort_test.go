package besteffort

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestDo_CompletesBeforeTimeout：到点前完成 → 返回 fn 的 error（无包装）。
func TestDo_CompletesBeforeTimeout(t *testing.T) {
	sentinel := errors.New("boom")
	err := Do(context.Background(), time.Second, "op", func(_ context.Context) error {
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err=%v want sentinel", err)
	}
}

// TestDo_TimeoutAbandons：到点返回 TimeoutError 且 fn 后台继续——弃子语义
// 钉子：fn 完成信号在 Do 返回之后仍会到达。
func TestDo_TimeoutAbandons(t *testing.T) {
	finished := make(chan struct{})
	err := Do(context.Background(), 50*time.Millisecond, "slow-op", func(_ context.Context) error {
		time.Sleep(200 * time.Millisecond)
		close(finished)
		return nil
	})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err=%v want ErrTimeout", err)
	}
	var te *TimeoutError
	if !errors.As(err, &te) || te.Op != "slow-op" {
		t.Fatalf("TimeoutError.Op=%q want slow-op", te)
	}
	// 弃子后 fn 仍继续跑完（goroutine 不可回收的正面表述）
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("弃子后 fn 未继续执行")
	}
}

// TestDo_CallerCancelAbandons：caller 取消同样到点返回（操作照发语义）。
func TestDo_CallerCancelAbandons(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	release := make(chan struct{})
	go func() {
		<-started
		cancel()
	}()
	err := Do(ctx, 5*time.Second, "op", func(_ context.Context) error {
		close(started)
		<-release // 永等：验证 caller 取消先于 timeout 返回
		return nil
	})
	close(release)
	if !errors.Is(err, ErrTimeout) && !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v want Timeout/Canceled", err)
	}
}

// TestDo_PanicContained：fn panic 就地收编为 error（不打死进程）。
func TestDo_PanicContained(t *testing.T) {
	err := Do(context.Background(), time.Second, "panicky", func(_ context.Context) error {
		panic("simulated")
	})
	if err == nil || !contains(err.Error(), "panic") {
		t.Fatalf("err=%v want panic 收编", err)
	}
}

// TestDo_NilCtxTolerated：nil ctx 走 OrBackground 兜底不 panic。
func TestDo_NilCtxTolerated(t *testing.T) {
	var ctx context.Context // nil
	err := Do(ctx, time.Second, "op", func(_ context.Context) error { return nil })
	if err != nil {
		t.Fatalf("err=%v", err)
	}
}

// TestDo_NonPositiveTimeoutPanics：timeout<=0 构造期 fail-fast（仓规）。
func TestDo_NonPositiveTimeoutPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("timeout=0 必须 panic")
		}
	}()
	_ = Do(context.Background(), 0, "op", func(_ context.Context) error { return nil })
}

// TestDo_FnCtxNotCancelledByCaller：fn 收到的 ctx 与 caller 取消解耦
// （WithoutCancel 契约）——caller 取消后 fn 的 ctx.Err() 仍为 nil。
func TestDo_FnCtxNotCancelledByCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	observed := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		err := Do(ctx, time.Second, "op", func(fnCtx context.Context) error {
			close(started)
			select {
			case <-time.After(100 * time.Millisecond):
				observed <- fnCtx.Err()
			case <-fnCtx.Done():
				observed <- fnCtx.Err()
			}
			return nil
		})
		_ = err
	}()
	<-started
	cancel()
	if err := <-observed; err != nil {
		t.Fatalf("fn 的 ctx 不应被 caller 取消殃及: %v", err)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
