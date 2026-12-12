package panictest

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Capture 是一条 panic 捕获路径：Do 把 value 原样 panic 出去，经该仓生产
// recover 逻辑收编为 error 返回。返回的 error 可以再被 %w 包装——套件经
// [Checks] 的取值闭包穿透包装取回载体。
type Capture struct {
	// Name 是路径名（如 "Recovery"、"RunSafeErr"），用于失败信息定位。
	Name string

	// Do 执行一次真实 panic 并返回收编结果。
	Do func(value any) error
}

// Checks 描述一个仓的 PanicError 载体实现。调用方按仓注入闭包，[Run] 用
// 同一组断言验证所有载体——契约是「调用方可观测语义」，不是实现细节。
//
// 三个载体没有共同的取值方法（Value / Stack 是字段，且 Stack 形态不同），
// 故取值面由调用方以闭包注入；套件只认 [Checks.Value] / [Checks.Stack] /
// [Checks.As] 的可观测结果。
type Checks struct {
	// Name 是载体名（如 "pkg/errors.PanicError"），用于失败信息定位。
	Name string

	// Captures 是待验证的捕获路径，至少一条。
	Captures []Capture

	// New 直接用 panic 值构造载体（不经过真实 panic），用于覆盖 recover()
	// 无法产生的输入（nil 值等）。返回 nil 表示该仓语义下「nil 不是 panic」
	// （errors.Recovered 的约定）。为 nil 时跳过直接构造类检查。
	New func(value any) error

	// Value 从 err（可能被 %w 包装）中取回原始 panic 值。
	Value func(err error) any

	// Stack 从 err（可能被 %w 包装）中取回捕获的栈文本；[]byte 载体由
	// 调用方转 string。无栈返回空串。
	Stack func(err error) string

	// As 用 errors.As 判断 err（可能被 %w 包装）能否还原为具体载体类型。
	As func(err error) bool

	// TextIncludesType 声明 Error() 文本必须包含 panic 值类型（%T）。
	// 这是 pkg/errors.PanicError 的附加承诺；core/chain 的兼容载体只承诺
	// 包含 panic 值文本，不要求类型。
	//
	// concurrency/async 自 v0.49.0 起**也要求类型段**——它的 Error() 文本
	// 与本单源逐字一致（#470 文案面），已声明此钩子；声明后类型段被改回
	// %v 即由本套件逐条捕获路径判红。
	TextIncludesType bool

	// ValueType 从 err（可能被 %w 包装）中取回 panic 值的类型名（%T 口径）。
	//
	// 为 nil 时跳过「类型信息读取面」的检查——该面是 #470 起新增的 additive
	// 面，载体尚未提供它时不算失败（不把新面缺失误判成收编契约破坏）。
	// 提供时必须与 panic 值的 %T **逐字一致**，且穿透 %w 包装保持一致。
	ValueType func(err error) string
}

// Run 对 c 声明的每条捕获路径与直接构造路径执行全套契约检查。失败信息
// 带载体名与路径名，三仓 CI 并行消费时可直接定位漂移方。
func Run(t *testing.T, c Checks) {
	t.Helper()
	name := c.Name
	if name == "" {
		name = "panic carrier"
	}
	c.Name = name
	if c.Value == nil || c.Stack == nil || c.As == nil {
		t.Fatalf("%s: Checks.Value / Stack / As 均为必填闭包", name)
	}
	if len(c.Captures) == 0 {
		t.Fatalf("%s: Checks.Captures 至少需要一条捕获路径", name)
	}
	for _, cp := range c.Captures {
		if cp.Name == "" || cp.Do == nil {
			t.Fatalf("%s: Checks.Captures 中存在空 Name 或 nil Do", name)
		}
		t.Run("capture/"+cp.Name, func(t *testing.T) {
			runCaptureChecks(t, c, cp)
		})
	}
	if c.New != nil {
		t.Run("direct", func(t *testing.T) { runDirectChecks(t, c) })
	}
}

