package clocktest

import (
	"sync"
	"testing"
	"time"

	"github.com/oekit/pkg/timex"
)

// TestFakeClockImplementsClock 形状护栏：FakeClock 必须可注入任何 timex.Clock
// 形参（包级 var _ 已有编译期断言，这里给测试内可见的显式证据）。
func TestFakeClockImplementsClock(t *testing.T) {
	var clk timex.Clock = NewFakeClock(TestEpoch())
	_ = clk
}

// TestAdvanceWakesTimerWaiter Advance 唤醒等待者（主路径）：goroutine 注册
// timer → BlockUntil 确定性栅栏（sync.Cond，零 sleep）→ Advance → 通道内已有
// 值，接收零等待。
func TestAdvanceWakesTimerWaiter(t *testing.T) {
	clk := NewFakeClock(TestEpoch())
	want := TestEpoch().Add(time.Minute)

	ch := make(chan time.Time, 1)
	go func() {
		tm := clk.NewTimer(time.Minute)
		ch <- <-tm.C
	}()

	clk.BlockUntil(1) // goroutine 已注册等待者（否则这里一直阻塞——确定性栅栏）
	clk.Advance(time.Minute)

	if got := <-ch; !got.Equal(want) {
		t.Fatalf("timer 应收到到期假时刻 %v，got %v", want, got)
	}
}

// TestAdvanceWakesAfterWaiter After 形态同样被 Advance 唤醒（After = NewTimer 的
// 通道视图）。
func TestAdvanceWakesAfterWaiter(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	ch := make(chan time.Time, 1)
	go func() { ch <- <-clk.After(time.Hour) }()

	clk.BlockUntil(1)
	clk.Advance(time.Hour)

	if got := <-ch; !got.Equal(TestEpoch().Add(time.Hour)) {
		t.Fatalf("After 收到 %v，want %v", got, TestEpoch().Add(time.Hour))
	}
}

// TestBlockUntilGatesMultipleWaiters 多等待者栅栏：BlockUntil(2) 等「两个等待者
// 都已注册」再统一推进——goroutine 注册时序不再靠 sleep 赌。
func TestBlockUntilGatesMultipleWaiters(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	const n = 2
	ch := make(chan time.Time, n)
	for i := 0; i < n; i++ {
		go func() {
			tm := clk.NewTimer(30 * time.Second)
			ch <- <-tm.C
		}()
	}

	clk.BlockUntil(n)
	clk.AdvanceAll()

	for i := 0; i < n; i++ {
		if got := <-ch; !got.Equal(TestEpoch().Add(30 * time.Second)) {
			t.Fatalf("等待者 %d 收到 %v，want %v", i, got, TestEpoch().Add(30*time.Second))
		}
	}
}

// TestNonPositiveTimerFiresImmediately d <= 0 的 timer 立即就绪（stdlib 同口径），
// 且不占等待集（BlockUntil(0) 即返回）。
func TestNonPositiveTimerFiresImmediately(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	tm := clk.NewTimer(0)
	select {
	case got := <-tm.C:
		if !got.Equal(TestEpoch()) {
			t.Fatalf("d=0 立即就绪，want %v got %v", TestEpoch(), got)
		}
	default:
		t.Fatal("d=0 的 timer 应立即就绪")
	}
	if tm.Stop() {
		t.Fatal("已触发的 timer Stop 应返回 false")
	}

	select {
	case got := <-clk.After(-time.Second):
		if !got.Equal(TestEpoch().Add(-time.Second)) {
			t.Fatalf("d<0 立即就绪且值为 deadline，got %v", got)
		}
	default:
		t.Fatal("d<0 的 After 应立即就绪")
	}
}

