package errors

import (
	stderrors "errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// 本文件是 pkg#775 的钉子测试：Append 全路径（两条快路径 + fromSlice）
// 与 #746 的多错误展平**同口径**——stdlib errors.Join 输入在每条路径上都
// 展平为叶子、Error() 单行、同 left 两次 Append 结构一致（不再受
// copyNeeded 调用历史影响）。
//
// 变异自证：把 errs.go 两条快路径恢复为修复前的「原样塞入」，
// TestAppend_Join_* 三个用例必须全红；还原后全绿（PR 描述附记录）。

// selfLoopErr 是 stdlib 形态的自环多错误：Unwrap() []error 永远返回
// 自身——flattenErrors 必须靠 maxFlattenDepth 上界终止（成环防御回归）。
// calls 记录 Unwrap 被调次数，用于钉住「深度上界生效、不无限递归」。
type selfLoopErr struct {
	calls *int
}

func (e selfLoopErr) Error() string { return "self-loop" }

func (e selfLoopErr) Unwrap() []error {
	*e.calls++
	return []error{e}
}

// leafChain 构造 depth 层嵌套 *MultiError：第 k 层为
// &MultiError{[leaf_k, 第 k+1 层]}，最内层仅含自己的叶子。
// 返回最外层容器与全部叶子错误（leafs[0] 在最外层）。
func leafChain(depth int) (*MultiError, []error) {
	leafs := make([]error, depth)
	for i := range leafs {
		leafs[i] = fmt.Errorf("leaf-%d", i)
	}
	cur := &MultiError{errors: []error{leafs[depth-1]}}
	for k := depth - 2; k >= 0; k-- {
		cur = &MultiError{errors: []error{leafs[k], cur}}
	}
	return cur, leafs
}

// leafTexts 把错误切片逐条取文案，便于结构比对。
func leafTexts(errs []error) []string {
	out := make([]string, len(errs))
	for i, e := range errs {
		out[i] = e.Error()
	}
	return out
}

// TestAppend_Join_FastPathBothPlain 钉住快路径①（左右都非 *MultiError）：
// right（或 left）是 stdlib errors.Join 时同样展平为叶子——#746 的旗舰
// 承诺在该路径此前为假（2 叶、Error() 含裸换行，pkg#775 断言1）。
func TestAppend_Join_FastPathBothPlain(t *testing.T) {
	a, b, c := stderrors.New("A"), stderrors.New("B"), stderrors.New("C")
	join := stderrors.Join(a, b)

	// Join 在右：修复前 2 叶 "C; A\nB"，修复后 3 叶单行。
	m := Append(c, join)
	merr, ok := m.(*MultiError)
	if !ok {
		t.Fatalf("应聚合为 *MultiError，got %T", m)
	}
	errs := merr.Errors()
	if len(errs) != 3 {
		t.Errorf("右 Join 应展平为 3 叶，got %d：%v", len(errs), errs)
	}
	if len(errs) == 3 && (errs[0] != c || errs[1] != a || errs[2] != b) {
		t.Errorf("叶子身份/顺序应为 [C A B]，got %v", leafTexts(errs))
	}
	if got := merr.Error(); got != "C; A; B" {
		t.Errorf("Error() 应为单行 'C; A; B'，got %q", got)
	}
	if strings.Contains(merr.Error(), "\n") {
		t.Errorf("Error() 不得含裸换行，got %q", merr.Error())
	}

	// Join 在左：对称同口径。
	mLeft := Append(join, c)
	mLeftErrs := mLeft.(*MultiError).Errors()
	if len(mLeftErrs) != 3 {
		t.Errorf("左 Join 应展平为 3 叶，got %d：%v", len(mLeftErrs), mLeftErrs)
	}
	if got := mLeft.Error(); got != "A; B; C" {
		t.Errorf("左 Join 的 Error() 应为 'A; B; C'，got %q", got)
	}

	// 左右都是 Join：四叶单行。
	both := Append(join, stderrors.Join(c, stderrors.New("D")))
	if got, want := both.Error(), "A; B; C; D"; got != want {
		t.Errorf("双 Join 应为 %q，got %q", want, got)
	}
	if len(both.(*MultiError).Errors()) != 4 {
		t.Errorf("双 Join 应 4 叶，got %d", len(both.(*MultiError).Errors()))
	}
}

// TestAppend_Join_FastPathCOW 钉住快路径②（left 是未置位 copyNeeded 的
// *MultiError 的 COW 路径）：right 为 stdlib Join 时同样展平——修复前
// COW 克隆原样 append，得 3 叶带换行（pkg#775 断言2 的前半）。
func TestAppend_Join_FastPathCOW(t *testing.T) {
	a, b, c, d := stderrors.New("A"), stderrors.New("B"), stderrors.New("C"), stderrors.New("D")
	left := Append(c, d).(*MultiError) // copyNeeded=false，命中 COW 快路径

	m := Append(left, stderrors.Join(a, b))
	merr, ok := m.(*MultiError)
	if !ok {
		t.Fatalf("应聚合为 *MultiError，got %T", m)
	}
	errs := merr.Errors()
	if len(errs) != 4 {
		t.Errorf("COW 快路径右 Join 应展平为 4 叶，got %d：%v", len(errs), errs)
	}
	if len(errs) == 4 && !slices.Equal(leafTexts(errs), []string{"C", "D", "A", "B"}) {
		t.Errorf("叶子顺序应为 [C D A B]，got %v", leafTexts(errs))
	}
	if got := merr.Error(); got != "C; D; A; B" {
		t.Errorf("Error() 应为单行 'C; D; A; B'，got %q", got)
	}
	if strings.Contains(merr.Error(), "\n") {
		t.Errorf("Error() 不得含裸换行，got %q", merr.Error())
	}
}

// TestAppend_Join_SameLeftTwiceConsistent 钉住 pkg#775 断言2：同一 left、
// 同一输入，两次 Append（第 1 次走 COW 快路径、第 2 次因 copyNeeded 已
// 置位走 fromSlice）结果结构必须一致——修复前 3 叶带换行 vs 4 叶单行分裂。
func TestAppend_Join_SameLeftTwiceConsistent(t *testing.T) {
	a, b, c, d := stderrors.New("A"), stderrors.New("B"), stderrors.New("C"), stderrors.New("D")
	left := Append(c, d).(*MultiError)
	join := stderrors.Join(a, b)

	first := Append(left, join)  // 第 1 次：COW 快路径（置位 copyNeeded）
	second := Append(left, join) // 第 2 次：copyNeeded 已置位 → fromSlice

	firstErrs, ok := first.(*MultiError)
	if !ok {
		t.Fatalf("第 1 次应为 *MultiError，got %T", first)
	}
	secondErrs, ok := second.(*MultiError)
	if !ok {
		t.Fatalf("第 2 次应为 *MultiError，got %T", second)
	}

	gotFirst, gotSecond := firstErrs.Errors(), secondErrs.Errors()
	if len(gotFirst) != 4 {
		t.Errorf("第 1 次应 4 叶（修复前 3 叶带换行），got %d：%v", len(gotFirst), gotFirst)
	}
	if len(gotSecond) != 4 {
		t.Errorf("第 2 次应 4 叶，got %d：%v", len(gotSecond), gotSecond)
	}
	if !slices.Equal(leafTexts(gotFirst), leafTexts(gotSecond)) {
		t.Errorf("同 left 两次 Append 叶子结构必须一致：first=%v second=%v",
			leafTexts(gotFirst), leafTexts(gotSecond))
	}
	if firstErrs.Error() != secondErrs.Error() {
		t.Errorf("同 left 两次 Append 的 Error() 必须一致：first=%q second=%q",
			firstErrs.Error(), secondErrs.Error())
	}
	if got := firstErrs.Error(); got != "C; D; A; B" {
		t.Errorf("结果应为单行 'C; D; A; B'，got %q", got)
	}
}

// TestFromSlice_Join_Flattens 钉住 fromSlice 直连路径：inspect 把
// Unwrap() []error 形态计入 ContainsMultiError，故 `case len(errors)`
// 快返分支不会把 Join 当普通叶子吞掉（#775 复核结论：该分支本就同口径，
// 用例钉住防回退）。
func TestFromSlice_Join_Flattens(t *testing.T) {
	a, b, c := stderrors.New("A"), stderrors.New("B"), stderrors.New("C")

	got := fromSlice([]error{c, stderrors.Join(a, b)})
	merr, ok := got.(*MultiError)
	if !ok {
		t.Fatalf("应为 *MultiError，got %T", got)
	}
	errs := merr.Errors()
	if len(errs) != 3 {
		t.Errorf("fromSlice([c, join]) 应展平为 3 叶，got %d：%v", len(errs), errs)
	}
	if got := merr.Error(); got != "C; A; B" {
		t.Errorf("Error() 应为 'C; A; B'，got %q", got)
	}
}

// TestAppend_SelfLoopUnwrap_Terminates 成环防御回归：Unwrap() []error
// 自环错误进 Append 的每条路径都必须靠 maxFlattenDepth 上界终止——
// 展平成环时不得无限递归（上界失效会栈溢出，本用例随之红）。
// 预期 Unwrap 调用次数有界（快路径①经 fromSlice：inspect 1 次 + 深度
// 0..maxFlattenDepth 各 1 次 = maxFlattenDepth+2；快路径②不走 inspect，
// 少 1 次）。
func TestAppend_SelfLoopUnwrap_Terminates(t *testing.T) {
	c := stderrors.New("C")

	// 快路径①：Join 位换成自环（左右各测一次）。
	calls := 0
	loop := selfLoopErr{calls: &calls}

	rightLoop := Append(c, loop)
	if got := len(rightLoop.(*MultiError).Errors()); got != 2 {
		t.Errorf("自环在右应为 2 叶 [C self-loop]，got %d", got)
	}
	if calls == 0 || calls > maxFlattenDepth+2 {
		t.Errorf("自环展平必须在深度上界内终止：Unwrap 调用 %d 次，上界 %d", calls, maxFlattenDepth+2)
	}
	if got := rightLoop.Error(); got != "C; self-loop" {
		t.Errorf("Error() 应为 'C; self-loop'，got %q", got)
	}

	calls = 0
	loop = selfLoopErr{calls: &calls}
	leftLoop := Append(loop, c)
	if got := len(leftLoop.(*MultiError).Errors()); got != 2 {
		t.Errorf("自环在左应为 2 叶 [self-loop C]，got %d", got)
	}
	if calls == 0 || calls > maxFlattenDepth+2 {
		t.Errorf("自环展平必须在深度上界内终止：Unwrap 调用 %d 次，上界 %d", calls, maxFlattenDepth+2)
	}

	// 快路径②：left 是 *MultiError，right 换成自环。
	calls = 0
	loop = selfLoopErr{calls: &calls}
	left := Append(c, stderrors.New("D")).(*MultiError)
	withLoop := Append(left, loop)
	if got := len(withLoop.(*MultiError).Errors()); got != 3 {
		t.Errorf("COW 快路径自环在右应为 3 叶，got %d", got)
	}
	if calls == 0 || calls > maxFlattenDepth+2 {
		t.Errorf("自环展平必须在深度上界内终止：Unwrap 调用 %d 次，上界 %d", calls, maxFlattenDepth+2)
	}
	if got := withLoop.Error(); got != "C; D; self-loop" {
		t.Errorf("Error() 应为 'C; D; self-loop'，got %q", got)
	}
}

// TestAppend_DeepNesting_DepthCap 深度上界回归（40 层嵌套 > 上界 32）：
// 展平在 maxFlattenDepth 处如实停住——已展开的叶子逐个保留、上界处的
// 容器原样保留不再下钻，errors.Is 仍能穿到最深叶子，Error() 单行。
// 预期叶数：outer 1 + 展开层（深度 0..maxFlattenDepth 共 maxFlattenDepth+1
// 层）+ 上界处未展开容器 1 = maxFlattenDepth+3（40 层链即 35 叶，
// 与 #775 实测记录一致）。
func TestAppend_DeepNesting_DepthCap(t *testing.T) {
	const depth = 40
	chain, leafs := leafChain(depth)
	outer := stderrors.New("outer")

	// right 是 *MultiError → fromSlice 路径。
	m := Append(outer, chain)
	merr, ok := m.(*MultiError)
	if !ok {
		t.Fatalf("应为 *MultiError，got %T", m)
	}
	errs := merr.Errors()

	want := maxFlattenDepth + 3 // outer + 展开叶子 + 上界处容器
	if len(errs) != want {
		t.Fatalf("%d 层嵌套应展平为 %d 叶，got %d：%v", depth, want, len(errs), leafTexts(errs))
	}
	if errs[0] != outer {
		t.Errorf("首叶应为 outer，got %v", errs[0])
	}
	for i := 0; i <= maxFlattenDepth; i++ {
		if errs[1+i] != leafs[i] {
			t.Errorf("第 %d 叶应为 leaf-%d，got %v", 1+i, i, errs[1+i])
		}
	}
	if _, ok := errs[len(errs)-1].(*MultiError); !ok {
		t.Errorf("深度上界处应保留未展开的 *MultiError 容器，got %T", errs[len(errs)-1])
	}
	if strings.Contains(merr.Error(), "\n") {
		t.Errorf("Error() 不得含裸换行，got %q", merr.Error())
	}
	if !stderrors.Is(m, leafs[0]) {
		t.Error("errors.Is 应穿透到最浅叶子 leaf-0")
	}
	if !stderrors.Is(m, leafs[depth-1]) {
		t.Error("errors.Is 应穿透到最深叶子 leaf-39（经上界容器下钻）")
	}

	// left 是深嵌套容器 → COW 快路径：不重展 left（归纳不变式：用户态
	// 拿不到非展平 *MultiError），防御面必须成立——终止、Is 达最深叶、
	// 单行。
	m2 := Append(chain, outer)
	if !stderrors.Is(m2, leafs[depth-1]) {
		t.Error("COW 路径 errors.Is 应穿透到最深叶子")
	}
	if strings.Contains(m2.Error(), "\n") {
		t.Errorf("COW 路径 Error() 不得含裸换行，got %q", m2.Error())
	}
	for _, leaf := range leafs {
		if !strings.Contains(m2.Error(), leaf.Error()) {
			t.Errorf("COW 路径 Error() 应包含全部叶子文案 %q，got %q", leaf.Error(), m2.Error())
			break
		}
	}
}
