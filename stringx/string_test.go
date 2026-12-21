package stringx

import (
	"testing"
	"unicode"
)

// TestKeepFunc：保留命中（方向在调用点自解释，命名对齐 slices.KeepFunc）。
func TestKeepFunc(t *testing.T) {
	pred := func(r rune) bool { return r >= '0' && r <= '9' }
	result := KeepFunc("abc123def456", pred)
	if result != "123456" {
		t.Errorf("KeepFunc() = %v, want %v", result, "123456")
	}
}

// TestDeleteFunc 对偶入口：DeleteFunc=剔除命中。
func TestDeleteFunc(t *testing.T) {
	result := DeleteFunc("abc123def456", func(r rune) bool {
		return r >= '0' && r <= '9'
	})
	if result != "abcdef" {
		t.Errorf("DeleteFunc() = %v, want %v", result, "abcdef")
	}
}

// TestDeleteFunc_ControlChars 钉住 #173 实测事故场景（domain-manage echoSafe）：
// 404 文案回显路径参数的净化——剔除控制字符（该回显面还接收 %00 类输入）。
func TestDeleteFunc_ControlChars(t *testing.T) {
	raw := "ok\x00\x07\r\n\u007f!" // 正常字符夹控制字符
	want := "ok!"
	if got := DeleteFunc(raw, unicode.IsControl); got != want {
		t.Errorf("DeleteFunc(control) = %q, want %q", got, want)
	}
	if got := KeepFunc(raw, func(r rune) bool { return !unicode.IsControl(r) }); got != want {
		t.Errorf("KeepFunc(!control) = %q, want %q", got, want)
	}
}

