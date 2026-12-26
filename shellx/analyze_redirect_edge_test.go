package shellx

import "testing"

// TestAnalyzeRedirectTargetProcessSubstitution（#863）：bash 合法的进程替换
// 重定向目标 `> >(cmd)` / `< <(cmd)` 必须解析为动态目标词，而非语法错误。
func TestAnalyzeRedirectTargetProcessSubstitution(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want string
	}{
		{"echo hi > >(cat >> out.txt)", ">(cat >> out.txt)"},
		{"grep x < <(cat list)", "<(cat list)"},
	} {
		a, err := Analyze(tc.src)
		if err != nil {
			t.Fatalf("Analyze(%q) 失败: %v", tc.src, err)
		}
		if len(a.Segments) != 1 || len(a.Segments[0].Redirects) != 1 {
			t.Fatalf("Analyze(%q) 段/重定向数 = %d/%d, want 1/1", tc.src, len(a.Segments), len(a.Segments[0].Redirects))
		}
		r := a.Segments[0].Redirects[0]
		if r.Target.Text != tc.want || !r.Target.Dynamic {
			t.Fatalf("Analyze(%q) 目标 = %+v, want Text=%q Dynamic=true", tc.src, r.Target, tc.want)
		}
		if !a.HasDynamic() {
			t.Fatalf("Analyze(%q) HasDynamic 应为 true", tc.src)
		}
	}
	// 真正的缺失目标仍报 ErrMissingRedirectTarget。
	if _, err := Analyze("echo hi > >"); err != ErrMissingRedirectTarget {
		t.Fatalf("echo hi > > 应报 ErrMissingRedirectTarget, got %v", err)
	}
}
