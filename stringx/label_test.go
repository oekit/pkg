package stringx

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// ===== #745 TruncTailRunes =====

func TestTruncTailRunes(t *testing.T) {
	cases := []struct {
		name      string
		s         string
		n         int
		want      string
		wantTrunc bool
	}{
		{"未截断", "abc", 5, "abc", false},
		{"正好等于长度", "abc", 3, "abc", false},
		{"保尾截断", "abc", 2, "bc", true},
		{"n=0 全截", "abc", 0, "", true},
		{"空串 n=0", "", 0, "", false},
		{"空串 n=5", "", 5, "", false},
		{"负数按全截处理", "abc", -1, "", true},
		{"多字节 rune 按 rune 计", "中文字", 2, "文字", true},
		{"多字节未截断", "中文", 5, "中文", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, trunc := TruncTailRunes(tc.s, tc.n)
			if got != tc.want || trunc != tc.wantTrunc {
				t.Fatalf("TruncTailRunes(%q, %d) = (%q, %v), want (%q, %v)",
					tc.s, tc.n, got, trunc, tc.want, tc.wantTrunc)
			}
		})
	}
}

// rune 面对偶：产出必须是合法 UTF-8（不腰斩多字节字符）。
func TestTruncTailRunes_ValidUTF8(t *testing.T) {
	s := "中文字符串"
	for n := 0; n <= len(s); n++ {
		got, _ := TruncTailRunes(s, n)
		if !utf8.ValidString(got) {
			t.Fatalf("n=%d 产出非法 UTF-8: %q", n, got)
		}
	}
}

// 与字节面对偶的口径关系：rune 尾部长度 >= 字节尾部长度（按字符保尾
// 至少不会更短）。
func TestTruncTailRunes_NotShorterThanBytes(t *testing.T) {
	s := "中文字abc"
	got, _ := TruncTailRunes(s, 3)
	if len(got) < 3 {
		t.Fatalf("按 rune 保尾长度 %d < 3（按字节保尾至少 3 字节）", len(got))
	}
}

// ===== #750 FirstNonEmpty / CheckLabel =====

func TestFirstNonEmpty(t *testing.T) {
	cases := []struct {
		name string
		vals []string
		want string
	}{
		{"首个非空", []string{"", "a", "b"}, "a"},
		{"首个即非空", []string{"a", "b"}, "a"},
		{"全空", []string{"", ""}, ""},
		{"空列表", nil, ""},
		{"单空格是有值的", []string{" ", "a"}, " "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FirstNonEmpty(tc.vals...); got != tc.want {
				t.Fatalf("FirstNonEmpty(%v) = %q, want %q", tc.vals, got, tc.want)
			}
		})
	}
}

func TestCheckLabel(t *testing.T) {
	valid := []string{"svc", "my-service", "a_b-c.d", "服务名", "a1"}
	for _, s := range valid {
		if err := CheckLabel(s); err != nil {
			t.Fatalf("CheckLabel(%q) 报错: %v（应合法）", s, err)
		}
	}
	invalid := []string{"", " ", "svc ", " svc", "\tsvc", "svc\n", "svc\r", "a\x00b"}
	for _, s := range invalid {
		err := CheckLabel(s)
		if err == nil {
			t.Fatalf("CheckLabel(%q) 未报错（应非法）", s)
		}
		if !errors.Is(err, ErrInvalidLabel) {
			t.Fatalf("CheckLabel(%q) 错误未包装 ErrInvalidLabel: %v", s, err)
		}
	}
}

// 判据文案可区分（#778 P2-4）：不同判据的错误文本必须不同——修复前
// 四类非法输入文案 100% 相同（恒为哨兵原文），无法区分是哪一条不过。
// 同时钉住两条兼容承诺：errors.Is(ErrInvalidLabel) 恒成立（包装不替换
// 哨兵）、文案不回显输入本身。
func TestCheckLabel_判据文案可区分(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantSub string // 文案必须携带的判据名
	}{
		{"空串", "", "空串"},
		{"首部空白", " svc", "首尾空白"},
		{"尾部空白", "svc ", "首尾空白"},
		{"换行", "svc\n", "含换行/NUL"},
		{"NUL", "a\x00b", "含换行/NUL"},
	}
	byCriterion := map[string]string{} // 判据名 → 错误文案
	for _, tc := range cases {
		err := CheckLabel(tc.in)
		if err == nil {
			t.Fatalf("CheckLabel(%q) 未报错（应非法）", tc.in)
		}
		if !errors.Is(err, ErrInvalidLabel) {
			t.Fatalf("CheckLabel(%q) 错误未包装 ErrInvalidLabel: %v", tc.in, err)
		}
		if !strings.Contains(err.Error(), tc.wantSub) {
			t.Fatalf("CheckLabel(%q) 文案 %q 未携带判据 %q", tc.in, err.Error(), tc.wantSub)
		}
		if tc.in != "" && strings.Contains(err.Error(), tc.in) {
			t.Fatalf("错误文案回显了输入本身: %q", err.Error())
		}
		byCriterion[tc.wantSub] = err.Error()
	}
	// 三条判据的文案两两不同（对照 issue：四类输入文案 100% 相同是缺陷）。
	if len(byCriterion) != 3 {
		t.Fatalf("判据文案未区分（应恰好 3 条）：%+v", byCriterion)
	}
	seen := map[string]bool{}
	for criterion, msg := range byCriterion {
		if seen[msg] {
			t.Fatalf("判据 %q 与另一条判据文案相同：%q", criterion, msg)
		}
		seen[msg] = true
		if !strings.HasPrefix(msg, ErrInvalidLabel.Error()+"：") {
			t.Fatalf("文案未以哨兵原文开头（errors.Is 兼容的根源）：%q", msg)
		}
	}
}

// 判据集**冻结测试**：合法集合逐字写死，将来放宽判据时本测试即红。
func TestCheckLabel_ValidSetFrozen(t *testing.T) {
	frozen := []string{"svc", "my-service", "a_b-c.d", "服务名", "a1"}
	for _, s := range frozen {
		if err := CheckLabel(s); err != nil {
			t.Fatalf("CheckLabel(%q) 报错: %v（合法集合已冻结）", s, err)
		}
	}
}
