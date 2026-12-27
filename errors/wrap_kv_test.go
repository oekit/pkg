package errors

import (
	stderrors "errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// #292：Wrap 的 kv 此前只有 Error() 文本一个出口——交给 slog/logx 时整串
// kv 退化成 error 字段里的一段文本，不可检索、不可聚合、不可按 key 过滤。
// 本文件钉住结构化出口：Kv（最外层）与 KvFromChain（沿链全量，外层在前）。

func TestKv_OutermostLayer(t *testing.T) {
	base := New("boom")
	err := Wrap(base, "query user", "user_id", 42, "table", "users")

	kv := Kv(err)
	if len(kv) != 4 || kv[0] != "user_id" || kv[1] != 42 || kv[2] != "table" || kv[3] != "users" {
		t.Fatalf("Kv 应原样返回最外层 kv 对, got %#v", kv)
	}

	// 无 kv 的 Wrap：nil（不是空切片，调用方 len 判零即可）
	if got := Kv(Wrap(base, "no context")); got != nil {
		t.Fatalf("无 kv 的 Wrap 应返回 nil, got %#v", got)
	}
	// 非 Wrap 构造的错误：nil
	if got := Kv(base); got != nil {
		t.Fatalf("非 Wrap 错误应返回 nil, got %#v", got)
	}
	if got := Kv(nil); got != nil {
		t.Fatalf("Kv(nil) 应返回 nil, got %#v", got)
	}
}

func TestKvFromChain_AllLayersOuterFirst(t *testing.T) {
	base := New("boom")
	inner := Wrap(base, "hash", "name", "a.txt")             // 内层 kv
	outer := Wrap(inner, "sync dir", "dir", "/srv", "op", 7) // 外层 kv

	kv := KvFromChain(outer)
	wantLen := 6 // 外层 2 对在前，内层 1 对在后
	if len(kv) != wantLen {
		t.Fatalf("KvFromChain 应收集两层共 %d 个元素, got %d: %#v", wantLen, len(kv), kv)
	}
	if kv[0] != "dir" || kv[1] != "/srv" || kv[2] != "op" || kv[3] != 7 ||
		kv[4] != "name" || kv[5] != "a.txt" {
		t.Fatalf("顺序应为外层在前内层在后, got %#v", kv)
	}

	// fmt.Errorf 单 %w 夹在中间：链穿过 fmt 的 wrapError 继续收集
	ef := fmt.Errorf("wrap once: %w", inner)
	if got := KvFromChain(Wrap(ef, "top", "k", "v")); len(got) != 4 || got[0] != "k" {
		t.Fatalf("链上的 fmt 包装错误应被穿透, got %#v", got)
	}
}

func TestKvFromChain_MultiErrorBranchDepthFirst(t *testing.T) {
	left := Wrap(New("l"), "lctx", "side", "left")
	right := Wrap(New("r"), "rctx", "side", "right")
	multi := fmt.Errorf("%w and %w", left, right) // 多 %w：Unwrap() []error
	outer := Wrap(multi, "fanout", "stage", 1)

	kv := KvFromChain(outer)
	// 外层 1 对 + 左分支 1 对 + 右分支 1 对，深度先序
	if len(kv) != 6 || kv[0] != "stage" || kv[2] != "side" || kv[3] != "left" || kv[4] != "side" || kv[5] != "right" {
		t.Fatalf("多分支链应深度先序收集全量 kv, got %#v", kv)
	}
}

func TestKvFromChain_NoKvReturnsNil(t *testing.T) {
	if got := KvFromChain(New("plain")); got != nil {
		t.Fatalf("无 kv 链应返回 nil, got %#v", got)
	}
	if got := KvFromChain(nil); got != nil {
		t.Fatalf("KvFromChain(nil) 应返回 nil, got %#v", got)
	}
}

// KVCarrier 是导出接口：errors.As 可识别携带 kv 的错误（第三方包装体实现
// 同一接口即可参与提取）。
func TestKVCarrier_AsTarget(t *testing.T) {
	err := Wrap(New("boom"), "query user", "user_id", 42)
	var c KVCarrier
	if !As(err, &c) {
		t.Fatalf("errors.As 应能识别 KVCarrier")
	}
	if kv := c.Kv(); len(kv) != 2 || kv[0] != "user_id" {
		t.Fatalf("KVCarrier.Kv = %#v", kv)
	}
	if !strings.Contains(err.Error(), "user_id=42") {
		t.Fatalf("Error() 文本出口保持不变, got %q", err.Error())
	}
}

// ---- #420 回归：链遍历的成环防护与多分支 Cause ----

// cycErr 单分支自指/互指环（A 包 B、B 包 A）。
type cycErr struct {
	next error
	msg  string
}

func (e *cycErr) Error() string { return e.msg }
func (e *cycErr) Unwrap() error { return e.next }

// multiCycErr 多分支互指环（Unwrap() []error 分支指回祖先）。
type multiCycErr struct {
	subs []error
	msg  string
}

func (e *multiCycErr) Error() string   { return e.msg }
func (e *multiCycErr) Unwrap() []error { return e.subs }

func TestKvFromChain_CycleTerminates(t *testing.T) {
	// 单分支环：A → B → A。修复前 walk 的 for e != nil 永久自旋。
	a := &cycErr{msg: "A"}
	b := &cycErr{next: a, msg: "B"}
	a.next = b

	done := make(chan []any, 1)
	go func() {
		done <- KvFromChain(Wrap(a, "outer", "k", "v"))
	}()
	select {
	case kv := <-done:
		if len(kv) != 2 || kv[0] != "k" {
			t.Fatalf("环链 kv 收集 = %v, want [k v]", kv)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("KvFromChain 成环自旋（深度上限失效）")
	}

	// 多分支互指环：修复前无限递归 stack overflow（fatal，进程崩——这里
	// 只要函数能返回就证明防护成立）。
	ma := &multiCycErr{msg: "MA"}
	mb := &multiCycErr{subs: []error{ma, Wrap(a, "branch", "bk", "bv")}, msg: "MB"}
	ma.subs = []error{mb}
	done2 := make(chan []any, 1)
	go func() {
		done2 <- KvFromChain(ma)
	}()
	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		t.Fatal("KvFromChain 多分支成环无限递归")
	}
}

func TestCause_CycleTerminatesAndFollowsMultiBranch(t *testing.T) {
	// 单分支环：修复前后都有上限（#298），基线保持。
	a := &cycErr{msg: "A"}
	b := &cycErr{next: a, msg: "B"}
	a.next = b
	if got := Cause(Wrap(b, "outer")); got == nil {
		t.Fatal("成环链 Cause 必须返回（不得自旋）")
	}

	// 多分支链：Cause 此前只走单分支，到 Unwrap() []error 节点就停——
	// 取不到多分支链的底层 cause。修后取首分支下钻。
	leaf := stderrors.New("leaf-cause")
	m := &multiCycErr{subs: []error{leaf, stderrors.New("second")}, msg: "multi"}
	if got := Cause(Wrap(m, "outer")); !Is(got, leaf) {
		t.Fatalf("Cause 多分支链应下钻到首分支底层, got %v", got)
	}

	// 空多分支链：原样返回。
	empty := &multiCycErr{msg: "empty"}
	if got := Cause(empty); got != error(empty) {
		t.Fatalf("空多分支链 Cause = %v, want 原样返回", got)
	}
}

// TestKv_ReturnsDefensiveCopy（#921）：Kv(err) 返回的切片不得是错误内部
// kv 的引用——调用方原地交换/改写（排序、去重类算法形态）会改写错误自身
// 状态，Error() 文本与后续 Kv() 随之漂移（对齐 #5 MultiError.Errors() 的
// 防御性拷贝纪律）。
func TestKv_ReturnsDefensiveCopy(t *testing.T) {
	const wantErr = "query user: boom user_id=42 op=read"
	err := Wrap(New("boom"), "query user", "user_id", 42, "op", "read")
	if got := err.Error(); got != wantErr {
		t.Fatalf("初始 Error() = %q, want %q", got, wantErr)
	}

	// ① 原地交换（排序算法的常见形态）
	kv := Kv(err)
	kv[0], kv[1] = kv[1], kv[0]
	if got := err.Error(); got != wantErr {
		t.Fatalf("调用方原地交换 kv 后 Error() 漂移: %q", got)
	}
	if got := Kv(err); len(got) != 4 || got[0] != "user_id" || got[1] != 42 {
		t.Fatalf("调用方原地交换后 Kv(err) 被改写: %#v", got)
	}

	// ② 改写元素
	kv2 := Kv(err)
	kv2[0] = "hacked"
	if got := err.Error(); got != wantErr {
		t.Fatalf("调用方改写 kv 元素后 Error() 漂移: %q", got)
	}
	if got := Kv(err); got[0] != "user_id" {
		t.Fatalf("调用方改写元素后 Kv(err) 被改写: %#v", got)
	}

	// ③ KVCarrier 接口口径同样拿到拷贝（errors.As 消费方）
	var c KVCarrier
	if !As(err, &c) {
		t.Fatal("errors.As 应能识别 KVCarrier")
	}
	ckv := c.Kv()
	ckv[0] = "hacked"
	if got := err.Error(); got != wantErr {
		t.Fatalf("经 KVCarrier.Kv() 改写后 Error() 漂移: %q", got)
	}
}
