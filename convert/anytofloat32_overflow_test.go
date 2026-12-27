package convert

import (
	"encoding/json"
	"math"
	"testing"
)

// #935：AnyToFloat32 对有限但超出 float32 范围的输入曾静默产出 ±Inf，
// 与文档「无法转换返回 0」及同族入口（Str2Float32/BytesToFloat32/AnyToInt32）
// 的越界归零口径劈叉。
func TestAnyToFloat32_FiniteOverflowReturnsZero(t *testing.T) {
	cases := []struct {
		name string
		in   any
	}{
		{"float64 上溢", float64(1e39)},
		{"float64 下溢", float64(-1e39)},
		{"string 上溢", "1e39"},
		{"string 下溢", "-1e39"},
		{"[]byte 上溢", []byte("1e39")},
		{"json.Number 上溢", json.Number("1e39")},
		{"MaxFloat64", math.MaxFloat64},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := AnyToFloat32(c.in); got != 0 {
				t.Errorf("AnyToFloat32(%v(%T)) = %v，期望 0", c.in, c.in, got)
			}
		})
	}
}

// #935：显式 ±Inf/NaN 输入不是窄化溢出，保持原样（与 Str2Float32 一致）；
// 正常可表示值与 Str2Float32 同答案。
func TestAnyToFloat32_PreservesNonOverflow(t *testing.T) {
	if got := AnyToFloat32(math.Inf(1)); !math.IsInf(float64(got), 1) {
		t.Errorf("AnyToFloat32(+Inf) = %v，期望 +Inf", got)
	}
	if got := AnyToFloat32(math.Inf(-1)); !math.IsInf(float64(got), -1) {
		t.Errorf("AnyToFloat32(-Inf) = %v，期望 -Inf", got)
	}
	if got := AnyToFloat32(math.NaN()); !math.IsNaN(float64(got)) {
		t.Errorf("AnyToFloat32(NaN) = %v，期望 NaN", got)
	}
	for _, s := range []string{"3.14", "-2.5", "1e30", "0", "Inf", "NaN"} {
		got, want := AnyToFloat32(s), Str2Float32(s, 0)
		if got != want && !(math.IsNaN(float64(got)) && math.IsNaN(float64(want))) {
			t.Errorf("AnyToFloat32(%q) = %v，与 Str2Float32 的 %v 劈叉", s, got, want)
		}
	}
}
