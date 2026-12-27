package pathx

import "testing"

// TestSanitizeRel_RejectsNUL（#920）：issue 复现表——路径清洗器对 NUL 字节
// 与绝对路径同一档拒绝，两档同判，输出不得携带 NUL。下游按 C 字符串语义
// 消费清洗值时在 NUL 截断："..\x00/x" 变成 ".."，越过段级 ".." 判定打开
// 父目录；无 NUL 的 "..x/x" 是合法文件名段，语义不同，保持放行。
func TestSanitizeRel_RejectsNUL(t *testing.T) {
	rejected := []struct{ name, in string }{
		{"dotdot + nul 段", "..\x00/x"},
		{"普通段夹 nul", "src\x00/main.go"},
		{"尾部 nul", "report.txt\x00"},
		{"裸 nul", "\x00"},
		{"nul 在抵消段", "a/\x00/../b"},
	}
	for _, c := range rejected {
		t.Run(c.name, func(t *testing.T) {
			if got, ok := SanitizeRel(c.in); ok || got != "" {
				t.Errorf("SanitizeRel(%q) = (%q, %v), want (\"\", false)", c.in, got, ok)
			}
			if got, ok := SanitizeRelStrict(c.in); ok || got != "" {
				t.Errorf("SanitizeRelStrict(%q) = (%q, %v), want (\"\", false)", c.in, got, ok)
			}
		})
	}
	// 对照：无 NUL 的 "..x/x" 走既有放行路径（不得因本修复误伤）。
	if got, ok := SanitizeRel("..x/x"); !ok || got != "..x/x" {
		t.Errorf("SanitizeRel(\"..x/x\") = (%q, %v), want (\"..x/x\", true)", got, ok)
	}
}

// TestIsSafeFileName_RejectsNUL（#920）：单段文件名判定经 SanitizeRelStrict
// 同一闸门继承 NUL 拒绝——"..\x00" 在 C 字符串语义下就是 ".."。
func TestIsSafeFileName_RejectsNUL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"dotdot + nul", "..\x00", false},
		{"nul only", "\x00", false},
		{"nul inside", "a\x00b.txt", false},
		{"tail nul", "report.txt\x00", false},
		{"plain name contrast", "report.txt", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsSafeFileName(c.in); got != c.want {
				t.Errorf("IsSafeFileName(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}