// TestTickerGridSequence Ticker 滴答序列：逐步 Advance，网格值与起点对齐、
// 与 Advance 步长无关（start+1s, +2s, +3s 依次）。
func TestTickerGridSequence(t *testing.T) {
	clk := NewFakeClock(TestEpoch())
	tk := clk.NewTicker(time.Second)
	defer tk.Stop()

	for i := 1; i <= 3; i++ {
		clk.Advance(time.Second)
		want := TestEpoch().Add(time.Duration(i) * time.Second)
		select {
		case got := <-tk.C:
			if !got.Equal(want) {
				t.Fatalf("第 %d 滴 want %v got %v", i, want, got)
			}
		default:
			t.Fatalf("第 %d 次推进后应恰有一滴（已入缓冲）", i)
		}
	}
}

// TestTickerSlowReceiverDrops 慢接收丢点（stdlib 口径）：一次 Advance 跨多个
// 网格点只投最早未送达的一个，积压不补投；序列继续按网格相位推进。
func TestTickerSlowReceiverDrops(t *testing.T) {
	clk := NewFakeClock(TestEpoch())
	tk := clk.NewTicker(time.Second)

	clk.Advance(10 * time.Second) // 跨 10 个网格点，未接收
	select {
	case got := <-tk.C:
		if !got.Equal(TestEpoch().Add(time.Second)) {
			t.Fatalf("慢接收应收到最早网格点 start+1s，got %v", got)
		}
	default:
		t.Fatal("跨网格 Advance 后应恰有一滴可收")
	}
	if pending(t, tk.C) {
		t.Fatal("丢点口径：缓冲内不应有第二滴")
	}

	// 积压不补投：下一滴直接对齐到当前时刻之后的下一个网格（start+11s）。
	clk.Advance(time.Second)
	if got := <-tk.C; !got.Equal(TestEpoch().Add(11 * time.Second)) {
		t.Fatalf("丢点后序列应对齐网格 start+11s，got %v", got)
	}

	tk.Stop()
	clk.Advance(time.Hour)
	if pending(t, tk.C) {
		t.Fatal("已 Stop 的 ticker 不应再发滴答")
	}
}

// TestTimerStopNoLeak Stop 后零泄漏：C 永不再发信号（推进越过 deadline 也不发），
// Stop 幂等（第二次 false），等待集成员数归零（BlockUntil(0) 即返回）。
func TestTimerStopNoLeak(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	tm := clk.NewTimer(time.Hour)
	if !tm.Stop() {
		t.Fatal("活跃 timer 首次 Stop 应返回 true")
	}
	clk.Advance(2 * time.Hour)
	if pending(t, tm.C) {
		t.Fatal("已 Stop 的 timer 推进越过 deadline 也不应发信号")
	}
	if tm.Stop() {
		t.Fatal("Stop 幂等：第二次应返回 false")
	}

	// 等待集已空：BlockUntil(0) 不阻塞（用 goroutine + 短真实超时兜底证明）。
	done := make(chan struct{})
	go func() {
		clk.BlockUntil(0)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("BlockUntil(0) 应立即返回（等待者已零泄漏摘除）")
	}
}

// TestTickerStopNoLeak Ticker Stop 后零泄漏：推进不再产生滴答，重复 Stop 安全。
func TestTickerStopNoLeak(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	tk := clk.NewTicker(time.Second)
	tk.Stop()
	tk.Stop() // 幂等
	clk.Advance(time.Hour)
	if pending(t, tk.C) {
		t.Fatal("已 Stop 的 ticker 不应再发滴答")
	}
}