// runCaptureChecks 验证一条真实 panic 捕获路径。
func runCaptureChecks(t *testing.T, c Checks, cp Capture) {
	t.Helper()
	label := c.Name + "/capture/" + cp.Name

	// 文案：error 接口非空、含 "panic:" 与 panic 值文本；同值两次捕获文案
	// 稳定（文案是字符串匹配消费方的兼容面，不得随调用漂移）。
	t.Run("text_stable_and_contains_value", func(t *testing.T) {
		const value = "panictest: boom"
		err := mustCapture(t, label, cp, value)
		requireCarrier(t, label, c, err, value)
		first := safeText(t, label, err)
		requireText(t, label, c, first, value)

		again := mustCapture(t, label, cp, value)
		requireCarrier(t, label, c, again, value)
		if got := safeText(t, label, again); got != first {
			t.Fatalf("%s: 同一 panic 值两次捕获文案不稳定: %q != %q", label, got, first)
		}
	})

	// panic 值是 error：errors.Is 穿透载体命中原始错误，%w 再包一层仍命中。
	t.Run("error_value_identity", func(t *testing.T) {
		sentinel := errors.New("panictest: sentinel")
		err := mustCapture(t, label, cp, sentinel)
		requireCarrier(t, label, c, err, sentinel)
		requireText(t, label, c, safeText(t, label, err), sentinel)
		if !errors.Is(err, sentinel) {
			t.Fatalf("%s: errors.Is 未能穿透载体命中 panic 出去的原始错误: %v", label, err)
		}
		if wrapped := fmt.Errorf("panictest: outer: %w", err); !errors.Is(wrapped, sentinel) {
			t.Fatalf("%s: %%w 再包一层后 errors.Is 丢失原始错误身份: %v", label, wrapped)
		}
	})

	// panic 值是带类型的 error：errors.As 直达原类型（Unwrap 链透传）。
	t.Run("typed_error_as_through_carrier", func(t *testing.T) {
		sentinel := &typedSentinel{code: "x1"}
		err := mustCapture(t, label, cp, sentinel)
		var got *typedSentinel
		if !errors.As(err, &got) || got != sentinel {
			t.Fatalf("%s: errors.As 未穿透载体取回原始 *typedSentinel: %v", label, err)
		}
	})

	// 非 error 的 panic 值不伪造任何错误身份。
	t.Run("non_error_value_has_no_identity", func(t *testing.T) {
		sentinel := errors.New("panictest: unrelated")
		err := mustCapture(t, label, cp, 42)
		requireCarrier(t, label, c, err, 42)
		if errors.Is(err, sentinel) {
			t.Fatalf("%s: 非 error panic 值不得伪造错误身份", label)
		}
	})

	// errors.As 必须穿透单层、双层 %w 包装判定到具体载体类型。
	t.Run("as_through_wrapping", func(t *testing.T) {
		err := mustCapture(t, label, cp, "panictest: wrap")
		if !safeAs(t, label, c, err) {
			t.Fatalf("%s: errors.As 无法把收编结果判定为具体载体", label)
		}
		once := fmt.Errorf("panictest: wrap once: %w", err)
		twice := fmt.Errorf("panictest: wrap twice: %w", once)
		if !safeAs(t, label, c, once) {
			t.Fatalf("%s: errors.As 无法穿透单层 %%w 包装", label)
		}
		if !safeAs(t, label, c, twice) {
			t.Fatalf("%s: errors.As 无法穿透双层 %%w 包装", label)
		}
	})

	// 类型信息读取面（#470 起的新增 additive 面）：载体提供 ValueType
	// 闭包时，类型名必须与 panic 值的 %T 逐字一致，且穿透 %w 包装保持一致。
	//
	// 为什么要有这条：类型信息若只存在于 Error() 文本里，调用方就得正则啃
	// 文案才能按类型判定；而兼容载体的文本里连类型段都没有——类型信息对
	// 调用方彻底失焦。本面把它变成可编程读取的 API。
	if c.ValueType != nil {
		t.Run("value_type_readable", func(t *testing.T) {
			const value = "panictest: type"
			err := mustCapture(t, label, cp, value)
			want := fmt.Sprintf("%T", value)
			if got := safeValueType(t, label, c, err); got != want {
				t.Fatalf("%s: ValueType() = %q, want %q", label, got, want)
			}
			// 带类型的 panic 值：类型名必须是那个具体类型（不是 error 接口）。
			typed := &typedSentinel{code: "t1"}
			errTyped := mustCapture(t, label, cp, typed)
			gotTyped := safeValueType(t, label, c, errTyped)
			if wantTyped := fmt.Sprintf("%T", typed); gotTyped != wantTyped {
				t.Fatalf("%s: ValueType() = %q, want %q", label, gotTyped, wantTyped)
			}
			// 穿透 %w 包装后仍可读（读取面不许因包装失效）。
			wrapped := fmt.Errorf("panictest: outer: %w", err)
			if got := safeValueType(t, label, c, wrapped); got != want {
				t.Fatalf("%s: %%w 包装后 ValueType() = %q, want %q", label, got, want)
			}
		})
	}

	// 栈：非空且是 debug.Stack 形态（"goroutine " 头）。
	t.Run("stack_non_empty", func(t *testing.T) {
		err := mustCapture(t, label, cp, "panictest: stack")
		stack := safeStack(t, label, c, err)
		if strings.TrimSpace(stack) == "" {
			t.Fatalf("%s: 栈为空——载体必须携带捕获时刻的栈", label)
		}
		if !strings.Contains(stack, "goroutine ") {
			t.Fatalf("%s: 栈文本不像 debug.Stack 输出: %q", label, firstLine(stack))
		}
	})

	// panic 值身份：string / int / struct / 非可比较 slice 均须 DeepEqual。
	t.Run("value_identity", func(t *testing.T) {
		cases := []struct {
			name  string
			value any
		}{
			{"string", "panictest: value"},
			{"int", 42},
			{"struct", point{X: 1, Y: 2}},
			{"slice", []int{1, 2, 3}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := mustCapture(t, label, cp, tc.value)
				requireCarrier(t, label, c, err, tc.value)
			})
		}
	})

	// typed-nil 指针：载体不得因 nil 接收者二次 panic，且身份保持。
	// 探针的 Error() 故意解引用接收者——任何跳过 fmt 直接调 Error() 的载体
	// 都会在 safeText 处被抓出（fmt 对 nil 指针的 panic 降级为 "<nil>"）。
	t.Run("typed_nil_pointer", func(t *testing.T) {
		value := any((*typedNilError)(nil))
		err := mustCapture(t, label, cp, value)
		requireCarrier(t, label, c, err, value)
		requireText(t, label, c, safeText(t, label, err), value)
	})

	// nil panic 值：Go 1.21+ 默认 panic(nil) 产出 *runtime.PanicNilError；
	// GODEBUG=panicnil=1 或载体把 nil 当「无 panic」时返回 nil 也是既定语义。
	// 唯一硬约束是不得在收编路径里二次 panic。
	t.Run("nil_panic_value", func(t *testing.T) {
		err := mustCapture(t, label, cp, nil)
		if err == nil {
			return
		}
		if !safeAs(t, label, c, err) {
			t.Fatalf("%s: panic(nil) 已产出非 nil error 但 errors.As 判定失败", label)
		}
		if got := safeValue(t, label, c, err); got == nil {
			t.Fatalf("%s: panic(nil) 产出非 nil 载体却丢失 panic 值（Value=nil）", label)
		}
		text := safeText(t, label, err)
		if text == "" || !strings.Contains(text, "panic:") {
			t.Fatalf("%s: panic(nil) 载体文案异常: %q", label, text)
		}
	})
}

