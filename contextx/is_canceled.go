package contextx

import (
	"context"
	"errors"
)

// IsCanceled 判定 err 是否为纯取消（仅 context.Canceled，errors.Is 语义、
// 解包透传）。与 [IsCancellation] 的差别：不静音 DeadlineExceeded——上游
// ctx 无 deadline 的后台循环/清扫循环（WithCancel(Background()) 形态）里，
// DeadlineExceeded 只可能来自内层操作自身超时 = 真故障，调用方通常选择
// 留日志/上抛；此时用 IsCancellation 静音真超时是错误用法。
//
// 用法:
//
//	if contextx.IsCanceled(err) {
//	    return nil // 取消静默收场；超时类真故障照常上抛/留日志
//	}
func IsCanceled(err error) bool {
	return errors.Is(err, context.Canceled)
}

// IsTimeout 判定 err 是否为纯超时（仅 context.DeadlineExceeded，errors.Is
// 语义、解包透传）。与 [IsCancellation] 的差别：不静音 Canceled——
// 「超时→回落下一层」的分层回落面与超时状态分类需要区分两者：超时回落
// 重试/降级，取消不回落。
//
// 用法:
//
//	if contextx.IsTimeout(err) {
//	    return nextTier() // 超时回落，取消不回落
//	}
func IsTimeout(err error) bool {
	return errors.Is(err, context.DeadlineExceeded)
}
