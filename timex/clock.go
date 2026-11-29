package timex

import "time"

// Clock 是时间源与计时原语的统一抽象（测试债 foundation，全矩阵单一基座）。
//
// 背景（治理审计）：矩阵内存在两套互不兼容的 FakeClock——
//
//   - github.com/oekit/pkg/cache/cachetest.FakeClock：拉模式（仅 Now/Advance，
//     消费方主动读时刻比对 TTL），无法唤醒 sleep 等待者；
//   - github.com/oekit/timertask/local.FakeClock：推模式（Advance 唤醒等待者，
//     但 Timer 是接口形态 C() 方法 + Stop，与 stdlib 不同形，调用点无法机械替换）。
//
// 本接口是两者的收敛面：方法与 stdlib 计时原语逐字同形
// （Now/Since/After/NewTimer/NewTicker；Timer.C 为只读通道字段、Stop/Reset 语义
// 与 time.Timer 一致；Ticker.C/Stop 与 time.Ticker 一致），因此
// time.After/NewTimer/NewTicker 调用点可机械替换为 clk.After/NewTimer/NewTicker。
// 生产用 SystemClock，测试用 github.com/oekit/pkg/timex/clocktest.FakeClock。
//
// # 稳定性
//
// timex 顶层包为 Stable（同一 minor 线内只允许 additive 变更）——本抽象为
// additive 新增面（新增导出符号），不触碰既有判据。
type Clock interface {
	// Now 返回当前时刻（对齐 time.Now 的用法形态）。
	Now() time.Time

	// Since 返回自 t 以来的时长（对齐 time.Since：Now().Sub(t)）。
	Since(t time.Time) time.Duration

	// After 返回一个在 d 之后收到当前时刻信号的通道（对齐 time.After）。
	// d <= 0 时立即就绪。与 time.After 一样不可停——循环等待 + 可被唤醒打断
	// 的场景请用 NewTimer（Stop 回收，避免不可停 timer 堆积）。
	After(d time.Duration) <-chan time.Time

	// NewTimer 返回可停/可重置的 timer（对齐 time.NewTimer）。
	NewTimer(d time.Duration) *Timer

	// NewTicker 返回周期滴答的 ticker（对齐 time.NewTicker；d <= 0 panic）。
	NewTicker(d time.Duration) *Ticker
}

// SystemClock 是真实时钟：每一方法直接委托标准库对应原语。
//
// 零值可用（SystemClock{}），与 timertask.SystemClock / cachetest 的注入点
// 同一形态——生产路径把 Clock 形参留成 SystemClock{} 即零开销直通 stdlib。
type SystemClock struct{}

// Now 实现 Clock：time.Now。
func (SystemClock) Now() time.Time { return time.Now() }

// Since 实现 Clock：time.Since。
func (SystemClock) Since(t time.Time) time.Duration { return time.Since(t) }

// After 实现 Clock：time.After。
func (SystemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// NewTimer 实现 Clock：time.NewTimer 的同形包装。
func (SystemClock) NewTimer(d time.Duration) *Timer {
	t := time.NewTimer(d)
	return NewTimerImpl(t.C, t.Stop, t.Reset)
}

// NewTicker 实现 Clock：time.NewTicker 的同形包装。
func (SystemClock) NewTicker(d time.Duration) *Ticker {
	t := time.NewTicker(d)
	return NewTickerImpl(t.C, t.Stop)
}

// 编译期保证 SystemClock 满足 Clock（方法集与接口漂移即编译红）。
var _ Clock = SystemClock{}

// Timer 与标准库 time.Timer 同形：C 是只读通道字段（不是 C() 方法——这是
// 「调用点机械替换」的关键）；Stop/Reset 语义逐字对齐 time.Timer。
//
// 零值 Timer 是惰性面：C 为 nil、Stop 恒 false、Reset 不武装并返回 false，
// 不会 panic（nil 接收者同样安全）。
type Timer struct {
	// C 是到期信号通道：到期时收到一个时刻值。未排空前 Stop/Reset 后仍可能
	// 读到旧信号——与 stdlib 「Reset 只应在已停止或已过期且已排空的 timer 上
	// 调用」的纪律同源，由调用方遵守。
	C <-chan time.Time

	// stop/reset 是时钟实现侧的控制面（经 NewTimerImpl 装配）。
	stop  func() bool
	reset func(time.Duration) bool
}

// NewTimerImpl 是时钟实现侧的 Timer 装配点：把「stdlib 同形通道 + 控制」缝进
// 一个 Timer。供本仓 SystemClock 与 timex/clocktest.FakeClock 使用；业务调用方
// 一律经 Clock.NewTimer 获取 Timer，勿直接调用本函数（自造半装配面没有意义）。
//
// stop/reset 允许 nil（对应零值惰性面）：Stop 返回 false、Reset 不武装返回 false。
func NewTimerImpl(c <-chan time.Time, stop func() bool, reset func(time.Duration) bool) *Timer {
	return &Timer{C: c, stop: stop, reset: reset}
}

// Stop 停止 timer：未触发过返回 true（并保证 C 永不再发信号）；已触发或已停止
// 返回 false。语义逐字对齐 time.Timer.Stop：不关闭通道、幂等可重入。
func (t *Timer) Stop() bool {
	if t == nil || t.stop == nil {
		return false
	}
	return t.stop()
}

// Reset 重置到期时间为 d 之后（对齐 time.Timer.Reset）：返回调用前 timer 是否
// 仍活跃（活跃 = 未触发未停止）。stdlib 纪律同源：Reset 只应在已停止或已过期
// 且已排空的 timer 上调用；在活跃 timer 上 Reset 也安全（先停再重武装），
// 但「排空」责任同样在调用方。
func (t *Timer) Reset(d time.Duration) bool {
	if t == nil || t.reset == nil {
		return false
	}
	return t.reset(d)
}

// Ticker 与标准库 time.Ticker 同形：C 是只读通道字段，Stop 语义逐字对齐。
// 零值 Ticker 惰性：C 为 nil、Stop 为 no-op（nil 接收者安全）。
type Ticker struct {
	// C 是滴答通道：周期性收到时刻值。接收慢的 ticker 按点丢弃（stdlib 口径
	// 「adjust the time interval or drop ticks to make up for slow receivers」）。
	C <-chan time.Time

	// stop 是时钟实现侧的控制面（经 NewTickerImpl 装配）。
	stop func()
}

// NewTickerImpl 是时钟实现侧的 Ticker 装配点（同 NewTimerImpl 的缝，供本仓
// SystemClock 与 timex/clocktest.FakeClock 使用；业务调用方勿直接调用）。
func NewTickerImpl(c <-chan time.Time, stop func()) *Ticker {
	return &Ticker{C: c, stop: stop}
}

// Stop 关闭 ticker 的滴答（对齐 time.Ticker.Stop：不关闭通道）。
func (t *Ticker) Stop() {
	if t == nil {
		return
	}
	if t.stop != nil {
		t.stop()
	}
}
