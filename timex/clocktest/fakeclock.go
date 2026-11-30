package clocktest

import (
	"sync"
	"time"

	"github.com/oekit/pkg/timex"
)

// 编译期保证 FakeClock 满足 timex.Clock（形状漂移即编译红）。
var _ timex.Clock = (*FakeClock)(nil)

// TestEpoch 是套件惯用起点（与 cache/cachetest、timertask 存量套件同一口径的
// 非零真实量级时刻）的语义糖。零值 time.Time 会与「无过期」等业务歧义纠缠，
// 起点统一取非零。
func TestEpoch() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }

// FakeClock 是可手动推进的假时钟（timex.Clock 的确定性测试实现）。
//
// 并发安全：全部状态在 mu 下；等待面用 sync.Cond（BlockUntil）。
// 不 spawn 任何 goroutine——推进是纯事件驱动，停止即从等待集摘除，零泄漏。
//
// 用法（生产代码面向 timex.Clock 编程，测试注入本实现）：
//
//	clk := clocktest.NewFakeClock(clocktest.TestEpoch())
//	tm := clk.NewTimer(time.Minute)
//	clk.BlockUntil(1)         // 等 timer 注册完成（goroutine 场景的确定性栅栏）
//	clk.Advance(time.Minute)  // 同步唤醒：返回即已投递
//	got := <-tm.C             // 2026-01-01T00:01:00Z
type FakeClock struct {
	mu      sync.Mutex
	cond    *sync.Cond // 广播面：等待集成员数变化（注册/摘除）时唤醒 BlockUntil
	now     time.Time
	timers  []*fakeWaiter // 活跃 timer 等待者（fired 后摘除）
	tickers []*fakeTicker // 活跃 ticker
}

// fakeWaiter 是 timer 等待者：到期即向 ch 投递 deadline 时刻（cap-1 缓冲，
// Advance 返回前投递完成——同步语义不含 sleep）。
type fakeWaiter struct {
	deadline time.Time
	ch       chan time.Time
	// fired 在 c.mu 下读写：已触发或已摘除（Stop/Reset 复用此标记，
	// 保证 C 在一次生命周期内只发一个信号）。
	fired bool
}

// fakeTicker 是周期等待者：网格对齐（next 按 period 推进，不受 Advance 步长
// 影响），慢接收按 stdlib 口径丢点。
type fakeTicker struct {
	ch      chan time.Time // cap-1：慢接收丢点（stdlib「make up for slow receivers」口径）
	period  time.Duration
	next    time.Time // 下一个网格点
	stopped bool
}

// NewFakeClock 创建以 start 为当前时刻的假时钟。
//
// 起点显式给定（套件惯用 clocktest.TestEpoch()）：非零真实量级时刻，避开
// 零值 time.Time 与「无过期」类业务判定的歧义纠缠。
func NewFakeClock(start time.Time) *FakeClock {
	c := &FakeClock{now: start}
	c.cond = sync.NewCond(&c.mu)
	return c
}

// Now 返回假时钟当前时刻（实现 timex.Clock）。
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Since 返回假时钟自 t 以来的时长（实现 timex.Clock；t 晚于当前时刻时为负）。
func (c *FakeClock) Since(t time.Time) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now.Sub(t)
}

// After 返回 d 之后收到假时刻信号的通道（实现 timex.Clock；对齐 time.After：
// 不可停——循环等待 + 可被唤醒打断的场景用 NewTimer）。
func (c *FakeClock) After(d time.Duration) <-chan time.Time {
	return c.NewTimer(d).C
}

// NewTimer 返回可停可重置的 timer（实现 timex.Clock；d <= 0 时立即就绪，
// 不注册等待者——与 stdlib「非正时长即刻触发」同口径）。
func (c *FakeClock) NewTimer(d time.Duration) *timex.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()

	w := c.newWaiterLocked(d)
	if w.fired { // d <= 0：已就绪，不入等待集
		return timex.NewTimerImpl(w.ch, c.timerStopFor(w), c.timerResetFor(w))
	}
	c.timers = append(c.timers, w)
	c.cond.Broadcast() // 等待集成员数变化：唤醒 BlockUntil
	return timex.NewTimerImpl(w.ch, c.timerStopFor(w), c.timerResetFor(w))
}

