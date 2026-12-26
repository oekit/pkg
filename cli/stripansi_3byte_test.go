package cli

import (
	"bytes"
	"strings"
	"testing"
)

// TestStripANSIThreeByteEscapes（#875）：三字节转义（charset 指定 ESC ( B /
// ESC ) 0 等）整体剥掉，尾字节不得被当可见字符计宽。
func TestStripANSIThreeByteEscapes(t *testing.T) {
	cases := []struct{ in, want string }{
		{"\x1b(B", ""},
		{"\x1b)0", ""},
		{"\x1b#8", ""},
		{"a\x1b(Bb", "ab"},
		{"\x1b7", ""}, // 两字节转义对照仍正确
	}
	for _, c := range cases {
		if got := stripANSI(c.in); got != c.want {
			t.Errorf("stripANSI(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestTableThreeByteEscapeWidth（#875）：ESC(B 单元格与空串单元格等可见宽度，
// 表格补齐同形、下一列不错位。
func TestTableThreeByteEscapeWidth(t *testing.T) {
	render := func(rows ...[]string) []string {
		tbl := NewTable("k", "v")
		for _, r := range rows {
			tbl.Append(r[0], r[1])
		}
		var b bytes.Buffer
		tbl.Render(&b)
		return strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	}
	got := strings.TrimPrefix(render([]string{"XY", "b"}, []string{"\x1b(B", "c"})[2], "\x1b(B")
	want := render([]string{"XY", "b"}, []string{"", "c"})[2]
	if got != want {
		t.Fatalf("三字节转义单元格补齐错位：got %q, want %q", got, want)
	}
}
