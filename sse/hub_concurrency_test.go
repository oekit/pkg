package sse

import (
	"context"
	"sync"
	"testing"
)

// TestHub_UnsubscribeCloseVsEmitSend_NoRaceNoPanic 回归（审计实锤 panic 面）：
// unsubscribe 曾在取 h.mu 之前 close(s.ch)，与持锁 Emit 的 s.ch <- e 并发
// → DATA RACE，时序凑上即 panic: send on closed channel（CI
// TestReplayWindowOrderAndDedup 首跑同源报告）。修复后所有 s.ch 关闭与
// 发送统一在 h.mu 内互斥——本测试并发 cancel + 广播，-race 必须稳定绿。
func TestHub_UnsubscribeCloseVsEmitSend_NoRaceNoPanic(t *testing.T) {
	h := NewHub()
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		_, cancel := h.Subscribe()
		wg.Add(2)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					h.Emit(Event{Data: "x"})
				}
			}
		}()
		go func() {
			defer wg.Done()
			cancel()
		}()
	}
	close(stop)
	wg.Wait()
	if err := h.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