// runDirectChecks 验证不经真实 panic 的直接构造面（nil 输入的主要覆盖点）。
func runDirectChecks(t *testing.T, c Checks) {
	t.Helper()
	label := c.Name + "/direct"

	t.Run("value", func(t *testing.T) {
		const value = "panictest: direct"
		err := mustNew(t, label, c, value)
		requireCarrier(t, label, c, err, value)
		requireText(t, label, c, safeText(t, label, err), value)
		safeStackNonEmpty(t, label, c, err)
	})

	// New(nil)：返回 nil（errors.Recovered 的「nil 不是 panic」语义）或
	// Value 为 nil 的载体都合法；不得二次 panic。
	t.Run("nil_value", func(t *testing.T) {
		err := mustNew(t, label, c, nil)
		if err == nil {
			return
		}
		if !safeAs(t, label, c, err) {
			t.Fatalf("%s: New(nil) 返回非 nil 结果但 errors.As 判定失败", label)
		}
		if got := safeValue(t, label, c, err); got != nil {
			t.Fatalf("%s: New(nil) 载体 Value = %#v, want nil", label, got)
		}
		requireText(t, label, c, safeText(t, label, err), nil)
	})

	t.Run("typed_nil_pointer", func(t *testing.T) {
		value := any((*typedNilError)(nil))
		err := mustNew(t, label, c, value)
		requireCarrier(t, label, c, err, value)
		requireText(t, label, c, safeText(t, label, err), value)
	})
}

