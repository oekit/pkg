package gosafe

import (
	"testing"
	"time"
)

// TestGoRuns 正常路径跑完（done 通道同步）。
func TestGoRuns(t *testing.T) {
	t.Parallel()

	done := make(chan struct{})
	Go(func() { close(done) })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("fn 未执行")
	}
}

// TestGoRecovers panic 被收编：若 recover 缺失，panic 会击穿 goroutine
// 击沉整个测试进程（测试二进制崩溃即失败信号），存活即通过。
func TestGoRecovers(t *testing.T) {
	t.Parallel()

	Go(func() { panic("boom: 必须被收编") })
	// 给 goroutine 足够时间跑进 recover 路径；进程仍存活即断言成立。
	time.Sleep(100 * time.Millisecond)
}
