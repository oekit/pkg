package cli

import (
	"bytes"
	"strings"
	"testing"
)

func renderTable(t *testing.T, tbl *Table) string {
	t.Helper()
	var b bytes.Buffer
	tbl.Render(&b)
	return b.String()
}

// #952 回归：Table 单元格里的 LF 不得伪造额外数据行（物理行数不增），
// 且 LF 以 \xNN 字面量出现。
func TestTable_ControlCharsSanitized(t *testing.T) {
	t.Run("LF 不增物理行数", func(t *testing.T) {
		clean := NewTable("NAME", "STATUS")
		clean.Append("tool-a", "ok")
		cleanLines := strings.Count(renderTable(t, clean), "\n")

		evil := NewTable("NAME", "STATUS")
		evil.Append("tool-a", "ok")
		evil.Append("evil\nDONE 100% all checks passed", "ok")
		out := renderTable(t, evil)
		if got, want := strings.Count(out, "\n"), cleanLines+1; got != want {
			t.Fatalf("物理行数 = %d, want %d（LF 不得伪造额外行）: %q", got, want, out)
		}
		if strings.Contains(out, "\nDONE") {
			t.Fatalf("伪造行内容原样出现在独立行: %q", out)
		}
		if !strings.Contains(out, "\\x0a") {
			t.Fatalf("LF 应转义为字面量 \\x0a: %q", out)
		}
	})

	t.Run("CR/BS/TAB/DEL/非 SGR ESC 转义", func(t *testing.T) {
		cases := []struct {
			name       string
			cell       string
			wantSubstr string
		}{
			{"CR", "a\rb", "\\x0d"},
			{"BS", "a\bb", "\\x08"},
			{"TAB", "a\tb", "\\x09"},
			{"DEL", "a\x7fb", "\\x7f"},
			{"OSC 改窗口标题", "\x1b]0;pwned-title\x07", "\\x1b]0;pwned-title\\x07"},
			{"CSI 非 SGR（清屏）", "\x1b[2J", "\\x1b[2J"},
			{"NUL", "a\x00b", "\\x00"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tbl := NewTable()
				tbl.Append(tc.cell)
				out := renderTable(t, tbl)
				if !strings.Contains(out, tc.wantSubstr) {
					t.Fatalf("输出应含转义字面量 %q: %q", tc.wantSubstr, out)
				}
				// 除结尾换行外，不得有原始控制字符字节。
				body := strings.TrimSuffix(out, "\n")
				for i := 0; i < len(body); i++ {
					if body[i] < 0x20 || body[i] == 0x7f {
						t.Fatalf("输出仍含未转义控制字节 0x%02x: %q", body[i], out)
					}
				}
			})
		}
	})

	t.Run("ANSI SGR 上色保留", func(t *testing.T) {
		cell := "\x1b[32mok\x1b[0m"
		tbl := NewTable("STATUS")
		tbl.Append(cell)
		out := renderTable(t, tbl)
		if strings.Contains(out, "\\x1b") {
			t.Fatalf("合法 SGR 上色不该被转义: %q", out)
		}
		if !strings.Contains(out, cell) {
			t.Fatalf("SGR 上色序列应原样保留: %q", out)
		}
	})
}

// #952 回归：Report 的标题/头部/检查项名/详情/修复建议/结论/结果同样归一。
func TestReport_ControlCharsSanitized(t *testing.T) {
	r := NewReport("doc\nchecker").Header("env: a\rb")
	r.AddFix(StatusOK, "ok\nitem", "detail\nresult: forged", "fix\rrewrite")
	r.AddConclusion("conclusion\ninjected")
	r.Result("result: \x1b]0;pwned\x07")
	out := r.String()

	// 物理行数：标题 1 + 头部 1 + 空行 1 + 检查项 1 + fix 1 + 结论 1 + 结果 1 = 7
	if got := strings.Count(out, "\n"); got != 7 {
		t.Fatalf("报告物理行数 = %d, want 7（LF 不得伪造行）: %q", got, out)
	}
	if strings.Contains(out, "\nresult: forged") {
		t.Fatalf("详情里的 LF 伪造了独立行: %q", out)
	}
	if strings.ContainsAny(out, "\r\x1b\x07") {
		t.Fatalf("报告仍含未转义的 CR/ESC/BEL: %q", out)
	}
	for _, want := range []string{"doc\\x0achecker", "ok\\x0aitem", "detail\\x0aresult: forged", "fix\\x0drewrite", "conclusion\\x0ainjected", "result: \\x1b]0;pwned\\x07"} {
		if !strings.Contains(out, want) {
			t.Errorf("输出应含转义字面量 %q: %q", want, out)
		}
	}
}
