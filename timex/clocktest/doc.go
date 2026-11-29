// Package clocktest 提供 timex.Clock 的确定性测试实现：FakeClock。
//
// 测试债 foundation（治理审计：全矩阵两套互不兼容 FakeClock 的收敛基座）——
// 存量两套的替换路径与 460 处 time.Sleep 测试的消除计划见 PR 迁移计划；
// 本包只立「单一事实源」：
//
//	clk := clocktest.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
//	tm := clk.NewTimer(time.Minute)
//	clk.Advance(time.Minute)      // tm.C 立即可收，无需 sleep
//
// 能力面：Now/Since/NewTimer/NewTicker/After（timex.Clock 全同形——生产代码
// 面向 timex.Clock 编程，测试注入本包实现即可确定性驱动）+ Advance（推进并
// 唤醒到期等待者）/ AdvanceAll（一次推过全部已注册等待者）/ BlockUntil（等待
// 指定数量的等待者注册完成——goroutine 时序的确定性栅栏）。
//
// # 同步语义（为什么没有 sleep）
//
// 全部状态在单个 mu 下；等待面（BlockUntil）用 sync.Cond——Advance 对等待者
// 的唤醒是同步完成的（到期判定与摘除在 mu 下，信号经 cap-1 缓冲通道投递，
// Advance 返回前投递已完成），不存在「Advance 后轮询/真睡等 goroutine 反应」
// 的形态。跨 goroutine 的确定性靠两根栅栏：先 BlockUntil(n) 等「等待者已注册」，
// 再 Advance；之后通道内已有值，接收零等待。
//
// # 语义口径（与 stdlib 逐字对齐的部分）
//
//   - Timer：C 只读通道字段；d <= 0 立即就绪；Stop 不关通道、幂等、返回
//     「此前是否活跃」；Reset 返回「此前是否活跃」，仅应在已停止或已过期且已
//     排空的 timer 上调用（未排空时旧信号仍在缓冲里——stdlib 同款纪律）。
//   - Ticker：C cap-1 缓冲，慢接收按 stdlib 口径丢点（积压不补投：一次 Advance
//     至多投一个最早未送达网格点，后续网格点直接对齐到 Advance 终点之后的
//     下一个网格）；d <= 0 panic（文案对齐 stdlib）。Stop 不关通道。
//   - 通道收到的时刻值 = 该次到期的假时刻（timer 为 deadline；ticker 为网格点），
//     取「到期时刻」而非「Advance 调用时刻」，保证断言值与推进步长无关地确定。
//
// 零泄漏：FakeClock 不 spawn 任何 goroutine（纯事件驱动）；Stop 过的
// timer/ticker 从等待集摘除并保证永不再发信号。
//
// 生命周期: Experimental——本包仍会改、删、拆，不承诺任何兼容，升级风险自负；定级理由见 api-lifecycle.yaml，分级规则见 docs/api-compat.md。
package clocktest
