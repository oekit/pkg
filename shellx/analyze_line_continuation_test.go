package shellx

import "testing"

// TestAnalyzeLineContinuationBeforeRedirect（#864）：反斜杠续行后紧跟重定向是
// 合法命令（拼接后即 echo >/tmp/f），不得把空 pending 当 fd 报 ErrBadRedirect。
func TestAnalyzeLineContinuationBeforeRedirect(t *testing.T) {
	src := "echo \\\n>/tmp/f"
	a, err := Analyze(src)
	if err != nil {
		t.Fatalf("Analyze(%q) 失败: %v", src, err)
	}
	if len(a.Segments) != 1 || len(a.Segments[0].Redirects) != 1 {
		t.Fatalf("段/重定向数 = %d/%d, want 1/1", len(a.Segments), len(a.Segments[0].Redirects))
	}
	r := a.Segments[0].Redirects[0]
	if r.Op != ">" || !r.Write || r.Fd != -1 || r.Target.Text != "/tmp/f" {
		t.Fatalf("重定向 = %+v, want Op=> Write=true Fd=-1 Target=/tmp/f", r)
	}
	if got := a.Segments[0].Texts(); len(got) != 1 || got[0] != "echo" {
		t.Fatalf("argv = %v, want [echo]", got)
	}
}
