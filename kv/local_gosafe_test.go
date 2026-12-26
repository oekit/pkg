package kv

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// TestLocalSweepPanicDoesNotCrashHost（#857）：注入会 panic 的 WithClock 时，
// 后台清扫 panic 走 gosafe 收编——进程不崩，Close 仍能完成。
func TestLocalSweepPanicDoesNotCrashHost(t *testing.T) {
	var boom atomic.Bool
	ls := NewLocalStore(
		WithSweepInterval(10*time.Millisecond),
		WithClock(func() time.Time {
			if boom.Load() {
				panic("clock panic: 必须被 gosafe 收编")
			}
			return time.Now()
		}),
	)
	boom.Store(true)
	// 等后台清扫至少触发一轮（panic → recover → 退出）。
	time.Sleep(80 * time.Millisecond)
	// 进程仍存活即成立；Close 必须能在有限时间内完成。
	done := make(chan struct{})
	go func() {
		_ = ls.Close(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close 未在 panic 后完成（sweepDone 未关闭）")
	}
}
