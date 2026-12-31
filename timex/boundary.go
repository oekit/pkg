package timex

import "time"

// 本文件提供时间段边界函数（BeginningOfX/EndOfX）。
//
// 语义约定：
//   - 全部为纯函数，输入 time.Time 返回新的 time.Time，时区保持不变；
//   - 均基于 time.Date 墙钟重建而非 Truncate（Truncate 按绝对时间对齐，
//     在非整小时偏移时区如 +05:40 会得到错误的墙钟边界）；
//   - EndOfX = 下一周期起点 - 1ns，即 [BeginningOfX, EndOfX] 恰好覆盖
//     整个周期且不与相邻周期重叠；
//   - 周起始日（weekStart）由调用方显式指定（国内习惯 time.Monday，
//     美式习惯 time.Sunday），包内不设全局状态；
//   - 季度按自然季度划分：1-3 月 / 4-6 月 / 7-9 月 / 10-12 月。
//
// # 夏令时（两条不变量）
//
// 本文件的所有边界在 DST 切换下遵守两条不变量——整小时位移（America/New_York
// 等主流时区）与**非整小时位移**（Australia/Lord_Howe、Antarctica/Macquarie
// 的 30 分钟回拨，#418）均成立：
//
//	BeginningOfX(t) <= t <= EndOfX(t)
//	BeginningOfX(t) 与 t 落在**同一个墙钟周期**内
//	EndOfX(t) < BeginningOfX(下一周期)（不与相邻周期重叠）
//
// 纪律：所有 EndOfX 一律「下一周期起点 −1ns」推导（与 EndOfDay 系同型），
// **绝不**「起点 + 固定周期长度」——后者在位移幅度 ≠ 周期长度的时区里
// 必然越界（#418 实测 Lord Howe 回拨日 EndOfHour 曾与下一小时重叠近 30 分钟）。
//
// 达成两条不变量需要处理两类墙钟歧义：
//
//  1. **回拨**（同一墙钟时刻出现两次，如 America/New_York 的 2026-11-01 的
//     01:xx 出现两次）：不能依赖 time.Date 对歧义墙钟时间的解析方向（go1.27
//     实测解析到**较晚**那次，与旧注释前提相反，#983）⇒ 单纯「按墙钟重建」
//     在 t 落在首发那次时会把起点算到较晚的另一次 occurrence
//     （BeginningOfX > t）。按 t 自身 occurrence 的偏移重建该 occurrence 的
//     起点，见 wallHourStart。
//  2. **前跳**（某个墙钟午夜不存在，如 America/Santiago 的 2026-09-06 的
//     00:00 直接跳到 01:00）：Go 的 time.Date 把不存在的墙钟时间归一到
//     **前一天**的同一时刻 ⇒ BeginningOfDay 曾落到**前一天**。见 dayStart。

// wallHourStart 返回 t 所在**墙钟小时 occurrence** 的起点。
//
// 夏令时回拨时同一墙钟小时会出现两次（首发与次发两个 occurrence），前跳或
// 非整点位移还可能让某个「整点」墙钟时间不存在（如 Lord Howe 的
// 02:00→02:30、Chatham 的 02:00→02:45）。这里**不依赖 time.Date 对歧义
// 墙钟时间的解析方向**（go1.27 实测解析到较晚那次，#983），而是按 t 自身
// 所在 occurrence 的偏移重建：
//
//  1. 用 t 当前偏移（t.Zone）把墙钟 (y,m,d,hour,0,0,0) 解释成绝对时刻；若它
//     在 t 的时区里正是该墙钟小时起点、与 t 同偏移且不晚于 t，即为起点
//     ——正常时刻与回拨的首发/次发都命中各自 occurrence 的起点；
//  2. 否则说明该 occurrence 的整点不存在（回拨半小时/45 分钟位移的次发
//     occurrence 从 01:30/02:45 才开始，或前跳跳过整点）——t 所在
//     occurrence 的起点就是**当前偏移生效的那一刻**（transition）：在 t 前
//     3 小时内二分查找偏移切换点。
func wallHourStart(t time.Time) time.Time {
	y, m, d := t.Date()
	h := t.Hour()
	loc := t.Location()
	_, off := t.Zone()
	c := time.Date(y, m, d, h, 0, 0, 0, time.FixedZone("", off)).In(loc)
	cy, cm, cd := c.Date()
	_, coff := c.Zone()
	if cy == y && cm == m && cd == d && c.Hour() == h &&
		c.Minute() == 0 && c.Second() == 0 && c.Nanosecond() == 0 &&
		coff == off && !c.After(t) {
		return c
	}
	return offsetStart(t, off)
}

