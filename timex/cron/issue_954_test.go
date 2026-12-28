package cron

import (
	"testing"
	"time"
)

// #954 回归：Every 对非正 duration 必须构造期 panic（同包 NewConstantDelaySchedule
// #468 口径），不再静默钳成 1s 固定调度。
func TestEvery_NonPositivePanics(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second, -5 * time.Minute} {
		t.Run(d.String(), func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("Every(%v) 应 panic（非正 duration 是语义错误，不静默钳成 1s）", d)
				}
			}()
			Every(d)
		})
	}
}

// #954 回归：Parse 的 @every 分支对非正 duration 返回 error（解析面 fail-fast）。
func TestParseEvery_NonPositiveIsError(t *testing.T) {
	for _, spec := range []string{"@every 0s", "@every -5m", "@every -1ns"} {
		t.Run(spec, func(t *testing.T) {
			s, err := Parse(spec)
			if err == nil {
				t.Fatalf("Parse(%q) 应返回 error，得到调度 %+v", spec, s)
			}
		})
	}
}

// 对照：正值语义不变（5m 正常、亚秒正值仍钳到 1s、1.5s 截断亚秒到 1s）。
func TestEvery_PositiveSemanticsUnchanged(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		d    time.Duration
		want time.Duration
	}{
		{"5m 正常", 5 * time.Minute, 5 * time.Minute},
		{"500ms 亚秒钳到 1s", 500 * time.Millisecond, time.Second},
		{"1500ms 截断亚秒到 1s", 1500 * time.Millisecond, time.Second},
		{"2s 不变", 2 * time.Second, 2 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := Every(tc.d)
			if got := s.Next(base).Sub(base); got != tc.want {
				t.Fatalf("Every(%v).Next 前进 %v, want %v", tc.d, got, tc.want)
			}
		})
	}
	s, err := Parse("@every 5m")
	if err != nil {
		t.Fatalf("Parse(@every 5m): %v", err)
	}
	if got := s.Next(base).Sub(base); got != 5*time.Minute {
		t.Fatalf("Parse(@every 5m).Next 前进 %v, want 5m", got)
	}
}
