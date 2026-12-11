package errors

import (
	stderrors "errors"
	"fmt"
	"strings"
	"testing"
)

// #381 回归：panic→error 收编必须保留 error 身份、带栈、带类型信息。
// 本文件同时是全矩阵（concurrency/core/timertask/workflow/bootstrap）消费
// Recovered 的行为契约。

func TestRecovered_NilIsNil(t *testing.T) {
	// 无 panic（recover() 返回 nil）必须返回 nil——defer 惯用法的零开销路径。
	if err := Recovered(nil); err != nil {
		t.Fatalf("Recovered(nil) 应返回 nil, got %v", err)
	}
}

func TestRecovered_ErrorValue_IdentityPreserved(t *testing.T) {
	sentinel := stderrors.New("disk on fire")
	var perr error
	func() {
		defer func() {
			perr = Recovered(recover())
		}()
		panic(sentinel) // 业务侧 panic(err) 的常见形态
	}()

	if perr == nil {
		t.Fatal("Recovered 应把 panic 值收编为非 nil error")
	}
	// error 身份不丢：errors.Is 穿透 PanicError 直达原始错误。
	if !Is(perr, sentinel) {
		t.Fatal("errors.Is 应穿透 PanicError 命中 panic 出去的原始错误")
	}
	var pe *PanicError
	if !As(perr, &pe) {
		t.Fatal("errors.As 应能取回 *PanicError 载体")
	}
	// Error() 文本必须包含 panic 值类型信息。
	if !strings.Contains(perr.Error(), "*errors.errorString") {
		t.Fatalf("Error() 文本应包含 panic 值类型信息, got %q", perr.Error())
	}
	// 栈必须在场且包含 panic 现场帧。
	if len(pe.Stack) == 0 {
		t.Fatal("PanicError.Stack 应非空")
	}
	if !strings.Contains(string(pe.Stack), "TestRecovered_ErrorValue_IdentityPreserved") {
		t.Fatalf("栈应包含 panic 现场帧, got:\n%s", pe.Stack)
	}
}

func TestRecovered_NonErrorValue_TypeInfo(t *testing.T) {
	var perr error
	func() {
		defer func() {
			perr = Recovered(recover())
		}()
		panic("boom string")
	}()

	if perr == nil {
		t.Fatal("非 error panic 值同样应收编为非 nil error")
	}
	want := "panic: string: boom string"
	if perr.Error() != want {
		t.Fatalf("Error() = %q, want %q", perr.Error(), want)
	}
	if Unwrap(perr) != nil {
		t.Fatalf("非 error panic 值 Unwrap 应为 nil, got %v", Unwrap(perr))
	}
}

func TestRecovered_DeferIdiom_WrapsWithErrorIdentity(t *testing.T) {
	sentinel := stderrors.New("task failed")
	// godoc 推荐惯用法的端到端形态：defer + 具名返回值 + %w 再包一层。
	runTask := func() (err error) {
		defer func() {
			if perr := Recovered(recover()); perr != nil {
				err = fmt.Errorf("worker: task panic: %w", perr)
			}
		}()
		panic(sentinel)
	}

	err := runTask()
	if !Is(err, sentinel) {
		t.Fatalf("两层包装后 errors.Is 仍应命中原始错误, got %v", err)
	}
	if !strings.Contains(err.Error(), "worker: task panic:") ||
		!strings.Contains(err.Error(), "panic: *errors.errorString") {
		t.Fatalf("文本应同时含组件前缀与 panic 类型信息, got %q", err.Error())
	}
}

// #527：RecoverTo 一行式 defer 收编的行为契约。

func TestRecoverTo_PanicError_IdentityPreserved(t *testing.T) {
	cases := []struct {
		name    string
		panicV  any
		wantTxt string // Error() 文本必须包含的片段
	}{
		{"error 值", stderrors.New("disk on fire"), "panic: *errors.errorString: disk on fire"},
		{"string 值", "boom string", "panic: string: boom string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := func() (err error) {
				defer RecoverTo(&err)()
				panic(tc.panicV)
			}

			err := run()
			if err == nil {
				t.Fatal("panic 值应收编为非 nil error")
			}
			if err.Error() != tc.wantTxt {
				t.Fatalf("Error() = %q, want %q", err.Error(), tc.wantTxt)
			}
			var pe *PanicError
			if !As(err, &pe) {
				t.Fatal("errors.As 应能取回 *PanicError 载体")
			}
			if len(pe.Stack) == 0 {
				t.Fatal("PanicError.Stack 应非空")
			}
			if !strings.Contains(string(pe.Stack), "TestRecoverTo_PanicError_IdentityPreserved") {
				t.Fatalf("栈应包含 panic 现场帧, got:\n%s", pe.Stack)
			}
		})
	}
}

func TestRecoverTo_ErrorIdentityUnwrap(t *testing.T) {
	sentinel := stderrors.New("task failed")
	run := func() (err error) {
		defer RecoverTo(&err)()
		panic(sentinel)
	}

	err := run()
	if !Is(err, sentinel) {
		t.Fatalf("errors.Is 应穿透 *PanicError 命中 panic 出去的原始错误, got %v", err)
	}
}

