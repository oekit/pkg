package envx

import (
	"math"
	"os"
	"strings"
	"testing"
)

// Float（#831）：三态语义与 Bool/Int/Duration 一致——未设/空串 → 缺省；
// 非法 → (0, error) 且错误只报变量名不携值；严格解析拒尾部垃圾；拒绝 NaN/Inf。
func TestFloat(t *testing.T) {
	os.Unsetenv("EK_FLOAT_UNSET")
	if got, err := Float("EK_FLOAT_UNSET", 1.5); err != nil || got != 1.5 {
		t.Fatalf("未设时 Float = (%v, %v), want (1.5, nil)", got, err)
	}

	t.Setenv("EK_FLOAT_EMPTY", "")
	if got, err := Float("EK_FLOAT_EMPTY", -2.25); err != nil || got != -2.25 {
		t.Fatalf("空串时 Float = (%v, %v), want (-2.25, nil)", got, err)
	}

	valid := map[string]float64{
		"3.14":    3.14,
		" 0.5 ":   0.5,
		"-1e3":    -1000,
		"+2.5E-1": 0.25,
		"42":      42,
	}
	for raw, want := range valid {
		t.Setenv("EK_FLOAT_OK", raw)
		got, err := Float("EK_FLOAT_OK", 9)
		if err != nil {
			t.Fatalf("Float(%q) 报错: %v", raw, err)
		}
		if got != want {
			t.Fatalf("Float(%q) = %v, want %v", raw, got, want)
		}
	}

	bad := []string{"abc", "0.5abc", "1.2.3", "NaN", "nan", "Inf", "+Inf", "-Inf", "infinity", "--1"}
	for _, raw := range bad {
		t.Setenv("EK_FLOAT_BAD", raw)
		got, err := Float("EK_FLOAT_BAD", 7)
		if err == nil {
			t.Fatalf("Float(%q) 未报错（got=%v）", raw, got)
		}
		if got != 0 {
			t.Fatalf("Float(%q) 非法值应返回 0，实际 %v", raw, got)
		}
		if !strings.Contains(err.Error(), "EK_FLOAT_BAD") {
			t.Fatalf("错误文案应含变量名：%q", err.Error())
		}
		if strings.Contains(err.Error(), raw) && raw != "Inf" && raw != "NaN" {
			t.Fatalf("错误文案不得携值：%q", err.Error())
		}
	}
}

// NaN/±Inf 明确拒绝（文档已声明）。
func TestFloat_RejectsNonFinite(t *testing.T) {
	for _, raw := range []string{"NaN", "Inf", "-Inf"} {
		t.Setenv("EK_FLOAT_NF", raw)
		if got, err := Float("EK_FLOAT_NF", 1); err == nil {
			t.Fatalf("Float(%q) 应拒绝，实际 (%v, nil)", raw, got)
		}
	}
	if math.IsNaN(0) {
		t.Fatal("unreachable")
	}
}