// TestTimerReset Reset 语义（对齐 time.Timer.Reset 的返回口径）：活跃 timer
// Reset 返回 true 并重武装；已停 timer Reset 返回 false 但仍重武装；d=0 立即
// 触发。
func TestTimerReset(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	// 活跃：Reset 返回 true，原 deadline 失效、新 deadline 生效。
	tm := clk.NewTimer(time.Hour)
	if !tm.Reset(30 * time.Minute) {
		t.Fatal("活跃 timer Reset 应返回 true")
	}
	clk.Advance(time.Hour - time.Minute) // 越过新 deadline 30m、未到原 1h
	select {
	case got := <-tm.C:
		if !got.Equal(TestEpoch().Add(30 * time.Minute)) {
			t.Fatalf("Reset 后应按新 deadline 30m 触发（值=新 deadline 即证据），got %v", got)
		}
	default:
		t.Fatal("新 deadline（30m）已越过，应已触发")
	}
	if pending(t, tm.C) {
		t.Fatal("timer 只应触发一次（fired 单次护栏）")
	}

	// 已过期：Stop 返回 false（stdlib 同口径）；Reset 返回 false 但仍重武装。
	if tm.Stop() {
		t.Fatal("已过期的 timer Stop 应返回 false（stdlib 同口径）")
	}
	if tm.Reset(time.Minute) {
		t.Fatal("已过期 timer Reset 应返回 false（此前不活跃）")
	}
	clk.Advance(time.Minute) // now = start+1h = 新 deadline
	select {
	case got := <-tm.C:
		if !got.Equal(TestEpoch().Add(time.Hour)) {
			t.Fatalf("Reset(false) 仍应重武装并触发，got %v", got)
		}
	default:
		t.Fatal("Reset(false) 后的 timer 仍应按新 deadline 触发")
	}
}

// TestAdvanceAll 无等待者返回 0；有等待者一次推过全部并恰各投一信号；
// 全部触发后再次 AdvanceAll 返回 0（等待集已清空）。
func TestAdvanceAll(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	if got := clk.AdvanceAll(); got != 0 {
		t.Fatalf("无等待者 AdvanceAll 应返回 0，got %v", got)
	}

	t1 := clk.NewTimer(time.Minute)
	t2 := clk.NewTimer(time.Hour)
	tk := clk.NewTicker(10 * time.Minute)

	advanced := clk.AdvanceAll()
	if advanced != time.Hour {
		t.Fatalf("AdvanceAll 应推进到最近触发点极值 1h，got %v", advanced)
	}
	if !clk.Now().Equal(TestEpoch().Add(time.Hour)) {
		t.Fatalf("now 应推到 start+1h，got %v", clk.Now())
	}
	for name, ch := range map[string]<-chan time.Time{"t1": t1.C, "t2": t2.C, "tk": tk.C} {
		select {
		case <-ch:
		default:
			t.Fatalf("%s 应恰有一个信号待收", name)
		}
		if pending(t, ch) {
			t.Fatalf("%s 只应有一个信号", name)
		}
	}
	// ticker 仍活跃（next 已对齐到 start+70m）：AdvanceAll 只推过「已注册等待者」，
	// 再推进量 = 70m - 1h = 10m；ticker 停止后（fired timer 已摘除）才归零。
	if got := clk.AdvanceAll(); got != 10*time.Minute {
		t.Fatalf("存活 ticker 的下一网格是唯一等待点，AdvanceAll 应返回 10m，got %v", got)
	}
	tk.Stop()
	if got := clk.AdvanceAll(); got != 0 {
		t.Fatalf("等待集清空后 AdvanceAll 应返回 0，got %v", got)
	}
}

// TestAdvanceBackwardDoesNotFire 回拨（d < 0）合法且不触发任何等待者。
func TestAdvanceBackwardDoesNotFire(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	tm := clk.NewTimer(time.Minute)
	clk.Advance(-time.Hour)
	if pending(t, tm.C) {
		t.Fatal("回拨不应触发等待者")
	}
	if got := clk.Since(TestEpoch()); got != -time.Hour {
		t.Fatalf("回拨后 Since 应为 -1h，got %v", got)
	}
	clk.Advance(time.Minute + time.Hour)
	select {
	case got := <-tm.C:
		if !got.Equal(TestEpoch().Add(time.Minute)) {
			t.Fatalf("回拨后推进仍按原 deadline 触发，got %v", got)
		}
	default:
		t.Fatal("推进越过原 deadline 应触发")
	}
}

