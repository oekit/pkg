package config

import (
	"reflect"
	"testing"
	"time"
)

// setOf 辅助：构造可写 reflect.Value。
func setOf[T any](t *testing.T) reflect.Value {
	t.Helper()
	return reflect.New(reflect.TypeFor[T]()).Elem()
}

// TestSetFromStringScalars 全类型面：落位值与错误口径双断言。
func TestSetFromStringScalars(t *testing.T) {
	t.Parallel()

	// string：原文写入，不裁剪（口令空白是合法内容）。
	sv := setOf[string](t)
	if err := SetFromString("  padded  ", sv); err != nil {
		t.Fatalf("string: %v", err)
	}
	if sv.String() != "  padded  " {
		t.Fatalf("string 应原文写入: %q", sv.String())
	}

	// bool。
	bv := setOf[bool](t)
	if err := SetFromString("true", bv); err != nil || !bv.Bool() {
		t.Fatalf("bool: err=%v v=%v", err, bv.Bool())
	}
	if err := SetFromString("yes", bv); err == nil {
		t.Fatal("bool 非法值应报错")
	}

	// int 各宽度 + 溢出。
	iv := setOf[int8](t)
	if err := SetFromString("42", iv); err != nil || iv.Int() != 42 {
		t.Fatalf("int8: err=%v v=%v", err, iv.Int())
	}
	if err := SetFromString("300", iv); err == nil {
		t.Fatal("int8 溢出应报错")
	}

	// uint。
	uv := setOf[uint64](t)
	if err := SetFromString("7", uv); err != nil || uv.Uint() != 7 {
		t.Fatalf("uint64: err=%v v=%v", err, uv.Uint())
	}
	if err := SetFromString("-1", uv); err == nil {
		t.Fatal("uint 负值应报错")
	}

	// float。
	fv := setOf[float64](t)
	if err := SetFromString("2.5", fv); err != nil || fv.Float() != 2.5 {
		t.Fatalf("float64: err=%v v=%v", err, fv.Float())
	}

	// Duration：按 DurationType 类型同一性走 ParseDuration（与 int64 同 kind
	// 的分流判据在此实测）。
	dv := setOf[time.Duration](t)
	if err := SetFromString("30s", dv); err != nil || dv.Int() != int64(30*time.Second) {
		t.Fatalf("duration: err=%v v=%v", err, dv.Int())
	}
	if err := SetFromString("30", dv); err == nil {
		t.Fatal("duration 裸数字应报错（须带单位）")
	}
	// 同 kind 的普通 int64 不走 ParseDuration。
	pi64 := setOf[int64](t)
	if err := SetFromString("30", pi64); err != nil || pi64.Int() != 30 {
		t.Fatalf("int64 不应走 ParseDuration: err=%v v=%v", err, pi64.Int())
	}

	// 不支持类型。
	if err := SetFromString("x", setOf[map[string]int](t)); err == nil {
		t.Fatal("map 应报不支持")
	}
}

// TestSetFromStringSlices 切片面：逗号切分、逐元素去空白、空串得空切片。
func TestSetFromStringSlices(t *testing.T) {
	t.Parallel()

	slv := setOf[[]int](t)
	if err := SetFromString("1, 2,3", slv); err != nil {
		t.Fatalf("[]int: %v", err)
	}
	got := slv.Interface().([]int)
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("[]int 落位错: %v", got)
	}

	empty := setOf[[]string](t)
	if err := SetFromString("", empty); err != nil {
		t.Fatalf("空串: %v", err)
	}
	if s := empty.Interface().([]string); len(s) != 0 {
		t.Fatalf("空串应得空切片: %v", s)
	}

	dsl := setOf[[]time.Duration](t)
	if err := SetFromString("1s,2m", dsl); err != nil {
		t.Fatalf("[]duration: %v", err)
	}
	if d := dsl.Interface().([]time.Duration); d[0] != time.Second || d[1] != 2*time.Minute {
		t.Fatalf("[]duration 元素递归解析错: %v", d)
	}

	if err := SetFromString("1,x", setOf[[]int](t)); err == nil {
		t.Fatal("元素解析失败应上抛")
	}
}

// TestDurationTypeIdentity 类型同一性判据本体：DurationType 必须与
// time.Duration 反射类型同一，且与 int64 可区分（core/config 分流的根基）。
func TestDurationTypeIdentity(t *testing.T) {
	t.Parallel()

	if DurationType != reflect.TypeFor[time.Duration]() {
		t.Fatal("DurationType 应与 time.Duration 类型同一")
	}
	if DurationType == reflect.TypeFor[int64]() {
		t.Fatal("DurationType 不应与 int64 混同（同 kind 不同类型）")
	}
	if DurationType.Kind() != reflect.Int64 {
		t.Fatalf("Duration kind 应为 Int64: %v", DurationType.Kind())
	}
}