// newWaiterLocked 构造等待者；d <= 0 时直接置为已触发并把值放进缓冲。
func (c *FakeClock) newWaiterLocked(d time.Duration) *fakeWaiter {
	w := &fakeWaiter{
		deadline: c.now.Add(d),
		ch:       make(chan time.Time, 1),
	}
	if d <= 0 {
		w.fired = true
		w.ch <- w.deadline // cap-1 必成功：首投递
	}
	return w
}

// timerStopFor/timerResetFor 返回缝进 timex.Timer 的控制闭包（捕获等待者，
// 全部走 mu——Stop/Reset 与 Advance 天然互斥）。
func (c *FakeClock) timerStopFor(w *fakeWaiter) func() bool {
	return func() bool { return c.stopWaiter(w) }
}

func (c *FakeClock) timerResetFor(w *fakeWaiter) func(time.Duration) bool {
	return func(d time.Duration) bool { return c.resetWaiter(w, d) }
}

// stopWaiter 把等待者摘出等待集（幂等）：此前活跃返回 true，摘除后 C 永不再
// 发信号。
func (c *FakeClock) stopWaiter(w *fakeWaiter) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.removeWaiterLocked(w)
}

// removeWaiterLocked 摘除（要求已持锁）。返回此前是否活跃。
func (c *FakeClock) removeWaiterLocked(w *fakeWaiter) bool {
	if w.fired {
		return false
	}
	for i, x := range c.timers {
		if x == w {
			c.timers = append(c.timers[:i], c.timers[i+1:]...)
			w.fired = true // 复用标记：已离开等待集 ⇒ C 永不再发
			c.cond.Broadcast()
			return true
		}
	}
	return false
}

// resetWaiter 重武装等待者到新的 deadline（要求已持锁的语义封装）。
// 返回调用前是否活跃（对齐 time.Timer.Reset 的返回语义）。复用同一通道——
// 未排空的旧信号仍在缓冲里（stdlib 同款「调用方负责排空」纪律）。
func (c *FakeClock) resetWaiter(w *fakeWaiter, d time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	wasActive := c.removeWaiterLocked(w)
	w.deadline = c.now.Add(d)
	if d <= 0 {
		w.fired = true
		select {
		case w.ch <- w.deadline:
		default: // 缓冲残留旧信号：按 stdlib 排空纪律归调用方，此处不覆盖
		}
		return wasActive
	}
	w.fired = false
	c.timers = append(c.timers, w)
	c.cond.Broadcast()
	return wasActive
}

// NewTicker 返回周期滴答的 ticker（实现 timex.Clock）。d <= 0 panic，文案
// 对齐 stdlib（time: non-positive interval for Ticker.NewTicker）。
func (c *FakeClock) NewTicker(d time.Duration) *timex.Ticker {
	if d <= 0 {
		panic("time: non-positive interval for Ticker.NewTicker")
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	tk := &fakeTicker{
		ch:     make(chan time.Time, 1),
		period: d,
		next:   c.now.Add(d),
	}
	c.tickers = append(c.tickers, tk)
	c.cond.Broadcast()
	return timex.NewTickerImpl(tk.ch, func() { c.stopTicker(tk) })
}

// stopTicker 摘除 ticker（幂等，不关通道——stdlib Ticker.Stop 同口径）。
func (c *FakeClock) stopTicker(tk *fakeTicker) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if tk.stopped {
		return
	}
	tk.stopped = true
	for i, x := range c.tickers {
		if x == tk {
			c.tickers = append(c.tickers[:i], c.tickers[i+1:]...)
			break
		}
	}
	c.cond.Broadcast()
}

