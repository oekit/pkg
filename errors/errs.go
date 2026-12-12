package errors

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
)

var _singlelineSeparator = []byte("; ")

var _bufferPool = sync.Pool{
	New: func() any {
		return &bytes.Buffer{}
	},
}

// MultiError 是聚合后的多错误类型。
// 实现 error、errors.Is（遍历检查）和 Errors()（获取子错误列表）。
type MultiError struct {
	copyNeeded atomic.Bool
	errors     []error
}

// Errors 返回所有子错误的切片。
//
// 返回值是内部切片的**防御性拷贝**，调用方对其 append/修改元素均不影响
// MultiError 内部状态（也不得绕开 Append 的 copy-on-write 保护前提）。
// 聚合错误量通常为个位数，拷贝成本可忽略。
func (merr *MultiError) Errors() []error {
	if merr == nil {
		return nil
	}
	return slices.Clone(merr.errors)
}

// Is 实现 errors.Is 接口，遍历所有子错误进行匹配。
func (merr *MultiError) Is(target error) bool {
	if merr == nil {
		return false
	}
	// 直接遍历内部切片（只读），不必走 Errors() 的防御性拷贝。
	for _, err := range merr.errors {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// Unwrap 支持 errors.As / errors.Is 遍历子错误（Go 1.20 多错误解包）。
// 没有它，聚合进 MultiError 的 BizError 无法被 errors.As 识别，
// mw.Fail 会把本应 404 的错误降级为 500。
//
// 返回**防御性拷贝**（同 Errors()）：直接返回内部切片会把 Append 的
// copy-on-write 前提捅穿——调用方拿到切片后改写元素，内部状态随之被改。
func (merr *MultiError) Unwrap() []error {
	if merr == nil {
		return nil
	}
	return slices.Clone(merr.errors)
}

// Error 返回所有错误用 "; " 连接的字符串。
func (merr *MultiError) Error() string {
	if merr == nil {
		return ""
	}

	buff := _bufferPool.Get().(*bytes.Buffer)
	buff.Reset()

	merr.writeSingleline(buff)

	result := buff.String()
	_bufferPool.Put(buff)
	return result
}

func (merr *MultiError) writeSingleline(w io.Writer) {
	first := true
	for _, item := range merr.errors {
		if first {
			first = false
		} else {
			_, _ = w.Write(_singlelineSeparator)
		}
		_, _ = io.WriteString(w, item.Error())
	}
}

type inspectResult struct {
	Count              int
	Capacity           int
	FirstErrorIdx      int
	ContainsMultiError bool
}

func inspect(errors []error) (res inspectResult) {
	first := true
	for i, err := range errors {
		if err == nil {
			continue
		}

		res.Count++
		if first {
			first = false
			res.FirstErrorIdx = i
		}

		if children, ok := expandMultiError(err); ok {
			res.Capacity += len(children)
			res.ContainsMultiError = true
		} else {
			res.Capacity++
		}
	}
	return
}

func fromSlice(errors []error) error {
	res := inspect(errors)
	switch res.Count {
	case 0:
		return nil
	case 1:
		return errors[res.FirstErrorIdx]
	case len(errors):
		if !res.ContainsMultiError {
			return &MultiError{errors: errors}
		}
	}

	nonNilErrs := make([]error, 0, res.Capacity)
	for _, err := range errors[res.FirstErrorIdx:] {
		if err == nil {
			continue
		}

		// 展平：自家 MultiError 与 stdlib 多错误形态（Unwrap() []error）
		// **递归**展开（#746）——聚合账目按**叶子错误**计，不按「装了几个
		// 容器」计。深度上界 maxFlattenDepth 防成环链。
		nonNilErrs = append(nonNilErrs, flattenErrors(err, 0)...)
	}

	return &MultiError{errors: nonNilErrs}
}

// Append 将两个错误合并为一个。
// 任一为 nil 时返回另一个；都非 nil 时返回聚合后的 MultiError。
// 优化了常见的"反复 Append 到左侧"模式（copy-on-write）。
//
// 展平口径与 fromSlice 单源（pkg#775）：stdlib errors.Join 等实现
// Unwrap() []error 的形态与 *MultiError 同级**递归**展平为叶子——
// 两条快路径也不例外，「何时展平」只取决于入参内容，不再取决于
// 入参类型组合或 copyNeeded 的调用历史（#746 承诺在全路径兑现）。
func Append(left error, right error) error {
	switch {
	case left == nil:
		return right
	case right == nil:
		return left
	}

	if _, ok := right.(*MultiError); !ok {
		if l, ok := left.(*MultiError); ok && !l.copyNeeded.Swap(true) {
			// COW 路径必须先克隆再 append（pkg#237）：l.errors 的 backing array
			// 有余量时 append(l.errors, right) 会写进共享数组——Swap 只挡住了
			// 并发方对同一 *MultiError 的第二次 COW，挡不住并发 fromSlice /
			// Errors() 经其它共享同一数组的 MultiError 读到半写状态。
			// slices.Clone 保证本路径每次写新数组，COW 语义名副其实。
			//
			// pkg#775：right 仍可能是 stdlib 多错误形态——先过 flattenErrors
			// 与 fromSlice 同口径展平再并入（flattenErrors 恒返回新切片，写入
			// 只落在 Clone 出的新数组上，COW / 并发读者语义不变）。left 由本包
			// 构造路径（fromSlice / 快路径①②）产出、恒为已展平形态，故本路径
			// 无需重走 left——该归纳不变式与 fromSlice 重展一遍结果相同。
			errs := append(slices.Clone(l.errors), flattenErrors(right, 0)...)
			return &MultiError{errors: errs}
		} else if !ok {
			// 快路径①：左右都非 *MultiError，但仍可能实现 Unwrap() []error
			// （stdlib Join）——直接转 fromSlice，展平判据单源（pkg#775，
			// 此前原样塞入导致 Errors() 少计、Error() 残留裸换行）。
			return fromSlice([]error{left, right})
		}
	}

	errors := [2]error{left, right}
	return fromSlice(errors[0:])
}
