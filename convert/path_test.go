package convert

import (
	"encoding/json"
	"testing"
)

// ===== #738 嵌套路径 =====

func TestMapPath(t *testing.T) {
	m := map[string]any{
		"a": map[string]any{
			"b": map[string]any{
				"c": 42,
				"s": "str",
				"n": nil,
			},
			"num": 7,
		},
		"top": "v",
	}
	cases := []struct {
		name  string
		m     map[string]any
		path  string
		want  any
		wantK bool
	}{
		{"单层", m, "top", "v", true},
		{"两层", m, "a.num", 7, true},
		{"三层", m, "a.b.c", 42, true},
		{"取到 null 值 ok 位仍为真", m, "a.b.n", nil, true},
		{"中间层缺失", m, "x.y", nil, false},
		{"键缺失", m, "a.zzz", nil, false},
		{"中途遇非 map", m, "top.x", nil, false},
		{"空 path", m, "", nil, false},
		{"前导空段", m, ".a", nil, false},
		{"尾部空段", m, "a.", nil, false},
		{"中间空段", m, "a..b", nil, false},
		{"nil map", nil, "a", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MapPath(tc.m, tc.path)
			if got != tc.want || ok != tc.wantK {
				t.Fatalf("MapPath(%v) = (%v, %v), want (%v, %v)", tc.path, got, ok, tc.want, tc.wantK)
			}
		})
	}
}

func TestMapPathString(t *testing.T) {
	m := map[string]any{
		"a": map[string]any{"s": "str", "n": 1, "b": true},
	}
	cases := []struct {
		name  string
		path  string
		want  string
		wantK bool
	}{
		{"命中 string", "a.s", "str", true},
		{"值不是 string", "a.n", "", false},
		{"值是 bool", "a.b", "", false},
		{"缺失", "a.zzz", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MapPathString(m, tc.path)
			if got != tc.want || ok != tc.wantK {
				t.Fatalf("MapPathString(%q) = (%q, %v), want (%q, %v)", tc.path, got, ok, tc.want, tc.wantK)
			}
		})
	}
}

func TestMapPathInt64(t *testing.T) {
	m := map[string]any{
		"a": map[string]any{"i": 42, "f": 3.9, "s": "17", "bad": "x"},
	}
	cases := []struct {
		name  string
		path  string
		want  int64
		wantK bool
	}{
		{"整数", "a.i", 42, true},
		{"浮点截断（对齐 MapGetInt64 口径）", "a.f", 3, true},
		{"数字字符串", "a.s", 17, true},
		{"非数字字符串", "a.bad", 0, false},
		{"缺失", "a.zzz", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MapPathInt64(m, tc.path)
			if got != tc.want || ok != tc.wantK {
				t.Fatalf("MapPathInt64(%q) = (%d, %v), want (%d, %v)", tc.path, got, ok, tc.want, tc.wantK)
			}
		})
	}
}

// ===== #742 float64 档 =====

func TestMapGetFloat64(t *testing.T) {
	cases := []struct {
		name  string
		m     map[string]any
		key   string
		want  float64
		wantK bool
	}{
		{"原生 float64", map[string]any{"k": 1.5}, "k", 1.5, true},
		{"整数形态", map[string]any{"k": 3}, "k", 3, true},
		{"json.Number", map[string]any{"k": json.Number("2.25")}, "k", 2.25, true},
		{"缺失", map[string]any{}, "k", 0, false},
		{"nil 值", map[string]any{"k": nil}, "k", 0, false},
		{"非数值形态", map[string]any{"k": []string{"x"}}, "k", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MapGetFloat64(tc.m, tc.key)
			if got != tc.want || ok != tc.wantK {
				t.Fatalf("MapGetFloat64(%v) = (%v, %v), want (%v, %v)", tc.key, got, ok, tc.want, tc.wantK)
			}
		})
	}
}

// 小数不被静默截断——这正是补 float64 档的根因。
func TestMapGetFloat64_NoSilentTruncation(t *testing.T) {
	got, ok := MapGetFloat64(map[string]any{"price": 1.5}, "price")
	if !ok {
		t.Fatal("MapGetFloat64 应命中 float64 值")
	}
	if got != 1.5 {
		t.Fatalf("MapGetFloat64 把 1.5 截成了 %v（静默截断＝本档要治的病）", got)
	}
}

func TestOptFloat64(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want *float64
	}{
		{"float64", 1.5, ptr(1.5)},
		{"整数", 2, ptr(2.0)},
		{"json.Number", json.Number("2.25"), ptr(2.25)},
		{"nil", nil, nil},
		{"非数值", []string{"x"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := OptFloat64(tc.v)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("OptFloat64(%v) = %v, want nil", tc.v, *got)
				}
				return
			}
			if got == nil {
				t.Fatalf("OptFloat64(%v) = nil, want %v", tc.v, *tc.want)
			}
			if *got != *tc.want {
				t.Fatalf("OptFloat64(%v) = %v, want %v", tc.v, *got, *tc.want)
			}
		})
	}
}

// OptFloat64 与 AnyToFloat64 不得对同一值给出不同结论——
// 这是 convert 家族反复出问题的形态（#255：OptBool(0.5) 判成 &false 而
// AnyToBool(0.5) 为 true）。本测试是那道漂移的钉子。
func TestOptFloat64_MatchesAnyToFloat64(t *testing.T) {
	values := []any{
		nil, true, false, 0, 1, -1, int64(7), uint64(9), 1.5, float32(2.5),
		"1.5", "abc", []byte("2.5"), json.Number("3.25"), json.Number("bad"),
		[]string{"x"}, map[string]any{"a": 1},
	}
	for _, v := range values {
		got := OptFloat64(v)
		want := AnyToFloat64(v)
		if got == nil {
			// 转换不了：AnyToFloat64 的兜底值必须是 0（不得给出非零兜底）。
			if want != 0 {
				t.Fatalf("OptFloat64(%v) = nil 但 AnyToFloat64 = %v（两档结论分叉）", v, want)
			}
			continue
		}
		if *got != want {
			t.Fatalf("OptFloat64(%v) = %v，AnyToFloat64 = %v（两档结论分叉）", v, *got, want)
		}
	}
}

func ptr(f float64) *float64 { return &f }
