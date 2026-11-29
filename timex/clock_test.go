package timex

import (
	"testing"
	"time"
)

// TestSystemClockNowSince SystemClock 与 stdlib 直通：Now/Since 在真实时刻的
// 合理邻域内。
func TestSystemClockNowSince(t *testing.T) {
	var clk Clock = SystemClock{} // 编译期证明 SystemClock 可作 Clock 注入

	before := time.Now()
	now := clk.Now()
	after := time.Now()
	if now.Before(before.Add(-time.Millisecond)) || now.After(after.Add(time.Millisecond)) {
		t.Fatalf("SystemClock.Now 偏离真实时刻：before=%v now=%v after=%v", before, now, after)
	}
	d := clk.Since(now)
	if d < -10*time.Millisecond || d > 100*time.Millisecond {
		t.Fatalf("SystemClock.Since 应近似 0，got %v", d)
	}
}

// TestSystemClockTimer 真实 timer 触发与停止。
func TestSystemClockTimer(t *testing.T) {
	var clk Clock = SystemClock{}

	tm := clk.NewTimer(5 * time.Millisecond)
	select {
	case got := <-tm.C: // C 是字段——与 time.Timer 使用点逐字同形
		if got.Before(beforeOf(clk)) {
			t.Fatalf("信号时刻不应早于注册时刻，got %v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("真实 timer 5ms 内应触发")
	}

	long := clk.NewTimer(time.Hour) // 1h 内不可能到期——Stop 应返回 true（确定性）
	if !long.Stop() {
		t.Fatal("未触发 timer Stop 应返回 true")
	}
	if long.Stop() {
		t.Fatal("Stop 幂等：第二次应返回 false")
	}
}

// TestSystemClockAfter 真实 After 触发。
func TestSystemClockAfter(t *testing.T) {
	var clk Clock = SystemClock{}
	select {
	case <-clk.After(2 * time.Millisecond):
	case <-time.After(2 * time.Second):
		t.Fatal("真实 After 2ms 内应触发")
	}
}

// TestSystemClockTicker 真实 ticker 序列与停止。
func TestSystemClockTicker(t *testing.T) {
	var clk Clock = SystemClock{}

	tk := clk.NewTicker(2 * time.Millisecond)
	defer tk.Stop()

	got := 0
	deadline := time.After(2 * time.Second)
	for got < 3 {
		select {
		case <-tk.C:
			got++
		case <-deadline:
			t.Fatalf("真实 ticker 应连续滴答，仅收到 %d 滴", got)
		}
	}
	tk.Stop()
}

// TestTimerZeroValueInert 零值/nil Timer 惰性安全：不 panic，Stop=false、
// Reset 不武装返回 false。
func TestTimerZeroValueInert(t *testing.T) {
	var zero Timer
	if zero.Stop() {
		t.Fatal("零值 Timer.Stop 应返回 false")
	}
	if zero.Reset(time.Minute) {
		t.Fatal("零值 Timer.Reset 应返回 false")
	}

	var nilTimer *Timer
	if nilTimer.Stop() {
		t.Fatal("nil Timer.Stop 应返回 false")
	}
	if nilTimer.Reset(time.Minute) {
		t.Fatal("nil Timer.Reset 应返回 false")
	}
}

// TestTickerZeroValueInert 零值/nil Ticker 惰性安全。
func TestTickerZeroValueInert(t *testing.T) {
	var zero Ticker
	zero.Stop() // 不 panic 即通过

	var nilTicker *Ticker
	nilTicker.Stop()
}

func beforeOf(clk Clock) time.Time { return clk.Now().Add(-time.Second) }
