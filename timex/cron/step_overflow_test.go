package cron

import (
	"testing"
	"time"
)

// #933：步长解析接受完整 uint64 域（splitStep 只拦 0），parseRange 三处
// 步进循环的 `i += step` 对接近 2^64-1 的步长会回绕到 start 之下，回绕后
// 的值仍 <= end ⇒ 把域内低位一并置位，静默产出错误调度计划。
// 修前 "5-10/18446744073709551615" 置位 0..5（应为仅 5），"*/huge" 还置位
// 越界的 bit 0。
func TestParseRange_HugeStepNoWrap(t *testing.T) {
	const huge = "18446744073709551615" // math.MaxUint64
	cases := []struct {
		name     string
		field    string
		min, max uint64
		want     uint64
	}{
		{"阶段范围 a-b/huge 只置起点", "5-10/" + huge, 1, 31, 1 << 5},
		{"单值 N/huge 只置 N", "5/" + huge, 1, 31, 1 << 5},
		{"*/huge 只置 min", "*/" + huge, 1, 12, 1 << 1},
		{"非溢出 a-b/2 正常步进", "5-10/2", 1, 31, 1<<5 | 1<<7 | 1<<9},
		{"非溢出 */15 正常步进", "*/15", 0, 59, 1<<0 | 1<<15 | 1<<30 | 1<<45},
		{"非溢出 N/15 正常步进", "5/15", 0, 59, 1<<5 | 1<<20 | 1<<35 | 1<<50},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := getField(c.field, c.min, c.max)
			if err != nil {
				t.Fatalf("getField(%q): %v", c.field, err)
			}
			if got != c.want {
				t.Errorf("getField(%q) = %#b，期望 %#b", c.field, got, c.want)
			}
		})
	}
}

// #933：dow 范围带极大步长同样只落起点（修前置位 0..5）。
func TestGetDowField_HugeStepNoWrap(t *testing.T) {
	got, err := getDowField("5-7/18446744073709551615")
	if err != nil {
		t.Fatalf("getDowField: %v", err)
	}
	if want := uint64(1 << 5); got != want {
		t.Errorf("getDowField(5-7/huge) = %#b，期望 %#b", got, want)
	}
}

// #933：端到端钉住调度结果——"0 0 0 5-10/huge * *" 修前把 1..4 日一并置位，
// 从 2026-01-01 求值落在 1 月 2 日；修复后应落在 1 月 5 日。
func TestParse_Next_HugeStepSchedule(t *testing.T) {
	s, err := Parse("0 0 0 5-10/18446744073709551615 * *")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)
	want := time.Date(2026, 1, 5, 0, 0, 0, 0, time.Local)
	if got := s.Next(from); !got.Equal(want) {
		t.Fatalf("Next(%v) = %v，期望 %v", from, got, want)
	}
}
