package besteffort

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oekit/pkg/contextx"
	pkgerrors "github.com/oekit/pkg/errors"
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
// 钉子：fn 完成信号在 Do 返回之后仍会到达。到点结局同时单义钉死：不是
// 取消类（contextx.IsCancellation 判 false），取消与到点互斥。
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
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v：到点不是取消（取消与到点单义可辨）", err)
	}
	if contextx.IsCancellation(err) {
		t.Fatalf("err=%v：*TimeoutError 不得判为取消类（「取消不是失败」裁决的锚点）", err)
	}
	// 弃子后 fn 仍继续跑完（goroutine 不可回收的正面表述）
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("弃子后 fn 未继续执行")
	}
}

// TestDo_CallerCancelAbandons：caller 取消 → 返回 ctx.Err()（契约结局 3）。
// 单义钉死：取消路径 errors.Is(context.Canceled) 判真且**不**判 ErrTimeout
// ——「取消不是失败」是矩阵裁决（contextx.IsCancellation 判真，调用方据此
// 静默收场），与到点的 *TimeoutError（判 false）不可互换；旧实现两个分支
// 同体返回 *TimeoutError，取消被误标成可重试超时，本测试防止回归。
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
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v want context.Canceled（契约：取消路径返回 ctx.Err()）", err)
	}
	if errors.Is(err, ErrTimeout) {
		t.Fatalf("err=%v：取消路径不得判为 ErrTimeout（取消与到点单义可辨）", err)
	}
	if !contextx.IsCancellation(err) {
		t.Fatalf("err=%v：取消类错误 IsCancellation 应判真（矩阵裁决锚点）", err)
	}
}

// TestDo_CallerDeadlineExpires：caller ctx 的 deadline 先于弃子限时到期 →
// 返回 context.DeadlineExceeded（契约「取消/到期」的另一半），不是
// ErrTimeout；IsCancellation 判真（context.DeadlineExceeded 属取消类）。
func TestDo_CallerDeadlineExpires(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := Do(ctx, 5*time.Second, "op", func(_ context.Context) error {
		<-make(chan struct{}) // 永等：deadline 先到，fn 弃子后台悬挂（测试进程回收）
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v want context.DeadlineExceeded（契约：到期路径返回 ctx.Err()）", err)
	}
	if errors.Is(err, ErrTimeout) {
		t.Fatalf("err=%v：到期路径不得判为 ErrTimeout", err)
	}
	if !contextx.IsCancellation(err) {
		t.Fatalf("err=%v：到期类错误 IsCancellation 应判真", err)
	}
}

// TestDo_ResultPreferredOverTimeout：fn 的结果先于到点落位 → 返回真实结果
// 而非 TimeoutError（结果已就位时到点是虚构的失败）。
func TestDo_ResultPreferredOverTimeout(t *testing.T) {
	result := errors.New("real-result")
	started := make(chan struct{})
	release := make(chan struct{})
	go func() {
		<-started
		close(release) // fn 即刻返回：结果 ~0ms 落位（缓冲 1 不阻塞），timer 200ms 才到点
	}()
	err := Do(context.Background(), 200*time.Millisecond, "op", func(_ context.Context) error {
		close(started)
		<-release
		return result
	})
	if !errors.Is(err, result) {
		t.Fatalf("err=%v：结果先于到点就绪应返回真实结果", err)
	}
	if errors.Is(err, ErrTimeout) {
		t.Fatalf("err=%v：真实结果不得被到点顶掉", err)
	}
}

// TestDo_ResultPreferredOverCancel：fn 的结果先于 caller 取消落位 → 返回
// 真实结果而非 ctx.Err()（async.Handle.Wait 同款裁决：结果已就位时取消
// 没有意义）。
func TestDo_ResultPreferredOverCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := errors.New("real-result")
	started := make(chan struct{})
	release := make(chan struct{})
	go func() {
		<-started
		close(release)                     // 结果落位（缓冲 1 不阻塞）
		time.Sleep(200 * time.Millisecond) // 裕量：结果先于取消就绪
		cancel()
	}()
	err := Do(ctx, time.Minute, "op", func(_ context.Context) error {
		close(started)
		<-release
		return result
	})
	if !errors.Is(err, result) {
		t.Fatalf("err=%v：结果先于取消就绪应返回真实结果", err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Fatalf("err=%v：真实结果不得被取消/到点顶掉", err)
	}
}

// TestPreferResult_ResultWinsWhenReady：补看命中已落位的结果 → 返回结果
// 而非 fallback。「结果与取消/到点同刻就绪时偏向结果」的单测锚点——
// select 语义保证确定：有通信可进行时只在可进行的通信间择一，default
// 仅在无通信可进行时兜底，结果在位必命中、不靠运气。
func TestPreferResult_ResultWinsWhenReady(t *testing.T) {
	sentinel := errors.New("real-result")
	done := make(chan outcome, 1)
	done <- outcome{err: sentinel}
	if err := preferResult(done, func() error { return context.Canceled }); !errors.Is(err, sentinel) {
		t.Fatalf("err=%v：结果已就位必须偏向结果", err)
	}
}

// TestPreferResult_FallsBackWhenEmpty：结果未落位 → 非阻塞落回 fallback
// （取消/到点分支的原结局，不悬挂）。
func TestPreferResult_FallsBackWhenEmpty(t *testing.T) {
	done := make(chan outcome, 1)
	if err := preferResult(done, func() error { return context.Canceled }); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v：结果未就绪应落回 fallback", err)
	}
}

// TestDo_PanicContained：fn panic 就地收编为 error（不打死进程）；panic 值
// 是 error 时身份不丢（errors.Recovered 单源 #381）：errors.Is 直达原始
// 错误、errors.As 链上可取 *PanicError（栈与类型信息恒在场）。
func TestDo_PanicContained(t *testing.T) {
	sentinel := errors.New("boom-from-panic")
	err := Do(context.Background(), time.Second, "panicky", func(_ context.Context) error {
		panic(sentinel)
	})
	var perr *pkgerrors.PanicError
	if !errors.As(err, &perr) {
		t.Fatalf("err=%v：收编链上应有 *pkgerrors.PanicError", err)
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("err=%v：panic 值的 error 身份经收编链必须可判定", err)
	}
	if len(perr.Stack) == 0 {
		t.Fatal("PanicError.Stack 应携带发生时的栈")
	}
	if !contains(err.Error(), "panic") {
		t.Fatalf("err=%v：文本应含 panic 标记", err)
	}
}

// TestDo_PanicContained_NonErrorValue：非 error 的 panic 值（string 等）
// 同样收编为 *PanicError，文本带 panic 值类型信息（无 error 身份可保，
// 原值仍保留在 Value 字段）。
func TestDo_PanicContained_NonErrorValue(t *testing.T) {
	err := Do(context.Background(), time.Second, "panicky", func(_ context.Context) error {
		panic("simulated")
	})
	var perr *pkgerrors.PanicError
	if !errors.As(err, &perr) || perr.Value != "simulated" {
		t.Fatalf("err=%v：收编链上应有 *PanicError 且保留原值", err)
	}
	if !contains(perr.Error(), "string") {
		t.Fatalf("PanicError 文本应带 panic 值类型信息: %v", perr)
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
