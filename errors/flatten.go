package errors

// maxFlattenDepth 的复用说明：本包的「成环防御」用同一个数（值 32，见
// biz_error.go）—— 多错误展平成环链与 cause 链成环是同一类风险，
// 不该有两个上界。

// stdlibMultiError 是 stdlib 多错误形态的判据接口：Go 1.20 起
// errors.Join 的返回值实现 Unwrap() []error。
//
// 为什么需要它（#746）：Append/聚合此前只认**自家**的 *MultiError，
// stdlib errors.Join 的返回值被当作**单个**错误原样收进 MultiError ⇒
// ① Errors() 的数量失真（一个 Join 含 N 条错误却算 1 条，
//
//	聚合账目按「容器数」计而非按「叶子错误数」计）；
//
// ② Error() 文本把 N 条错误揉成一行（Join 的文本用换行连接，
//
//	塞进单行聚合里就成了一坨）；
//
// ③ 逐条穿透要靠调用方自己再剥一层。
//
// 注意 *MultiError **也**实现 Unwrap() []error ⇒ 它同时满足本接口；
// 展开逻辑对两者**同级**（见 expandMultiError）。
type stdlibMultiError interface {
	error
	Unwrap() []error
}

// expandMultiError 把一个「多错误形态」展开成它的子错误列表。
//
// 展开面（两者**同级**）：
//   - *MultiError（自家形态）⇒ 它的子错误；
//   - 实现 Unwrap() []error 的任意错误（stdlib Join 等）⇒ 它的子错误。
//
// 非多错误形态 ⇒ 返回 (nil, false)，调用方按单错误处理。
//
// 返回的是**内部切片**（不复制）——调用方只读，不许改写。
func expandMultiError(err error) ([]error, bool) {
	switch e := err.(type) {
	case *MultiError:
		if e == nil {
			return nil, false
		}
		return e.errors, true
	case stdlibMultiError:
		children := e.Unwrap()
		if len(children) == 0 {
			return nil, false
		}
		return children, true
	}
	return nil, false
}

// flattenErrors 把 err 里的多错误形态**递归展平**成叶子错误列表。
// 非多错误形态 ⇒ 返回 [err]（单元素）。
//
// 展平后各层错误**逐个**保留：叶子错误仍是原来的 error 值 ⇒
// errors.Is/As 穿透到叶子照常成立（聚合不吞身份）。
//
// 递归深度以 maxFlattenDepth 为上界（防成环链：多错误里又含多错误、
// 又含……，展平成环时不能无限递归）。深度超限时**不再展平**，
// 原样保留这一层——宁可少展一层，也不让成环链把展平变成无限递归。
func flattenErrors(err error, depth int) []error {
	if depth > maxFlattenDepth {
		return []error{err}
	}
	children, ok := expandMultiError(err)
	if !ok {
		return []error{err}
	}
	out := make([]error, 0, len(children))
	for _, child := range children {
		if child == nil {
			continue
		}
		out = append(out, flattenErrors(child, depth+1)...)
	}
	return out
}