// Advance 把假时钟前进 d 并唤醒全部到期等待者（d < 0 允许——回拨不触发任何
// 等待者：等待者的 deadline 均晚于回拨后的时刻）。同步语义：返回时到期 timer
// 的信号已投递进缓冲、ticker 已按口径投递/丢点，全程无 sleep、无轮询。
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.fireDueLocked()
	c.mu.Unlock()
}

// AdvanceAll 把假时钟推过当前全部已注册等待者的最近触发点并全部唤醒（每个
// timer 恰投一个信号、每个 ticker 恰投一个滴答），返回实际推进的时长；
// 无等待者时不推进并返回 0。
func (c *FakeClock) AdvanceAll() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()

	target := c.now
	for _, w := range c.timers {
		if w.deadline.After(target) {
			target = w.deadline
		}
	}
	for _, tk := range c.tickers {
		if tk.next.After(target) {
			target = tk.next
		}
	}
	if !target.After(c.now) {
		return 0
	}
	advanced := target.Sub(c.now)
	c.now = target
	c.fireDueLocked()
	return advanced
}

// Pending 返回当前仍在等待集里的 timer+ticker 总数（白盒测试辅助）：供
// 假时钟的适配壳断言「等待者不堆积 / Stop 后零残留」——与 BlockUntil 一样
// 是测试基础设施面，生产代码不应依赖。
func (c *FakeClock) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers) + len(c.tickers)
}

// BlockUntil 阻塞到等待集成员数 ≥ n（sync.Cond 等待面）：跨 goroutine 场景的
// 确定性栅栏——先让 goroutine 注册 timer/ticker，再 Advance，彻底替代
// 「goroutine 起来没？睡 10ms 赌一把」形态。n ≤ 当前成员数时立即返回。
func (c *FakeClock) BlockUntil(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.timers)+len(c.tickers) < n {
		c.cond.Wait()
	}
}

// fireDueLocked 唤醒全部到期等待者（要求已持锁）：timer 到期摘除并置 fired
// （信号在 fireDueLocked 返回前、本调用链内投递）；ticker 投一个最早未送达
// 网格点、next 直接对齐到当前时刻之后的下一个网格（stdlib 慢接收丢点口径：
// 积压不补投，序列继续走网格）。cond 广播在锁内完成。
func (c *FakeClock) fireDueLocked() {
	now := c.now

	// fired 独立底层数组：rest 复用 c.timers 原数组做就地过滤，两者共享
	// 底层数组会互相踩写。
	fired := make([]*fakeWaiter, 0, len(c.timers))
	rest := c.timers[:0]
	for _, w := range c.timers {
		if !w.deadline.After(now) {
			w.fired = true
			fired = append(fired, w)
			continue
		}
		rest = append(rest, w)
	}
	c.timers = rest

	for _, tk := range c.tickers {
		if !tk.next.After(now) {
			select {
			case tk.ch <- tk.next:
			default: // 慢接收：丢点（stdlib 口径）
			}
			tk.next = advanceGrid(tk.next, tk.period, now)
		}
	}

	c.cond.Broadcast()

	// 信号投递在本调用链内（mu 下）完成：cap-1 缓冲 + fired 单次护栏，
	// 非阻塞发送必成功；接收方只做纯通道接收（不经 mu），无死锁面。
	// Advance 返回 ⇒ 到期信号已全部入缓冲——同步语义不含 sleep。
	for _, w := range fired {
		select {
		case w.ch <- w.deadline:
		default:
		}
	}
}

// advanceGrid 把网格点推到 now 之后的第一个对齐点（保持网格相位——序列值
// 与「接收快慢」无关，只与起点和 period 有关）。
func advanceGrid(next time.Time, period time.Duration, now time.Time) time.Time {
	elapsed := now.Sub(next)
	steps := elapsed/period + 1 // time.Duration 整除后 +1，直接以 Duration 乘回 period
	return next.Add(steps * period)
}
