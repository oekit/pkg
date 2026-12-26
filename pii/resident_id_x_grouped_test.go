package pii

import (
	"strings"
	"testing"
)

// TestGroupedResidentIDEndingXDetected（#877）：分组分隔符写法 + 校验位 X
// 的 18 位身份证必须归一化折叠并检出，Apply 打码原文不残留。
func TestGroupedResidentIDEndingXDetected(t *testing.T) {
	const id = "11010519491231002X"
	if !validResidentID(id) {
		t.Fatalf("测试前置：%s 应为合法身份证", id)
	}
	const grouped = "110105 19491231 002X"
	if got := normalizeDigits(grouped); got != id {
		t.Fatalf("分组+X 归一化 = %q, want %q", got, id)
	}
	text := "客户证件号: " + grouped + "，请查收"
	spans := Detect(text)
	found := false
	for _, sp := range spans {
		if sp.Kind == KindResidentID {
			found = true
			if got := text[sp.Start:sp.End]; got != grouped {
				t.Fatalf("span 原文 = %q, want %q", got, grouped)
			}
		}
	}
	if !found {
		t.Fatalf("分组+X 结尾身份证未检出: spans=%v", spans)
	}
	out, _ := Apply(SurfaceToolResults, text)
	if strings.Contains(out, id) || strings.Contains(out, grouped) {
		t.Fatalf("Apply 原文放行（完整证件号泄漏）: %q", out)
	}

	// 小写 x 结尾与全角数字混合形态同样覆盖。
	if spans := Detect("110105 19491231 002x"); len(spans) != 1 || spans[0].Kind != KindResidentID {
		t.Fatalf("小写 x 结尾分组形态未检出: %v", spans)
	}
	// 数字校验位对照保持。
	if got := normalizeDigits("110105 19491231 0011"); got != "110105194912310011" {
		t.Fatalf("数字校验位分组折叠回归: %q", got)
	}
	// 17 位数字 + X 连续形态（不分组）仍由正则直接命中。
	if spans := Detect(id); len(spans) != 1 || spans[0].Kind != KindResidentID {
		t.Fatalf("连续 X 结尾身份证回归: %v", spans)
	}
}
