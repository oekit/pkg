package container

import "testing"

// TestMapNilValueNoPanic（#874）：V 为接口类型时存入 nil 是合法值——Load /
// LoadOrStore / Range / Snapshot / Clear 全部不 panic，并区分「存了 nil」与
// 「不存在」。
func TestMapNilValueNoPanic(t *testing.T) {
	m := NewMap[string, any]()
	m.Store("nil-k", nil)
	if v, ok := m.Load("nil-k"); !ok || v != nil {
		t.Fatalf("Load 存 nil 的键 = (%v, %v), want (nil, true)", v, ok)
	}
	if v, ok := m.Load("missing"); ok || v != nil {
		t.Fatalf("Load 不存在的键 = (%v, %v), want (nil, false)", v, ok)
	}
	if v, loaded := m.LoadOrStore("nil-k2", nil); loaded || v != nil {
		t.Fatalf("LoadOrStore 存 nil = (%v, %v), want (nil, false)", v, loaded)
	}
	if v, loaded := m.LoadOrStore("nil-k2", nil); !loaded || v != nil {
		t.Fatalf("LoadOrStore 二次 = (%v, %v), want (nil, true)", v, loaded)
	}

	seen := map[string]bool{}
	m.Range(func(k string, v any) bool {
		seen[k] = true
		return true
	})
	if !seen["nil-k"] || !seen["nil-k2"] {
		t.Fatalf("Range 未遍历到 nil 值条目: %v", seen)
	}
	snap := m.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("Snapshot 条数 = %d, want 2: %v", len(snap), snap)
	}
	if v, ok := snap["nil-k"]; !ok || v != nil {
		t.Fatalf("Snapshot[nil-k] = (%v, %v), want (nil, true)", v, ok)
	}

	// 接口类型 error 的 nil 同样安全。
	em := NewMap[string, error]()
	em.Store("e", nil)
	if v, ok := em.Load("e"); !ok || v != nil {
		t.Fatalf("error nil Load = (%v, %v), want (nil, true)", v, ok)
	}
	if snap := em.Snapshot(); len(snap) != 1 {
		t.Fatalf("error nil Snapshot = %v", snap)
	}
	em.Range(func(string, error) bool { return true })
	em.Clear()
	if em.Len() != 0 {
		t.Fatalf("Clear 后 Len = %d", em.Len())
	}

	// 接口类型键的 nil 键同样安全。
	km := NewMap[any, int]()
	km.Store(nil, 1)
	if v, ok := km.Load(nil); !ok || v != 1 {
		t.Fatalf("nil 键 Load = (%v, %v), want (1, true)", v, ok)
	}
	if snap := km.Snapshot(); snap[nil] != 1 {
		t.Fatalf("nil 键 Snapshot = %v", snap)
	}
	km.Range(func(any, int) bool { return true })
	km.Clear()
}
