package contextx

import "context"

// Alive 入口活性哨兵（#724）：ctx 已取消/超时即返回其错误（errors.Is 可
// 判定 Canceled/DeadlineExceeded），否则返回 nil。
//
// 语义是「执行通道没有『取消之后还能跑』」的入口拒绝：取消的 ctx 继续
// 往下走只会产出收场路——与其让下游各层各自误歧，不如在入口响亮拒绝。
// 与 [IsCanceled]/[IsTimeout] 的差别：那两个是**出口**分类（对 err 判定），
// 本函数是**入口**守卫（对 ctx 判定）。
//
// 用法:
//
//	if err := contextx.Alive(ctx); err != nil {
//	    return err // 或包一层自己的前缀再上抛
//	}
func Alive(ctx context.Context) error {
	return ctx.Err()
}