// offsetStart 返回 [t-3h, t] 内偏移 off 生效的最早绝对瞬间（偏移切换点）。
//
// 前置条件：t 的偏移是 off，且 off 在 t 前 3 小时内由另一偏移切换而来；
// 时区偏移切换落在整秒上，二分到纳秒精度足以精确命中（最多约 44 次探测）。
// 若 3 小时内无切换（理论上 offsetStart 不会被调用到的历史极端形态），
// 退化为按当前偏移直接重建墙钟小时起点。
func offsetStart(t time.Time, off int) time.Time {
	loc := t.Location()
	lo := t.Add(-3 * time.Hour)
	if _, o := lo.Zone(); o == off {
		y, m, d := t.Date()
		return time.Date(y, m, d, t.Hour(), 0, 0, 0, time.FixedZone("", off)).In(loc)
	}
	loNs, hiNs := lo.UnixNano(), t.UnixNano()
	for hiNs-loNs > 1 {
		mid := loNs + (hiNs-loNs)/2
		if _, o := time.Unix(0, mid).In(loc).Zone(); o == off {
			hiNs = mid
		} else {
			loNs = mid
		}
	}
	return time.Unix(0, hiNs).In(loc)
}

// wallMinuteStart 返回 t 所在**墙钟分钟**的起点。
//
// 分钟落在某个小时内部，重复小时（回拨）时取 t 实际所在的那一次
// occurrence ⇒ 先定 occurrence 起点（wallHourStart），再按墙钟分钟偏移。
func wallMinuteStart(t time.Time) time.Time {
	h := wallHourStart(t)
	return h.Add(time.Duration(t.Minute()-h.Minute()) * time.Minute)
}

// dayStart 返回墙钟日期 (y,m,d) 在 loc 中的**首个存在瞬间**。
//
// 夏令时前跳会让某个墙钟午夜不存在（00:00 直接跳到 01:00）。Go 的 time.Date
// 对不存在的墙钟时间会归一到**前一天**的同一时刻（实测
// time.Date(2026,9,6,0,0,0,0,America/Santiago) = 2026-09-05 23:00）⇒ 按墙钟
// 重建的 BeginningOfDay 会落到**前一天**。
//
// 修法：在当天 00:00-23:00 的墙钟小时里找**第一个存在的**那个。
//
// d 可以超出当月天数（如「下个月 1 号」写�� d=1、m+1），内部先归一。
func dayStart(y int, m time.Month, d int, loc *time.Location) time.Time {
	// 先把 (y,m,d) 归一到真实日期——用 UTC 正午构造，避免边界歧义。
	norm := time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
	ny, nm, nd := norm.Date()
	for h := range 24 {
		c := time.Date(ny, nm, nd, h, 0, 0, 0, loc)
		if cy, cm, cd := c.Date(); cy == ny && cm == nm && cd == nd {
			return c
		}
	}
	// 理论上不可达：一整天里不可能所有墙钟小时都不存在。
	return time.Date(ny, nm, nd, 0, 0, 0, 0, loc)
}

// BeginningOfMinute 返回 t 所在分钟的起点（秒与纳秒归零）。
func BeginningOfMinute(t time.Time) time.Time {
	return wallMinuteStart(t)
}

// BeginningOfHour 返回 t 所在小时的起点（分/秒/纳秒归零）。
func BeginningOfHour(t time.Time) time.Time {
	return wallHourStart(t)
}

// BeginningOfDay 返回 t 所在日的起点（00:00:00）。
//
// 若该日的墙钟午夜不存在（DST 前跳），返回该日**首个存在瞬间**（通常 01:00）。
func BeginningOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return dayStart(y, m, d, t.Location())
}