// ——— 断言与安全调用辅助（所有失败信息统一带 label）———

// mustCapture 调用捕获路径；捕获路径自身 panic 逃逸即视为「收编失败并在
// recover 里二次 panic」，直接 Fatal。
func mustCapture(t *testing.T, label string, cp Capture, value any) (err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: 捕获 panic 值（%T）时二次 panic: %v", label, value, r)
		}
	}()
	return cp.Do(value)
}

// mustNew 调用直接构造闭包，二次 panic 同样 Fatal。
func mustNew(t *testing.T, label string, c Checks, value any) (err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: New(%T) 时二次 panic: %v", label, value, r)
		}
	}()
	return c.New(value)
}

// requireCarrier 断言 panic 值被收编为可判定、身份保持的非 nil 载体。
func requireCarrier(t *testing.T, label string, c Checks, err error, value any) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: panic 值（%T）被收编为 nil error", label, value)
	}
	if !safeAs(t, label, c, err) {
		t.Fatalf("%s: errors.As 无法把收编结果判定为具体载体: %v", label, err)
	}
	got := safeValue(t, label, c, err)
	if !reflect.DeepEqual(got, value) {
		t.Fatalf("%s: Value = %#v（%T），want %#v（%T）——panic 值身份丢失",
			label, got, got, value, value)
	}
}

// requireText 断言文案非空、含 "panic:" 与 panic 值文本；载体声明了类型
// 承诺时（TextIncludesType）还须含 %T。
func requireText(t *testing.T, label string, c Checks, text string, value any) {
	t.Helper()
	if text == "" {
		t.Fatalf("%s: Error() 文本为空", label)
	}
	if !strings.Contains(text, "panic:") {
		t.Fatalf("%s: Error() 文本缺少 panic: 标记: %q", label, text)
	}
	if want := fmt.Sprint(value); !strings.Contains(text, want) {
		t.Fatalf("%s: Error() 文本不含 panic 值文本 %q: %q", label, want, text)
	}
	if c.TextIncludesType {
		if want := fmt.Sprintf("%T", value); !strings.Contains(text, want) {
			t.Fatalf("%s: Error() 文本不含 panic 值类型 %q: %q", label, want, text)
		}
	}
}

// safeStackNonEmpty 断言直接构造的载体同样携带栈（非空即可，不校形态）。
func safeStackNonEmpty(t *testing.T, label string, c Checks, err error) {
	t.Helper()
	if stack := safeStack(t, label, c, err); strings.TrimSpace(stack) == "" {
		t.Fatalf("%s: 直接构造的载体栈为空", label)
	}
}

func safeText(t *testing.T, label string, err error) (text string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: Error() 在载体上二次 panic: %v", label, r)
		}
	}()
	return err.Error()
}

func safeValue(t *testing.T, label string, c Checks, err error) (value any) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: Checks.Value 二次 panic: %v", label, r)
		}
	}()
	return c.Value(err)
}

func safeStack(t *testing.T, label string, c Checks, err error) (stack string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: Checks.Stack 二次 panic: %v", label, r)
		}
	}()
	return c.Stack(err)
}

func safeValueType(t *testing.T, label string, c Checks, err error) (typeName string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: Checks.ValueType 二次 panic: %v", label, r)
		}
	}()
	return c.ValueType(err)
}

func safeAs(t *testing.T, label string, c Checks, err error) (ok bool) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: Checks.As 二次 panic: %v", label, r)
		}
	}()
	return c.As(err)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// point 是值身份用例的 struct 探针（可比较）。
type point struct {
	X, Y int
}

// typedSentinel 是「panic(err) 带类型哨兵」用例的探针。
type typedSentinel struct{ code string }

func (e *typedSentinel) Error() string { return "panictest: typed sentinel " + e.code }

// typedNilError 是 typed-nil 探针：Error() 故意解引用接收者——nil 接收者上
// 直接调用会 panic，fmt 对 nil 指针的 panic 降级为 "<nil>"。载体若绕过 fmt
// 直接调用 panic 值的 Error()，套件会在 safeText 处抓到二次 panic。
type typedNilError struct{ msg string }

func (e *typedNilError) Error() string { return e.msg }
