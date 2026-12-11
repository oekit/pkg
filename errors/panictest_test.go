package errors_test

import (
	stderrors "errors"
	"testing"

	pkgerrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/errors/panictest"
)

// TestPanicErrorConformance 是契约套件的规范载体自测（正对照）：pkg 的
// errors.Recovered / errors.RecoverTo 两条捕获路径都必须通过 full 套件。
// 若套件本身写错（断言反了、探针不可达），本测试先红。
func TestPanicErrorConformance(t *testing.T) {
	panictest.Run(t, panictest.Checks{
		Name: "pkg/errors.PanicError",
		Captures: []panictest.Capture{
			{
				Name: "Recovered",
				Do: func(value any) (err error) {
					defer func() { err = pkgerrors.Recovered(recover()) }()
					panic(value)
				},
			},
			{
				Name: "RecoverTo",
				Do: func(value any) (err error) {
					defer pkgerrors.RecoverTo(&err)()
					panic(value)
				},
			},
		},
		// Recovered(nil) == nil 是 pkg 的「nil 不是 panic」语义；套件接受
		// nil 与 nil-Value 载体两种既定处置。
		New: pkgerrors.Recovered,
		Value: func(err error) any {
			var pe *pkgerrors.PanicError
			if stderrors.As(err, &pe) {
				return pe.Value
			}
			return nil
		},
		Stack: func(err error) string {
			var pe *pkgerrors.PanicError
			if stderrors.As(err, &pe) {
				return string(pe.Stack)
			}
			return ""
		},
		As: func(err error) bool {
			var pe *pkgerrors.PanicError
			return stderrors.As(err, &pe)
		},
		// 规范载体的附加承诺：Error() 文本含 panic 值类型（%T）。
		TextIncludesType: true,
		// 类型信息读取面（#470）：规范载体提供 ValueType()——类型名可编程读取，
		// 且与 Error() 文本里的类型段同口径（%T）。
		ValueType: func(err error) string {
			var pe *pkgerrors.PanicError
			if stderrors.As(err, &pe) {
				return pe.ValueType()
			}
			return ""
		},
	})
}