// BeginningOfWeek 返回 t 所在周的起点（00:00:00）。
// weekStart 指定一周起始日，如 time.Monday。
func BeginningOfWeek(t time.Time, weekStart time.Weekday) time.Time {
	day := BeginningOfDay(t)
	offset := (int(day.Weekday()) - int(weekStart) + 7) % 7
	return dayStart(day.Year(), day.Month(), day.Day()-offset, t.Location())
}

// BeginningOfMonth 返回 t 所在月第一天（1 号）的起点。
func BeginningOfMonth(t time.Time) time.Time {
	y, m, _ := t.Date()
	return dayStart(y, m, 1, t.Location())
}

// BeginningOfQuarter 返回 t 所在自然季度首月 1 号的起点。
func BeginningOfQuarter(t time.Time) time.Time {
	y, m, _ := t.Date()
	qm := time.Month((int(m)-1)/3*3 + 1)
	return dayStart(y, qm, 1, t.Location())
}

// BeginningOfYear 返回 t 所在年 1 月 1 日的起点。
func BeginningOfYear(t time.Time) time.Time {
	y, _, _ := t.Date()
	return dayStart(y, time.January, 1, t.Location())
}

// EndOfMinute 返回 t 所在分钟的最后一纳秒。
//
// 与 EndOfDay 系同一纪律：下一周期起点 −1ns，而非「起点 + 固定周期长度」
// （#418：起点加固定时长在非整小时 DST 位移时区会越入下一墙钟周期）。
func EndOfMinute(t time.Time) time.Time {
	return wallMinuteStart(t.Add(time.Minute)).Add(-time.Nanosecond)
}

// EndOfHour 返回 t 所在小时 occurrence 的最后一纳秒。
//
// 与 EndOfDay 系同一纪律：下一周期起点 −1ns。wallHourStart 取 t 实际所在
// occurrence 的起点，使 t.Add(time.Hour) 的墙钟小时起点恰为「t 所在周期的
// 下一个起点」——重复小时的首发/次发（#983）与非整小时位移时区（Lord Howe
// 等，#418）下 EndOfHour 都与相邻周期精确衔接、不重叠。
func EndOfHour(t time.Time) time.Time {
	return wallHourStart(t.Add(time.Hour)).Add(-time.Nanosecond)
}

// EndOfDay 返回 t 所在日的最后一纳秒（23:59:59.999999999）。
// 跨夏令时的 23/25 小时日按**墙钟日界**计算，不按固定 24h 时长。
func EndOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return dayStart(y, m, d+1, t.Location()).Add(-time.Nanosecond)
}

// EndOfWeek 返回 t 所在周（起始日为 weekStart）最后一日的最后一纳秒。
func EndOfWeek(t time.Time, weekStart time.Weekday) time.Time {
	b := BeginningOfWeek(t, weekStart)
	return dayStart(b.Year(), b.Month(), b.Day()+7, t.Location()).Add(-time.Nanosecond)
}

// EndOfMonth 返回 t 所在月最后一天的最后一纳秒。
// 计算基准取月初 1 号再走到下月 1 号，天然规避大小月与
// 闰月（2 月 28/29 日）的日期归一化陷阱。
func EndOfMonth(t time.Time) time.Time {
	y, m, _ := t.Date()
	return dayStart(y, m+1, 1, t.Location()).Add(-time.Nanosecond)
}

// EndOfQuarter 返回 t 所在自然季度最后一日的最后一纳秒。
func EndOfQuarter(t time.Time) time.Time {
	y, m, _ := t.Date()
	qm := time.Month((int(m)-1)/3*3 + 1)
	return dayStart(y, qm+3, 1, t.Location()).Add(-time.Nanosecond)
}

// EndOfYear 返回 t 所在年 12 月 31 日的最后一纳秒。
func EndOfYear(t time.Time) time.Time {
	y, _, _ := t.Date()
	return dayStart(y+1, time.January, 1, t.Location()).Add(-time.Nanosecond)
}
