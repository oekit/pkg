package timex

import (
	"math"
	"math/rand/v2"
	"time"
)

// AddJitter 给 delay 加一段 [0, span) 的随机抖动，**饱和**而非回绕成负数。
// span <= 0 原样返回 delay；delay+span 溢出 int64 时封顶 math.MaxInt64。
//
// 这是「指数退避后加抖动」家族的共享原语（2026-11-30 深挖审计收编：
// concurrency/retry 与 pkg/httpjson 的 addJitter 函数体逐字一致、
// httpx/retry_backoff.go 手写内联同一饱和判据——三份拷贝注释互指却各持
// 一份，漂移即三套抖动口径）。span 语义对齐既有三份：调用方传
// delay 的抖动跨度（常见形态 delay*N 的 int64 数值，如 span=delay+1），
// 本函数不做比例换算——比例型抖动用 mathx.Unstable 家族。
//
// 随机源 math/rand/v2 全局流：本包不承诺可复现（测试用边界值断言，
// 不对随机流做确定性断言——与既有三份消费方口径一致）。
func AddJitter(delay time.Duration, span int64) time.Duration {
	if span <= 0 {
		return delay
	}
	if delay > time.Duration(math.MaxInt64)-time.Duration(span-1) {
		return time.Duration(math.MaxInt64)
	}
	return delay + time.Duration(rand.Int64N(span))
}