// TestNewTickerPanicsNonPositive d <= 0 panic，文案对齐 stdlib。
func TestNewTickerPanicsNonPositive(t *testing.T) {
	clk := NewFakeClock(TestEpoch())
	for _, d := range []time.Duration{0, -time.Second} {
		func() {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("NewTicker(%v) 应 panic", d)
				}
				if r != "time: non-positive interval for Ticker.NewTicker" {
					t.Fatalf("panic 文案应对齐 stdlib，got %v", r)
				}
			}()
			clk.NewTicker(d)
		}()
	}
}

// TestSinceAndNow 单调性与 Since 口径（Now().Sub(t)）。
func TestSinceAndNow(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	if got := clk.Since(TestEpoch()); got != 0 {
		t.Fatalf("起点 Since(self) 应为 0，got %v", got)
	}
	clk.Advance(90 * time.Second)
	if got := clk.Since(TestEpoch()); got != 90*time.Second {
		t.Fatalf("推进 90s 后 Since 应为 90s，got %v", got)
	}
	if !clk.Now().Equal(TestEpoch().Add(90 * time.Second)) {
		t.Fatalf("Now 应为 start+90s，got %v", clk.Now())
	}
}

// TestConcurrentExercise -race 主载荷：并发注册/推进/停止/重置/读时刻互相踩踏，
// 断言不变量——每个等待者至多一信号；Stop 过的永不发；全程无死锁。
func TestConcurrentExercise(t *testing.T) {
	clk := NewFakeClock(TestEpoch())

	const n = 64
	timers := make([]*timex.Timer, n)
	for i := range timers {
		timers[i] = clk.NewTimer(time.Hour)
	}
	stopped := make(map[int]bool)
	for i := 0; i < n; i += 2 { // 偶数下标：Advance 前停掉
		if !timers[i].Stop() {
			t.Fatalf("timer %d 首次 Stop 应返回 true", i)
		}
		stopped[i] = true
	}

	var wg sync.WaitGroup
	wg.Add(4)
	go func() { defer wg.Done(); clk.Advance(2 * time.Hour) }()
	go func() { // 推进期间的并发注册 + 立停
		defer wg.Done()
		for i := 0; i < 16; i++ {
			tm := clk.NewTimer(time.Hour)
			tm.Stop()
		}
	}()
	go func() { // 推进期间的并发重置（活跃 timer 上 Reset——安全路径）
		defer wg.Done()
		for i := 7; i < n; i += 8 { // 专踩偶发时序敏感子集：7, 15, …, 63
			timers[i].Reset(time.Hour)
		}
	}()
	go func() { // 并发读 + 栅栏空转
		defer wg.Done()
		for i := 0; i < 64; i++ {
			_ = clk.Now()
			_ = clk.Since(TestEpoch())
			clk.BlockUntil(0)
		}
	}()
	wg.Wait()

	for i, tm := range timers {
		if stopped[i] {
			if pending(t, tm.C) {
				t.Fatalf("timer %d 已 Stop，不应有信号", i)
			}
			continue
		}
		if i%8 == 7 { // 被并发 Reset 过：deadline 可能被推到 now 之后——只断言「至多一信号」不变量
			if pending(t, tm.C) {
				if pending(t, tm.C) {
					t.Fatalf("timer %d 不应有第二个信号（fired 单次护栏）", i)
				}
			}
			continue
		}
		select {
		case got := <-tm.C:
			if !got.Equal(TestEpoch().Add(time.Hour)) && !got.Equal(TestEpoch().Add(2*time.Hour)) {
				t.Fatalf("timer %d 信号值应为其某个 deadline，got %v", i, got)
			}
		default:
			t.Fatalf("timer %d 在推进越过 deadline 后应有信号", i)
		}
		if pending(t, tm.C) {
			t.Fatalf("timer %d 不应有第二个信号（fired 单次护栏）", i)
		}
	}
}

// pending 非阻塞探测：通道内是否还有未接收的值。
func pending(t *testing.T, ch <-chan time.Time) bool {
	t.Helper()
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
