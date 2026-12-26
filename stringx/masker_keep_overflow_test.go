package stringx

import (
	"regexp"
	"strings"
	"testing"
)

// TestMaskerKeepOverflowNoPanic（#871）：Keep 为大正数时 keep*4 回绕不得让
// 长度判据恒真导致 runes[:keep] 越界 panic——等价判据无溢出，整段全量打码。
func TestMaskerKeepOverflowNoPanic(t *testing.T) {
	big := int(1) << 62
	m, err := NewMasker([]Rule{{
		Name: "secret",
		Re:   regexp.MustCompile(`\d+`),
		Keep: big,
	}})
	if err != nil {
		t.Fatalf("NewMasker 拒绝大 Keep: %v", err)
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("大 Keep 下 Mask panic（keep*4 溢出回绕）: %v", r)
		}
	}()
	got := m.Mask("id=12345")
	want := "id=«secret:****»"
	if got != want {
		t.Fatalf("大 Keep 应整段全量打码: got %q, want %q", got, want)
	}

	// 正常边界：命中 8、Keep 2（n == keep*4）保留首尾各 2。
	m2, err := NewMasker([]Rule{{Name: "s", Re: regexp.MustCompile(`\d+`), Keep: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if got := m2.Mask("12345678"); !strings.HasPrefix(got, "12") || !strings.HasSuffix(got, "78") {
		t.Fatalf("n==keep*4 应保留首尾各 2: %q", got)
	}
	if got := m2.Mask("1234567"); got != "«s:****»" {
		t.Fatalf("n<keep*4 应整段全量打码: %q", got)
	}
}
