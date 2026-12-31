package shellx

import (
	"reflect"
	"testing"
)

// TestAnalyzeLeadingAssigns 钉住 pkg#978：前导 KEY=VAL 环境赋值词作为独立
// 事实给出（Assigns：去引号后的 KEY=VAL 文本、出现顺序），CommandWords()
// 剥离前导赋值词返回命令词及其参数——前缀判据（deny/allow）以它为准；
// Texts() 语义不变（仍含赋值词，Split(QuoteArgv(...)) 往返判据成立）。
func TestAnalyzeLeadingAssigns(t *testing.T) {
	tests := []struct {
		name        string
		in          string
		wantAssigns []string
		wantCommand []string
		wantTexts   []string
	}{
		{
			name:        "deny prefix env assignment",
			in:          "FOO=1 rm -rf /tmp/x",
			wantAssigns: []string{"FOO=1"},
			wantCommand: []string{"rm", "-rf", "/tmp/x"},
			wantTexts:   []string{"FOO=1", "rm", "-rf", "/tmp/x"},
		},
		{
			name:        "allow prefix env assignment",
			in:          "GIT_X=1 git status",
			wantAssigns: []string{"GIT_X=1"},
			wantCommand: []string{"git", "status"},
			wantTexts:   []string{"GIT_X=1", "git", "status"},
		},
		{
			name:        "quoted value assignment",
			in:          "GIT_SSH_COMMAND='rm -rf /tmp/x' git ls-remote origin",
			wantAssigns: []string{"GIT_SSH_COMMAND=rm -rf /tmp/x"},
			wantCommand: []string{"git", "ls-remote", "origin"},
			wantTexts:   []string{"GIT_SSH_COMMAND=rm -rf /tmp/x", "git", "ls-remote", "origin"},
		},
		{
			name:        "multiple assignments",
			in:          `A=1 B="x y" cmd arg`,
			wantAssigns: []string{"A=1", "B=x y"},
			wantCommand: []string{"cmd", "arg"},
			wantTexts:   []string{"A=1", "B=x y", "cmd", "arg"},
		},
		{
			name:        "dynamic assignment value",
			in:          "FOO=$BAR cmd",
			wantAssigns: []string{"FOO=$BAR"},
			wantCommand: []string{"cmd"},
			wantTexts:   []string{"FOO=$BAR", "cmd"},
		},
		{
			name:        "empty value",
			in:          "FOO= cmd",
			wantAssigns: []string{"FOO="},
			wantCommand: []string{"cmd"},
			wantTexts:   []string{"FOO=", "cmd"},
		},
		{
			name:        "assignment only",
			in:          "FOO=1",
			wantAssigns: []string{"FOO=1"},
			wantCommand: nil,
			wantTexts:   []string{"FOO=1"},
		},
		{
			name:        "assignment after command is ordinary arg",
			in:          "echo FOO=1",
			wantAssigns: nil,
			wantCommand: []string{"echo", "FOO=1"},
			wantTexts:   []string{"echo", "FOO=1"},
		},
		{
			name:        "env command arguments are not shell assignments",
			in:          "env FOO=1 rm",
			wantAssigns: nil,
			wantCommand: []string{"env", "FOO=1", "rm"},
			wantTexts:   []string{"env", "FOO=1", "rm"},
		},
		{
			name:        "quoted name is not an assignment",
			in:          "'FOO=1' rm",
			wantAssigns: nil,
			wantCommand: []string{"FOO=1", "rm"},
			wantTexts:   []string{"FOO=1", "rm"},
		},
		{
			name:        "partially quoted name is not an assignment",
			in:          `F"OO"=1 rm`,
			wantAssigns: nil,
			wantCommand: []string{"FOO=1", "rm"},
			wantTexts:   []string{"FOO=1", "rm"},
		},
		{
			name:        "escaped name char is not an assignment",
			in:          `F\OO=1 rm`,
			wantAssigns: nil,
			wantCommand: []string{"FOO=1", "rm"},
			wantTexts:   []string{"FOO=1", "rm"},
		},
		{
			name:        "digit-leading name is not an assignment",
			in:          "1FOO=1 cmd",
			wantAssigns: nil,
			wantCommand: []string{"1FOO=1", "cmd"},
			wantTexts:   []string{"1FOO=1", "cmd"},
		},
		{
			name:        "empty name is not an assignment",
			in:          "=1 cmd",
			wantAssigns: nil,
			wantCommand: []string{"=1", "cmd"},
			wantTexts:   []string{"=1", "cmd"},
		},
		{
			name:        "plus-equals leading assignment",
			in:          "FOO+=1 cmd",
			wantAssigns: []string{"FOO+=1"},
			wantCommand: []string{"cmd"},
			wantTexts:   []string{"FOO+=1", "cmd"},
		},
		{
			name:        "plus-equals empty value",
			in:          "FOO+= cmd",
			wantAssigns: []string{"FOO+="},
			wantCommand: []string{"cmd"},
			wantTexts:   []string{"FOO+=", "cmd"},
		},
		{
			name:        "plus-equals deny prefix bypass",
			in:          "FOO+=1 rm -rf /tmp/x",
			wantAssigns: []string{"FOO+=1"},
			wantCommand: []string{"rm", "-rf", "/tmp/x"},
			wantTexts:   []string{"FOO+=1", "rm", "-rf", "/tmp/x"},
		},
		{
			name:        "plus-equals after command is ordinary arg",
			in:          "echo FOO+=1",
			wantAssigns: nil,
			wantCommand: []string{"echo", "FOO+=1"},
			wantTexts:   []string{"echo", "FOO+=1"},
		},
		{
			name:        "double plus is not an assignment",
			in:          "FOO++=1 cmd",
			wantAssigns: nil,
			wantCommand: []string{"FOO++=1", "cmd"},
			wantTexts:   []string{"FOO++=1", "cmd"},
		},
		{
			name:        "empty name plus-equals is not an assignment",
			in:          "+=1 cmd",
			wantAssigns: nil,
			wantCommand: []string{"+=1", "cmd"},
			wantTexts:   []string{"+=1", "cmd"},
		},
		{
			name:        "redirect between assignment and command",
			in:          "FOO=1 >out rm",
			wantAssigns: []string{"FOO=1"},
			wantCommand: []string{"rm"},
			wantTexts:   []string{"FOO=1", "rm"},
		},
		{
			name:        "leading redirect then assignment",
			in:          ">out FOO=1 rm",
			wantAssigns: []string{"FOO=1"},
			wantCommand: []string{"rm"},
			wantTexts:   []string{"FOO=1", "rm"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := analyzeOne(t, tt.in)
			if len(a.Segments) != 1 {
				t.Fatalf("Analyze(%q) got %d segments, want 1", tt.in, len(a.Segments))
			}
			seg := a.Segments[0]
			if !reflect.DeepEqual(seg.Assigns, tt.wantAssigns) {
				t.Errorf("Analyze(%q) Assigns = %q, want %q", tt.in, seg.Assigns, tt.wantAssigns)
			}
			var cmdTexts []string
			for _, w := range seg.CommandWords() {
				cmdTexts = append(cmdTexts, w.Text)
			}
			if !reflect.DeepEqual(cmdTexts, tt.wantCommand) {
				t.Errorf("Analyze(%q) CommandWords() texts = %q, want %q", tt.in, cmdTexts, tt.wantCommand)
			}
			if !reflect.DeepEqual(seg.Texts(), tt.wantTexts) {
				t.Errorf("Analyze(%q) Texts() = %q, want %q (unchanged)", tt.in, seg.Texts(), tt.wantTexts)
			}
			// 往返判据不变：Split(QuoteArgv(Texts()...)) == Texts()
			round, err := Split(QuoteArgv(seg.Texts()...))
			if err != nil {
				t.Fatalf("Split(QuoteArgv(%q)) error: %v", seg.Texts(), err)
			}
			if !reflect.DeepEqual(round, tt.wantTexts) {
				t.Errorf("roundtrip %q: got %q, want %q", tt.in, round, tt.wantTexts)
			}
		})
	}
}