func TestRecoverTo_NoPanic_KeepsBusinessError(t *testing.T) {
	// 无 panic 时闭包零动作：已赋的业务错误不被触碰；无业务错误时 err
	// 保持 nil（闭包不会把 nil 写进来）。
	biz := stderrors.New("biz failure")
	runWithBiz := func() (err error) {
		defer RecoverTo(&err)()
		return biz
	}
	if err := runWithBiz(); !Is(err, biz) {
		t.Fatalf("无 panic 时业务错误应原样返回, got %v", err)
	}

	runClean := func() (err error) {
		defer RecoverTo(&err)()
		return nil
	}
	if err := runClean(); err != nil {
		t.Fatalf("正常返回无错误时 err 应为 nil, got %v", err)
	}
}

func TestRecoverTo_DirectAssignment_Overwrites(t *testing.T) {
	// 直接赋值语义（文档写明）：panic 前已赋业务错误，panic 收编结果覆盖它
	// ——对齐 bootstrap 五处现有骨架的 `err = perr` 直赋口径。
	biz := stderrors.New("biz failure")
	sentinel := stderrors.New("task failed")
	run := func() (err error) {
		defer RecoverTo(&err)()
		err = biz
		panic(sentinel)
	}

	err := run()
	var pe *PanicError
	if !As(err, &pe) {
		t.Fatalf("收编结果应覆盖 *errp 为 *PanicError, got %v", err)
	}
	if !Is(err, sentinel) {
		t.Fatalf("覆盖后的 *PanicError 仍应携带 panic 值的 error 身份, got %v", err)
	}
	if Is(err, biz) {
		t.Fatal("panic 前赋的业务错误应已被覆盖（不再直接在链上）")
	}
}

func TestRecoverTo_NilErrp_FailFast(t *testing.T) {
	// 构造期 fail-fast（仓规总则①）：nil errp 在 RecoverTo 调用时立即 panic，
	// 不等到 panic 收编时才炸。
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("nil errp 应在构造期立即 panic")
			}
		}()
		_ = RecoverTo(nil)
	}()
}

func TestRecoverTo_MissingCall_PanicPropagates(t *testing.T) {
	// 误用护栏：漏掉尾括号（defer RecoverTo(&err) 不调用返回闭包）时
	// recover 不生效，panic 照常向上传播——文档 ⚠️ 的可观察后果。
	run := func() (err error) {
		defer RecoverTo(&err) //nolint:staticcheck // SA9010：本用例对象正是「漏掉 () 不调用返回闭包」的误用形态，panic 应照常传播 // ⚠️ 故意漏掉 ()
		panic("boom")
	}

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("漏掉尾括号时 panic 应照常传播（不被收编）")
		}
	}()
	_ = run()
	t.Fatal("panic 应在上一步传播到这里")
}

// ── #470：类型信息读取面（ValueType）────────────────────────────────────────

// valueTypeProbe 是类型名用例的探针（自定义 struct 类型）。
type valueTypeProbe struct{ Code string }

func TestPanicError_ValueType_MatchesErrorTextType(t *testing.T) {
	// 读取面与 Error() 文本里的类型段必须**逐字一致**——同一条 %T 规则。
	// 两处各写一份规则时，文本与读取面就会漂移（#470 的病灶形态）。
	cases := []struct {
		name  string
		value any
	}{
		{"string", "boom"},
		{"int", 42},
		{"struct", valueTypeProbe{Code: "x"}},
		{"error", stderrors.New("disk on fire")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pe := &PanicError{Value: tc.value}
			want := fmt.Sprintf("%T", tc.value)
			if got := pe.ValueType(); got != want {
				t.Fatalf("ValueType() = %q, want %q", got, want)
			}
			text := pe.Error()
			if !strings.Contains(text, want) {
				t.Fatalf("Error() = %q, 文本里应含类型名 %q", text, want)
			}
			// 类型段位置固定："panic: <type>: <value>"——判据锚位置而不是
			// 「含某个字符串」，否则断言会被值文本里的同名片段蒙混过关。
			if !strings.HasPrefix(text, "panic: "+want+": ") {
				t.Fatalf("Error() = %q, 类型段应紧跟 panic: 标记", text)
			}
		})
	}
}

func TestPanicError_ValueType_NilValue(t *testing.T) {
	// nil panic 值：类型名按 fmt 的 %T 口径为 "<nil>"（不 panic、不返回空串）。
	pe := &PanicError{}
	if got, want := pe.ValueType(), "<nil>"; got != want {
		t.Fatalf("ValueType() = %q, want %q", got, want)
	}
}

func TestPanicError_ValueType_ThroughWrapping(t *testing.T) {
	// 读取面必须穿透 %w 包装——调用方拿到的通常是包装后的 error，
	// 读取面若只在裸载体上可用，等于没有。
	pe := &PanicError{Value: "boom"}
	wrapped := fmt.Errorf("outer: %w", pe)
	var got *PanicError
	if !stderrors.As(wrapped, &got) {
		t.Fatal("errors.As 应能穿透 %w 包装取回 *PanicError")
	}
	if want := fmt.Sprintf("%T", "boom"); got.ValueType() != want {
		t.Fatalf("ValueType() = %q, want %q", got.ValueType(), want)
	}
}
