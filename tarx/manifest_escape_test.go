package tarx

// 清单名字转义（#914）：名字含换行/反斜杠的合法 unix 目录树，Write +
// VerifyManifest 自证闭环必须成立；清单行按 GNU sha256sum 转义协议写出
// （行首 `\` 前缀 + `\\`/`\n` 转义），不含这两类字符的名字形态不变。

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 固定一个合法 hex 摘要用于行形态断言（parse 只查 hex 形态，内容无关）。
const testHash = "d4e4877bac978b7952f0d544fc52ebff5411d351d129f1f056fa43f11da9af2b"

// TestManifestLine_EscapingLineFormat 钉住 GNU 转义协议的行形态与 parse 往返：
//   - 含换行/反斜杠：行首 `\`、名字里 `\\`/`\n`（不再有裸换行，不会劈行）；
//   - 不含：与旧格式逐字节一致（`<hex>  <name>`）；
//   - 换行以外控制字符（如 \r）不转义——GNU 只认 `\\` 与 `\n`，放宽会破坏
//     `sha256sum -c` 兼容。
func TestManifestLine_EscapingLineFormat(t *testing.T) {
	tests := []struct {
		name     string
		entry    string
		escaped  bool
		wantName string // 清单里的名字部分（转义后字面量）
	}{
		{"普通名字", "a.txt", false, "a.txt"},
		{"目录内普通名字", "sub/b.txt", false, "sub/b.txt"},
		{"含换行", "we\nird.txt", true, `we\nird.txt`},
		{"含反斜杠", `back\slash.txt`, true, `back\\slash.txt`},
		{"同时含换行与反斜杠", "a\\b\nc.txt", true, `a\\b\nc.txt`},
		{"首字符换行", "\nx.txt", true, `\nx.txt`},
		{"尾字符换行", "x\n", true, `x\n`},
		{"名字就是反斜杠", "\\", true, `\\`},
		{"只有 \r 不转义（GNU 只认 \\ 与 \n）", "a\rb.txt", false, "a\rb.txt"},
		{"\t 不转义", "a\tb.txt", false, "a\tb.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line := formatManifestLine(testHash, tt.entry)
			if tt.escaped && !strings.HasPrefix(line, `\`) {
				t.Fatalf("含换行/反斜杠的名字应写出行首反斜杠转义形态: %q", line)
			}
			if !tt.escaped && strings.HasPrefix(line, `\`) {
				t.Fatalf("不含换行/反斜杠的名字不该带转义前缀（旧格式不变）: %q", line)
			}
			if strings.Contains(line, "\n") {
				t.Fatalf("清单行内不得出现裸换行（会把一行劈成两行）: %q", line)
			}
			want := testHash + "  " + tt.wantName
			if tt.escaped {
				want = `\` + want
			}
			if line != want {
				t.Fatalf("清单行形态错: got %q want %q", line, want)
			}
			// 往返：写出的行必须被 parseManifestLine 解回原始名字。
			want2, name, ok := parseManifestLine(line)
			if !ok {
				t.Fatalf("写出的行应可解析: %q", line)
			}
			if want2 != testHash || name != tt.entry {
				t.Fatalf("往返不一致: hex=%q name=%q, want hex=%q name=%q", want2, name, testHash, tt.entry)
			}
		})
	}
}

// TestParseManifestLine_EscapingRejects 转义形态的非法行判格式非法（与 GNU
// 读取端同口径：非法转义不静默保留字面量）。
func TestParseManifestLine_EscapingRejects(t *testing.T) {
	tests := []struct {
		name string
		line string
		ok   bool
	}{
		{"普通形态合法", testHash + "  a.txt", true},
		{"二进制模式分隔符合法", testHash + " *a.txt", true},
		{"转义形态合法", `\` + testHash + `  we\nird.txt`, true},
		{"转义形态二进制分隔符合法", `\` + testHash + ` *a.txt`, true},
		{"转义形态含未知转义序列", `\` + testHash + `  a\qb.txt`, false},
		{"转义形态末尾孤立反斜杠", `\` + testHash + "  a\\", false},
		{"转义形态非 hex", `\` + strings.Repeat("z", 64) + `  a.txt`, false},
		{"换行转义但分隔符缺失", `\` + testHash + " x a.txt", false},
		{"过短", `\` + "abc", false},
		{"普通形态非 hex", strings.Repeat("z", 64) + "  a.txt", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, ok := parseManifestLine(tt.line)
			if ok != tt.ok {
				t.Fatalf("parseManifestLine(%q) ok=%v, want %v", tt.line, ok, tt.ok)
			}
		})
	}
}

// TestManifest_SelfProofClosedLoop_EscapedNames 端到端：名字含换行/反斜杠
// 的源树 Write(WithManifest) → Extract → VerifyManifest 必须通过（修前含 \n
// 的名字恒 ErrMismatch）；篡改后仍须 ErrMismatch 且消息点得到名。
func TestManifest_SelfProofClosedLoop_EscapedNames(t *testing.T) {
	tests := []struct {
		name     string
		rel      string
		payload  string
		escaped  bool
		manifest string
	}{
		{"文件名含换行", "we\nird.txt", "payload\n", true, `we\nird.txt`},
		{"文件名含反斜杠", `back\slash.txt`, "p1", true, `back\\slash.txt`},
		{"子目录文件名含换行", "sub/we\nird.txt", "p2", true, `sub/we\nird.txt`},
		{"换行与反斜杠同时出现", "mix\\ed\nname.txt", "p3", true, `mix\\ed\nname.txt`},
		{"普通名字对照（格式不变）", "plain.txt", "p4", false, "plain.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, filepath.FromSlash(tt.rel))
			if dir := filepath.Dir(target); dir != root {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(target, []byte(tt.payload), 0o644); err != nil {
				t.Fatal(err)
			}

			var buf bytes.Buffer
			st, err := Write(&buf, root, WithManifest())
			if err != nil {
				t.Fatalf("Write: %v", err)
			}
			if len(st.ManifestLines) != 1 {
				t.Fatalf("清单应恰 1 行, got %d: %q", len(st.ManifestLines), st.ManifestLines)
			}
			line := st.ManifestLines[0]
			if strings.Contains(line, "\n") {
				t.Fatalf("ManifestLines 行内不得有裸换行: %q", line)
			}
			if tt.escaped != strings.HasPrefix(line, `\`) {
				t.Fatalf("转义前缀不符（escaped=%v）: %q", tt.escaped, line)
			}
			if !strings.HasSuffix(line, "  "+tt.manifest) {
				t.Fatalf("清单行名部分错: got %q, want suffix %q", line, tt.manifest)
			}

			out := filepath.Join(t.TempDir(), "out")
			ext, err := Extract(bytes.NewReader(buf.Bytes()), out)
			if err != nil {
				t.Fatalf("Extract: %v", err)
			}
			if ext.Files != 2 { // 源文件 + 清单条目
				t.Fatalf("Extract Files=%d, want 2（源文件 + 清单）", ext.Files)
			}
			// 解包落地的文件就是原名（换行是合法文件名字节）。
			got, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(tt.rel)))
			if err != nil {
				t.Fatalf("解包后的原名文件不可读: %v", err)
			}
			if string(got) != tt.payload {
				t.Fatalf("解包内容 = %q, want %q", got, tt.payload)
			}
			if err := VerifyManifest(out); err != nil {
				t.Fatalf("Write→Extract→VerifyManifest 自证闭环应通过（修前含换行名字恒 ErrMismatch）, got %v", err)
			}

			// 篡改一个字节 → 仍须 ErrMismatch 且指名该文件（假阴性变假阳性都不行）。
			if err := os.WriteFile(filepath.Join(out, filepath.FromSlash(tt.rel)), []byte(tt.payload+"tampered"), 0o644); err != nil {
				t.Fatal(err)
			}
			verr := VerifyManifest(out)
			if !errors.Is(verr, ErrMismatch) {
				t.Fatalf("篡改后应 ErrMismatch, got %v", verr)
			}
			if !strings.Contains(verr.Error(), tt.rel) {
				t.Fatalf("错误消息应指名被篡改文件 %q, got %q", tt.rel, verr.Error())
			}
		})
	}
}

// TestManifest_GnuSha256SumCheckCompatible 真实 GNU sha256sum 兼容性核对
// （#914）：远端人工 `sha256sum -c` 是本包承诺的核对路径，转义行必须能被
// GNU 读取端解开。仅在 PATH 上是 GNU coreutils 的 sha256sum 时运行（macOS
// 自带同名 BSD 工具无转义协议——跳过，不把平台差异当失败）。
func TestManifest_GnuSha256SumCheckCompatible(t *testing.T) {
	bin, err := exec.LookPath("sha256sum")
	if err != nil {
		t.Skip("PATH 上没有 sha256sum，跳过 GNU 兼容性核对")
	}
	ver, verr := exec.Command(bin, "--version").CombinedOutput()
	if verr != nil || !strings.Contains(string(ver), "GNU coreutils") {
		t.Skipf("sha256sum 不是 GNU coreutils（%q），无转义协议，跳过", strings.TrimSpace(string(ver)))
	}

	root := t.TempDir()
	names := []string{"plain.txt", "we\nird.txt", `back\slash.txt`, "mix\\ed\nname.txt"}
	for _, name := range names {
		if werr := os.WriteFile(filepath.Join(root, name), []byte("payload:"+name), 0o644); werr != nil {
			t.Fatal(werr)
		}
	}
	var buf bytes.Buffer
	if _, err := Write(&buf, root, WithManifest()); err != nil {
		t.Fatalf("Write: %v", err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if _, err := Extract(bytes.NewReader(buf.Bytes()), out); err != nil {
		t.Fatalf("Extract: %v", err)
	}

	cmd := exec.Command(bin, "-c", ManifestName)
	cmd.Dir = out
	if outp, cerr := cmd.CombinedOutput(); cerr != nil {
		t.Fatalf("GNU sha256sum -c 应核对通过（转义协议不兼容）: %v\n%s", cerr, outp)
	}

	// 篡改含换行名字的文件 → GNU 侧也必须判失败（转义后真的核到了那个文件）。
	if werr := os.WriteFile(filepath.Join(out, "we\nird.txt"), []byte("tampered"), 0o644); werr != nil {
		t.Fatal(werr)
	}
	cmd2 := exec.Command(bin, "-c", ManifestName)
	cmd2.Dir = out
	if outp, cerr := cmd2.CombinedOutput(); cerr == nil {
		t.Fatalf("篡改后 GNU sha256sum -c 应失败，实际通过:\n%s", outp)
	}
}