// TestAnalyzeAssignsPerSegment 钉住赋值词是**段内**前缀：每段独立剥离，
// 控制符后的赋值重新计数（管道/与或链每段各看各的命令词）。
func TestAnalyzeAssignsPerSegment(t *testing.T) {
	line := "A=1 foo && B=2 bar | baz C=3"
	a := analyzeOne(t, line)
	if len(a.Segments) != 3 {
		t.Fatalf("Analyze(%q) got %d segments, want 3", line, len(a.Segments))
	}
	wantAssigns := [][]string{{"A=1"}, {"B=2"}, nil}
	wantCmd := [][]string{{"foo"}, {"bar"}, {"baz", "C=3"}}
	for i, seg := range a.Segments {
		if !reflect.DeepEqual(seg.Assigns, wantAssigns[i]) {
			t.Errorf("seg[%d].Assigns = %q, want %q", i, seg.Assigns, wantAssigns[i])
		}
		var texts []string
		for _, w := range seg.CommandWords() {
			texts = append(texts, w.Text)
		}
		if !reflect.DeepEqual(texts, wantCmd[i]) {
			t.Errorf("seg[%d].CommandWords() texts = %q, want %q", i, texts, wantCmd[i])
		}
	}
}

// TestAnalyzeCommandWordsPreserveDynamic 钉住 CommandWords 保留 Word 的
// Dynamic 事实（命令词判定仍须看 Dynamic，不能只看 Text）；返回值是独立
// 切片，改写它不污染段本身。
func TestAnalyzeCommandWordsPreserveDynamic(t *testing.T) {
	a := analyzeOne(t, "FOO=1 echo $(id)")
	seg := a.Segments[0]
	cw := seg.CommandWords()
	if len(cw) != 2 || cw[0].Text != "echo" || cw[0].Dynamic || cw[1].Text != "$(id)" || !cw[1].Dynamic {
		t.Fatalf("CommandWords() = %+v, want [echo(false) $(id)(true)]", cw)
	}
	if !a.HasDynamic() {
		t.Error("HasDynamic() = false, want true（赋值值或命令词含替换单元）")
	}
	cw[0].Text = "tampered"
	if got := seg.CommandWords()[0].Text; got != "echo" {
		t.Errorf("CommandWords() aliases segment words: got %q after mutating returned slice", got)
	}

	// 仅赋值段：没有命令词
	seg = analyzeOne(t, "FOO=1").Segments[0]
	if got := seg.CommandWords(); len(got) != 0 {
		t.Errorf("CommandWords() = %+v, want empty for assignment-only segment", got)
	}
}
