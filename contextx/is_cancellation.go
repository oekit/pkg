package contextx

import (
	"context"
	"errors"
)

// IsCancellation 判定 err 是否为取消类错误（context.Canceled 或
// context.DeadlineExceeded，errors.Is 语义、解包透传）。
//
// 「取消不是失败」是矩阵的通用裁决口径（workflow#61 错误分类：取消走
// 静默收场而非告警重试），但判定式此前在四个仓各持一份——workflow 与
// k8s 逐字双生、k8s 注释自证「与 workflow 完全同口径」，concurrency/
// retry/httpx 与 redisx/internal/ctxerr 各有一份内联（2026-11-30 深挖
// 审计收编）。跨仓靠注释对账是漂移温床，本函数是这批内联的收敛目标。
//
// 用法:
//
//	if contextx.IsCancellation(err) {
//	    return nil // 取消走静默收场
//	}
func IsCancellation(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
