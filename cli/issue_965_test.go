package cli

import (
	"bytes"
	"strings"
	"testing"
)

// splitlinesLike 模拟 Python str.splitlines / ECMAScript LineTerminator 的
// 行边界口径：LF、CR、NEL(U+0085)、LS(U+2028)、PS(U+2029)。
func splitlinesLike(s string) int {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	n := 0
	cur := false
	for _, r := range s {
		switch r {
		case '\n', '\r', 0x0085, 0x2028, 0x2029:
			n++
			cur = false
		default:
			cur = true
		}
	}
	if cur {
		n++
	}
	return n
}

// #965 回归钉：Unicode 行分隔符（U+0085/U+2028/U+2029）与 C1 控制字符
// （U+0080–U+009F，含 U+009B CSI）必须被转义，不得原样穿过。
func TestSanitizeControl_UnicodeLineSeparators(t *testing.T) {
	cases := []struct {
		name       string
		cell       string
		wantSubstr string
	}{
		{"NEL U+0085", "a\u0085b", `\x85`},
		{"LS U+2028", "a\u2028b", `\u2028`},
		{"PS U+2029", "a\u2029b", `\u2029`},
		{"C1 CSI U+009B", "\u009b31mRED", `\x9b`},
		{"C1 U+0080", "a\u0080b", `\x80`},
		{"C1 U+009F", "a\u009fb", `\x9f`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeControl(tc.cell)
			if !strings.Contains(got, tc.wantSubstr) {
				t.Fatalf("sanitizeControl(%q) = %q, want 含 %q", tc.cell, got, tc.wantSubstr)
			}
			for _, r := range []rune{0x0080, 0x0085, 0x009b, 0x009f, 0x2028, 0x2029} {
				if strings.ContainsRune(got, r) {
					t.Fatalf("sanitizeControl(%q) 仍含原始码点 U+%04X: %q", tc.cell, r, got)
				}
			}
		})
	}
}

// #965 端到端：Report 含三个 Unicode 行分隔符载荷时，按 splitlines 口径的
// 物理行数与同结构无载荷对照一致（每个载荷不得把一条数据行拆成两行）。
func TestReport_UnicodeLineSeparatorsDoNotAddLines(t *testing.T) {
	clean := NewReport("doctor")
	clean.Add("WARN", "cellNEL", "line1line2")
	clean.Add("WARN", "cellLS", "line1line2")
	clean.Add("WARN", "cellPS", "line1line2")
	cleanLines := splitlinesLike(clean.String())

	evil := NewReport("doctor")
	evil.Add("WARN", "cellNEL", "line1\u0085line2")
	evil.Add("WARN", "cellLS", "line1\u2028line2")
	evil.Add("WARN", "cellPS", "line1\u2029line2")
	out := evil.String()
	if got := splitlinesLike(out); got != cleanLines {
		t.Fatalf("splitlines 行数 = %d, want %d（Unicode 行分隔符不得拆行）:\n%s", got, cleanLines, out)
	}
}

// #965 可见文本与非 C1 多字节文本必须原样保留（防误伤）。
func TestSanitizeControl_PreservesVisibleUnicode(t *testing.T) {
	for _, s := range []string{
		"",
		"plain ascii",
		"中文报表 ✓",
		"emoji 😀 ok",
		"\u00a0nbsp\u200bzwsp",
		"\x1b[32mok\x1b[0m",
		"\x1b(B",
	} {
		if got := sanitizeControl(s); got != s {
			t.Errorf("sanitizeControl(%q) = %q, want 原样", s, got)
		}
	}
}

// #965 Table 单元格同口径：含 U+2028 的单元格不增加物理行，且转义为字面量。
func TestTable_UnicodeLineSeparators(t *testing.T) {
	tbl := NewTable("NAME", "STATUS")
	tbl.Append("evil\u2028DONE 100% all checks passed", "ok")
	var b bytes.Buffer
	tbl.Render(&b)
	out := b.String()
	clean := NewTable("NAME", "STATUS")
	clean.Append("evilDONE 100% all checks passed", "ok")
	var cb bytes.Buffer
	clean.Render(&cb)
	wantLines := splitlinesLike(cb.String())
	if got := splitlinesLike(out); got != wantLines {
		t.Fatalf("物理行数 = %d, want %d（U+2028 不得拆行）: %q", got, wantLines, out)
	}
	if !strings.Contains(out, `\u2028`) {
		t.Fatalf("U+2028 应转义为字面量 \\u2028: %q", out)
	}
}
