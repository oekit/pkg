package cache

// HashKey 指针按值入摘要（#922）：值相等的指针参数（顶层标量指针、结构体
// 指针字段、切片/map 里的指针、多级指针）必须算出同一个 key；修前按内存
// 地址入摘要 ⇒ 缓存恒 miss。nil 指针写 <nil>、自引用结构断环为 <cycle>；
// 非指针参数的渲染与 fmt %v 逐字节一致（key 不变，兼容性）。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"
)

// hashPtrCfg 含指针字段的「可选参数结构体」形态（*int 表示未设置字段）。
type hashPtrCfg struct {
	N int
	P *int
}

// hashHidden 含未导出字段（指针 + 标量）的结构体：渲染不得经 Interface()
// 读未导出字段（reflect 会 panic），按 Kind 读取。
type hashHidden struct {
	n int
	p *int
}

// hashNode 自引用链表节点（环）。
type hashNode struct {
	V    int
	Next *hashNode
}

// TestHashKey_PointerDereferencedByValue 表驱动钉住「值相等 ⇒ key 相同」/
// 「值不等 ⇒ key 不同」。
func TestHashKey_PointerDereferencedByValue(t *testing.T) {
	a, b := 7, 7         // 两个独立变量：值相等、地址不同
	c := 8               // 不同值
	z := 0               // 零值（用于对照 nil 指针）
	pa, pb := &a, &b     // 一级指针
	ppa, ppb := &pa, &pb // 二级指针
	d1, d2 := 5*time.Second, 5*time.Second
	d3 := 6 * time.Second
	// 自引用环：两个独立但同形的节点。
	na := &hashNode{V: 1}
	na.Next = na
	nb := &hashNode{V: 1}
	nb.Next = nb
	// 自含 map：同样两个独立但同形。
	ma := map[string]any{}
	ma["self"] = ma
	mb := map[string]any{}
	mb["self"] = mb

	tests := []struct {
		name  string
		left  []any
		right []any
		want  bool // key 是否应相同
	}{
		{"结构体指针字段值相等（issue 复现①）", []any{hashPtrCfg{N: 1, P: &a}}, []any{hashPtrCfg{N: 1, P: &b}}, true},
		{"顶层标量指针值相等（issue 复现②）", []any{&a}, []any{&b}, true},
		{"顶层 *struct 对照（issue 复现③）", []any{&hashPtrCfg{N: 1}}, []any{&hashPtrCfg{N: 1}}, true},
		{"二级指针值相等", []any{ppa}, []any{ppb}, true},
		{"结构体非指针字段不同", []any{hashPtrCfg{N: 1, P: &a}}, []any{hashPtrCfg{N: 2, P: &a}}, false},
		{"指针所指值不同", []any{&a}, []any{&c}, false},
		{"结构体指针字段所指值不同", []any{hashPtrCfg{N: 1, P: &a}}, []any{hashPtrCfg{N: 1, P: &c}}, false},
		{"nil 指针 != 指向零值的指针", []any{(*int)(nil)}, []any{&z}, false},
		{"nil 指针同形", []any{(*int)(nil)}, []any{(*int)(nil)}, true},
		{"结构体 nil 指针字段 == nil 指针字段", []any{hashPtrCfg{N: 1}}, []any{hashPtrCfg{N: 1, P: nil}}, true},
		{"切片元素指针值相等", []any{[]*int{&a, &b}}, []any{[]*int{&b, &a}}, true},
		{"切片元素指针值不同", []any{[]*int{&a}}, []any{[]*int{&c}}, false},
		{"map 值指针值相等", []any{map[string]*int{"p": &a}}, []any{map[string]*int{"p": &b}}, true},
		{"map 值指针值不同", []any{map[string]*int{"p": &a}}, []any{map[string]*int{"p": &c}}, false},
		{"map 键指针值相等", []any{map[*int]string{&a: "x"}}, []any{map[*int]string{&b: "x"}}, true},
		{"接口字段持指针值相等", []any{struct{ X any }{X: &a}}, []any{struct{ X any }{X: &b}}, true},
		{"未导出指针字段值相等", []any{hashHidden{n: 3, p: &a}}, []any{hashHidden{n: 3, p: &b}}, true},
		{"未导出指针字段值不同", []any{hashHidden{n: 3, p: &a}}, []any{hashHidden{n: 3, p: &c}}, false},
		{"同一指针在 DAG 中重复出现（非环）", []any{struct{ A, B *int }{&a, &a}}, []any{struct{ A, B *int }{&b, &b}}, true},
		{"Stringer 指针（time.Duration）值相等", []any{&d1}, []any{&d2}, true},
		{"Stringer 指针（time.Duration）值不同", []any{&d1}, []any{&d3}, false},
		{"time.Time 值相等", []any{time.Unix(100, 0).UTC()}, []any{time.Unix(100, 0).UTC()}, true},
		{"time.Time 值不同", []any{time.Unix(100, 0).UTC()}, []any{time.Unix(101, 0).UTC()}, false},
		{"自引用指针结构：终止且同形同键", []any{na}, []any{nb}, true},
		{"自引用指针结构：V 不同则键不同", []any{na}, []any{(&hashNode{V: 2, Next: &hashNode{V: 2}})}, false},
		{"自引用 map：终止且同形同键", []any{ma}, []any{mb}, true},
	}
	if &a == &b {
		t.Fatal("测试前提不成立：a 与 b 必须是不同地址的两个变量")
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := HashKey("p", tt.left...)
			r := HashKey("p", tt.right...)
			if got := l == r; got != tt.want {
				t.Fatalf("HashKey 相同=%v, want %v: left=%s right=%s", got, tt.want, l, r)
			}
		})
	}
}

// TestHashKeyValueRenderingMatchesFmtForNonPointers 兼容性护栏：非指针参数的
// 摘要输入文本与旧实现 fmt %v 逐字节一致（含 nil 哨兵）、且 int 与 string
// 的旧碰撞护栏仍在（#146）。
func TestHashKeyValueRenderingMatchesFmtForNonPointers(t *testing.T) {
	tests := []struct {
		name string
		arg  any
	}{
		{"nil", nil},
		{"string", "a:b"},
		{"int", 42},
		{"negative int", -7},
		{"uint", uint(3)},
		{"uintptr", uintptr(10)},
		{"bool", true},
		{"float64", 1.5},
		{"float32", float32(1.5)},
		{"complex", complex(1, 2)},
		{"slice", []int{1, 2, 3}},
		{"empty slice", []int(nil)},
		{"array", [2]string{"a", "b"}},
		{"string map", map[string]int{"b": 2, "a": 1}},
		{"struct", struct {
			X int
			Y string
		}{1, "z"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := hashArgValue(tt.arg), fmt.Sprintf("%v", tt.arg); got != want {
				t.Fatalf("非指针参数渲染与 fmt %%v 不一致（会改变既有 key）: got %q want %q", got, want)
			}
		})
	}

	// 固定向量："p", "a", 1 的摘要输入必须是 "6:string1:a3:int1:1"（与旧
	// 实现逐字节一致），key 不因 #922 改动。
	h := sha256.New()
	fmt.Fprintf(h, "%d:%s%d:%s", len("string"), "string", len("a"), "a")
	fmt.Fprintf(h, "%d:%s%d:%s", len("int"), "int", len("1"), "1")
	want := "p:" + hex.EncodeToString(h.Sum(nil))[:16]
	if got := HashKey("p", "a", 1); got != want {
		t.Fatalf("非指针参数组的 key 应保持不变: got %s want %s", got, want)
	}
}