func TestFirstN(t *testing.T) {
	tests := []struct {
		name     string
		s        string
		n        int
		ellipsis []string
		want     string
	}{
		{"short enough", "hello", 10, nil, "hello"},
		{"with ellipsis", "hello world", 5, []string{"..."}, "hello..."},
		{"exact", "hello", 5, nil, "hello"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FirstN(tt.s, tt.n, tt.ellipsis...); got != tt.want {
				t.Errorf("FirstN() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLastN(t *testing.T) {
	tests := []struct {
		name     string
		s        string
		n        int
		ellipsis []string
		want     string
	}{
		{"short enough", "hello", 10, nil, "hello"},
		{"exact", "hello", 5, nil, "hello"},
		{"keep tail", "hello world", 5, nil, "world"},
		{"with ellipsis", "hello world", 5, []string{"..."}, "...world"},
		{"no ellipsis when untruncated", "hello", 5, []string{"..."}, "hello"},
		{"multibyte keep tail", "世界你好", 2, nil, "你好"},
		{"multibyte with ellipsis", "世界你好", 2, []string{"…"}, "…你好"},
		{"multibyte boundary", "你好world", 5, nil, "world"},
		{"empty", "", 3, nil, ""},
		{"zero keeps nothing", "hello", 0, nil, ""},
		{"zero with ellipsis", "hello", 0, []string{"..."}, "..."},
		{"negative keeps nothing", "hello", -1, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LastN(tt.s, tt.n, tt.ellipsis...); got != tt.want {
				t.Errorf("LastN() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHasEmpty(t *testing.T) {
	if !HasEmpty("a", "", "c") {
		t.Error("HasEmpty() should return true")
	}
	if HasEmpty("a", "b", "c") {
		t.Error("HasEmpty() should return false")
	}
}

func TestNotEmpty(t *testing.T) {
	if !NotEmpty("a", "b", "c") {
		t.Error("NotEmpty() should return true")
	}
	if NotEmpty("a", "", "c") {
		t.Error("NotEmpty() should return false")
	}
}

func TestJoin(t *testing.T) {
	result := Join(',', "a", "b", "c")
	if result != "a,b,c" {
		t.Errorf("Join() = %v, want %v", result, "a,b,c")
	}
}

func TestReverse(t *testing.T) {
	tests := []struct {
		name string
		s    string
		want string
	}{
		{"ascii", "hello", "olleh"},
		{"unicode", "你好", "好你"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Reverse(tt.s); got != tt.want {
				t.Errorf("Reverse() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSubstr(t *testing.T) {
	result, err := Substr("hello world", 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if result != "hello" {
		t.Errorf("Substr() = %v, want %v", result, "hello")
	}
}

func TestTakeOne(t *testing.T) {
	if got := TakeOne("a", "b"); got != "a" {
		t.Errorf("TakeOne() = %v, want a", got)
	}
	if got := TakeOne("", "b"); got != "b" {
		t.Errorf("TakeOne() = %v, want b", got)
	}
}

func TestToCamelCase(t *testing.T) {
	if got := ToCamelCase("Hello"); got != "hello" {
		t.Errorf("ToCamelCase() = %v, want hello", got)
	}
}

func TestJoinWith(t *testing.T) {
	result := JoinWith([]string{"a", "b", "c"}, "-")
	if result != "a-b-c" {
		t.Errorf("JoinWith() = %v, want %v", result, "a-b-c")
	}
}

func TestSplitWith(t *testing.T) {
	result := SplitWith("a,b;c", []string{",", ";"})
	if len(result) != 3 {
		t.Errorf("SplitWith() length = %v, want 3", len(result))
	}
}

func TestSplitByComma(t *testing.T) {
	result := SplitByComma("a,b,c")
	if len(result) != 3 {
		t.Errorf("SplitByComma() length = %v, want 3", len(result))
	}
}

func TestJoinByComma(t *testing.T) {
	result := JoinByComma([]string{"a", "b", "c"})
	if result != "a,b,c" {
		t.Errorf("JoinByComma() = %v, want %v", result, "a,b,c")
	}
}

// TestPluralize_NegativeCount 回归：手写 itoa 对负数返回空串，
// Pluralize(-3, "file") 曾输出 " files"。
func TestPluralize_NegativeCount(t *testing.T) {
	if got := Pluralize(-3, "file"); got != "-3 files" {
		t.Errorf("Pluralize(-3, file) = %q, want %q", got, "-3 files")
	}
}

// TestFirstN_Negative_FullTruncate 钉住 #183：n<0 对齐 Trunc 家族「非法上限=
// 全截断」口径——此前静默返回整串（截断护栏失效，与 LastN 自认的怪癖相反）。
func TestFirstN_Negative_FullTruncate(t *testing.T) {
	if got := FirstN("hello", -1); got != "" {
		t.Fatalf("FirstN(hello,-1) = %q, want \"\"", got)
	}
	if got := FirstN("hello", -1, "…"); got != "…" {
		t.Fatalf("FirstN(hello,-1,…) = %q, want \"…\"", got)
	}
	// n>=0 行为不变
	if got := FirstN("hello", 3); got != "hel" {
		t.Fatalf("FirstN(hello,3) = %q", got)
	}
}

// TestLastN_DocMatchesFirstN 钉住 #264：LastN 的文档声称「与 FirstN 的 n<0
// 有意不同」描述的是 FirstN 修复前（#183 之前）的行为——现两者同口径，
// 文档已修正，本用例把「n<=0 两函数逐字一致」钉成回归防线。
func TestLastN_DocMatchesFirstN(t *testing.T) {
	for _, n := range []int{0, -1, -100} {
		if got, want := FirstN("abcdefghij", n), LastN("abcdefghij", n); got != want {
			t.Errorf("n=%d: FirstN=%q != LastN=%q（文档口径：两者一致）", n, got, want)
		}
		if got, want := FirstN("abcdefghij", n, "..."), LastN("abcdefghij", n, "..."); got != want {
			t.Errorf("n=%d: FirstN(…)=%q != LastN(…)=%q（文档口径：两者一致）", n, got, want)
		}
	}
	if got := LastN("abcdefghij", 3); got != "hij" {
		t.Errorf("LastN(abcdefghij,3) = %q, want \"hij\"", got)
	}
	if got := LastN("abcdefghij", 3, "..."); got != "...hij" {
		t.Errorf("LastN(abcdefghij,3,...) = %q, want \"...hij\"", got)
	}
}

// TestFirstN_EmptyString_ZeroMatrix 钉住 #300：LastN doc 明文「n<=0 与 FirstN
// 同口径——两者不再存在差异」，但 (空串, n==0) 格曾落进 n<0 专门分支与 range
// 循环（循环体零次）的缝隙，返回裸空串——四格矩阵里唯一不带省略号的格子。
func TestFirstN_EmptyString_ZeroMatrix(t *testing.T) {
	if got := FirstN("", 0, "…"); got != "…" {
		t.Errorf("FirstN(\"\",0,…) = %q, want \"…\"（与 LastN 同口径）", got)
	}
	if got := FirstN("", -1, "…"); got != "…" {
		t.Errorf("FirstN(\"\",-1,…) = %q, want \"…\"", got)
	}
	if got := LastN("", 0, "…"); got != "…" {
		t.Errorf("LastN(\"\",0,…) = %q, want \"…\"", got)
	}
	if got := LastN("", -1, "…"); got != "…" {
		t.Errorf("LastN(\"\",-1,…) = %q, want \"…\"", got)
	}
	// 无省略号参数：n<=0 一律空串。
	if got := FirstN("", 0); got != "" {
		t.Errorf("FirstN(\"\",0) = %q, want \"\"", got)
	}
	// 非空串 + n==0 行为不变（此前经循环 i==n 截断点已是省略号形态）。
	if got := FirstN("hello", 0, "…"); got != "…" {
		t.Errorf("FirstN(hello,0,…) = %q, want \"…\"", got)
	}
}

// TestJoinWith_SkipsEmptyElements 钉住 #299：JoinWith 跳过空元素（不占位），
// 与 strings.Join 的占位语义相反——doc 已显式声明该差异，本用例把跳过语义
// 钉成回归防线，防止未来「对齐名字直觉」时静默改口径。
func TestJoinWith_SkipsEmptyElements(t *testing.T) {
	if got := JoinWith([]string{"a", "", "b"}, ","); got != "a,b" {
		t.Errorf("JoinWith([a,\"\",b],,) = %q, want \"a,b\"（空元素被跳过，与 strings.Join 不同——doc 口径）", got)
	}
	if got := JoinWith([]string{"", "", ""}, ","); got != "" {
		t.Errorf("JoinWith(全空,) = %q, want \"\"", got)
	}
	if got := JoinWith([]string{"", "a"}, ","); got != "a" {
		t.Errorf("JoinWith([\"\",a],,) = %q, want \"a\"（无前导分隔符）", got)
	}
	if got := JoinWith([]string{"a", ""}, ","); got != "a" {
		t.Errorf("JoinWith([a,\"\"],,) = %q, want \"a\"（无尾随分隔符）", got)
	}
	// 对照：stdlib 占位语义由 JoinByComma（strings.Join）承担。
	if got := JoinByComma([]string{"a", "", "b"}); got != "a,,b" {
		t.Errorf("JoinByComma([a,\"\",b]) = %q, want \"a,,b\"（stdlib 占位语义）", got)
	}
}

func TestFirstLine(t *testing.T) {
	if got := FirstLine("first\nsecond\nthird"); got != "first" {
		t.Fatalf("取首行: %q", got)
	}
	if got := FirstLine("  padded line\nx"); got != "padded line" {
		t.Fatalf("去首尾空白: %q", got)
	}
	if got := FirstLine("no newline"); got != "no newline" {
		t.Fatalf("无换行整串一行: %q", got)
	}
	if got := FirstLine(""); got != "" {
		t.Fatalf("空串: %q", got)
	}
	if got := FirstLine("trailing spaces  "); got != "trailing spaces" {
		t.Fatalf("尾空白: %q", got)
	}
}
