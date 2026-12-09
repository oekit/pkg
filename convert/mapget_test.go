package convert

import "testing"

// #721：map[string]any 宽松取值家族的判据钉子。重点钉「JSON 往返 double-form」
// （数值=float64、嵌套=map[string]any）与进程内原生形态都能判得到，以及严格
// 形态不兜底、数值形态超集口径、字符串 map 收敛的 Sprint 边界。

func TestMapGetStringStrict(t *testing.T) {
	m := map[string]any{"s": "v", "n": 42, "nil": nil}
	if s, ok := MapGetString(m, "s"); !ok || s != "v" {
		t.Fatalf("原生 string: %q %v", s, ok)
	}
	if _, ok := MapGetString(m, "n"); ok {
		t.Fatalf("非 string 形态不应兜底")
	}
	if _, ok := MapGetString(m, "nil"); ok {
		t.Fatalf("nil 值不算 string")
	}
	if _, ok := MapGetString(m, "missing"); ok {
		t.Fatalf("缺失键不算 string")
	}
	var nilMap map[string]any
	if _, ok := MapGetString(nilMap, "k"); ok {
		t.Fatalf("nil map 安全")
	}
}

func TestMapGetBoolStrict(t *testing.T) {
	m := map[string]any{"b": true, "s": "false", "n": 1}
	if b, ok := MapGetBool(m, "b"); !ok || !b {
		t.Fatalf("原生 bool: %v %v", b, ok)
	}
	if _, ok := MapGetBool(m, "s"); ok {
		t.Fatalf("字符串 \"false\" 不得误判为布尔（严格口径）")
	}
	if _, ok := MapGetBool(m, "n"); ok {
		t.Fatalf("数值 1 不得误判为布尔")
	}
}

func TestMapGetInt64SingleSource(t *testing.T) {
	m := map[string]any{
		"int":     7,
		"float64": float64(7), // JSON 往返形态
		"string":  "7",        // 超集口径（与 AnyToInt64 一致）
		"zero":    0,
		"bad":     "七",
		"nil":     nil,
	}
	for key, want := range map[string]int64{"int": 7, "float64": 7, "string": 7, "zero": 0} {
		if got, ok := MapGetInt64(m, key); !ok || got != want {
			t.Fatalf("MapGetInt64(%q)=%d,%v want %d", key, got, ok, want)
		}
	}
	if _, ok := MapGetInt64(m, "bad"); ok {
		t.Fatalf("非十进制 string 不可转换")
	}
	if got, ok := MapGetInt64(m, "zero"); !ok || got != 0 {
		t.Fatalf("「值恰为零」与「缺失」要分得开: %d %v", got, ok)
	}
	if _, ok := MapGetInt64(m, "missing"); ok {
		t.Fatalf("缺失键不可转换")
	}
}

func TestMapGetIntPlatformClamp(t *testing.T) {
	m := map[string]any{"fit": 7, "over": uint64(1) << 63}
	if got, ok := MapGetInt(m, "fit"); !ok || got != 7 {
		t.Fatalf("fit: %d %v", got, ok)
	}
	if _, ok := MapGetInt(m, "over"); ok {
		t.Fatalf("超出 int 表示范围应按无法转换（对齐 AnyToInt 口径，不回绕）")
	}
}

func TestMapGetStringMap(t *testing.T) {
	m := map[string]any{
		"native": map[string]any{"a": "x", "n": 3, "b": false},
		"direct": map[string]string{"a": "y"},
		"bad":    "not-a-map",
	}
	got := MapGetStringMap(m, "native")
	if got["a"] != "x" || got["n"] != "3" || got["b"] != "false" {
		t.Fatalf("Sprint 兜底收敛: %v", got)
	}
	direct := MapGetStringMap(m, "direct")
	if len(direct) != 1 || direct["a"] != "y" {
		t.Fatalf("map[string]string 透传: %v", direct)
	}
	// 透传必须是副本：改写不污染原值
	direct["a"] = "z"
	if m["direct"].(map[string]string)["a"] != "y" {
		t.Fatalf("返回值污染了原 map")
	}
	if got := MapGetStringMap(m, "bad"); got != nil {
		t.Fatalf("形态不对返回 nil: %v", got)
	}
	if got := MapGetStringMap(nil, "k"); got != nil {
		t.Fatalf("nil map 安全")
	}
}
