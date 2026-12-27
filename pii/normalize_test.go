package pii

// 数字形态归一化（issue #297）。
//
// # 这组用例补的是哪条缝
//
// 识别此前只认**ASCII 连续数字**：全角数字、零宽字符插入、分组分隔符
// （空格/连字符/点）全部漏检，而这些形态会整串原样外发且 `blocked=false`——
// 宿主以为已保护，实际什么都没有。根因不是正则写错，而是缺一层归一化。
//
// 归一化与判定共用一条路径：Detect 在归一化文本上匹配，再把 span 映射回
// 原串字节偏移，处置按原串切片（含内部分隔符整段替换）。
//
// 已知边界（文档同步声明，不在本组用例里假装覆盖）：阿拉伯-印度数字、
// 字母/汉字夹在数字之间、数字间夹非分隔类符号（如 `+`）。

import (
	"strings"
	"testing"
)

func toFullWidth(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r - '0' + '０')
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 'a' + 'ａ')
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r - 'A' + 'Ａ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func spanTexts(s string, spans []Span) []string {
	out := make([]string, 0, len(spans))
	for _, sp := range spans {
		out = append(out, s[sp.Start:sp.End])
	}
	return out
}

// TestDetectNormalizedDigitForms 全角 / 零宽 / 分组分隔三类形态必须被检出，
// 且 span 覆盖原串里对应的整段（含内部分隔符）。
func TestDetectNormalizedDigitForms(t *testing.T) {
	restore(t)
	cases := []struct {
		name string
		in   string
		kind Kind
		text string
	}{
		{"全角手机号", toFullWidth("13812345678"), KindMobile, toFullWidth("13812345678")},
		{"零宽插入", "138\u200b12345678", KindMobile, "138\u200b12345678"},
		{"零宽连接符", "138\u200d12345678", KindMobile, "138\u200d12345678"},
		{"空格分组", "138 1234 5678", KindMobile, "138 1234 5678"},
		{"连字符分组", "138-1234-5678", KindMobile, "138-1234-5678"},
		{"点分组", "138.1234.5678", KindMobile, "138.1234.5678"},
		{"全角空格分组", "138\u30001234\u30005678", KindMobile, "138\u30001234\u30005678"},
		{"全角+全角空格", toFullWidth("138") + "\u3000" + toFullWidth("1234") + "\u3000" + toFullWidth("5678"), KindMobile, toFullWidth("138") + "\u3000" + toFullWidth("1234") + "\u3000" + toFullWidth("5678")},
		{"全角身份证", toFullWidth("110105199001011232"), KindResidentID, toFullWidth("110105199001011232")},
		{"空格分组身份证", "110105 19900101 1232", KindResidentID, "110105 19900101 1232"},
	}
	for _, c := range cases {
		spans := Detect(c.in)
		if len(spans) != 1 {
			t.Errorf("%s: Detect(%q) = %+v, want 1 span", c.name, c.in, spans)
			continue
		}
		if spans[0].Kind != c.kind || spans[0].Start != 0 || spans[0].End != len(c.in) {
			t.Errorf("%s: span = %+v (text %q), want %s [0,%d)",
				c.name, spans[0], spanTexts(c.in, spans), c.kind, len(c.in))
		}
	}
}

// TestApplyNormalizesBeforeMask 处置按归一化后的值打码：全角变半角、分组
// 分隔符随命中段落一起消失，输出不会再带出可复原的分组形态。
func TestApplyNormalizesBeforeMask(t *testing.T) {
	restore(t)
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"全角手机号", toFullWidth("13812345678"), "138****5678"},
		{"零宽插入", "138\u200b12345678", "138****5678"},
		{"空格分组", "138 1234 5678", "138****5678"},
		{"连字符分组", "138-1234-5678", "138****5678"},
		{"点分组", "138.1234.5678", "138****5678"},
		{"前缀 + 分组", "+86 138 1234 5678", "+86138****5678"},
		{"全角身份证", toFullWidth("110105199001011232"), "1101**************"},
		{"分组身份证", "110105 19900101 1232", "1101**************"},
	}
	for _, c := range cases {
		if got := redactIn(t, c.in); got != c.want {
			t.Errorf("%s: Apply(input, %q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

// TestNormalizationDoesNotWidenFalsePositives 归一化不得把既有防误命中用例
// 拉进命中集合：跨字段拼接出来的长数字串、字母紧邻、12 位长度都必须仍不命中。
func TestNormalizationDoesNotWidenFalsePositives(t *testing.T) {
	restore(t)
	cases := []struct{ name, in string }{
		{"分组后多一位（12 位）", "138 1234 5678 9"},
		{"字母紧邻全角号", "a" + toFullWidth("13812345678")},
		{"全角字母紧邻", toFullWidth("a13812345678")},
		{"全角 12 位", toFullWidth("138123456789")},
		{"全角毫秒时间戳", toFullWidth("1728643200000")},
		{"随机 18 位全角数字", toFullWidth("123456789012345678")},
	}
	for _, c := range cases {
		if spans := Detect(c.in); len(spans) != 0 {
			t.Errorf("%s: Detect(%q) = %+v，归一化不得扩大误检面", c.name, c.in, spans)
		}
		if got := redactIn(t, c.in); got != c.in {
			t.Errorf("%s: 不应改写，实得 %q", c.name, got)
		}
	}

	// 既有「空格边界」语义不得被归一化收紧：独立的数字 token 后跟裸号
	// （如版本号 + 空格 + 手机号）仍按空格边界识别，不因为「把 1 和手机号
	// 拼成 12 位长串」而被拒。
	if got := redactIn(t, "版本 1 13812345678"); got != "版本 1 138****5678" {
		t.Errorf("空格边界下的裸号仍应识别，实得 %q", got)
	}
}

// TestNormalizedHashCorrelates 同一值的不同书写形态必须产出同一摘要
// （归一化在处置路径上共用，不只是识别路径）。
func TestNormalizedHashCorrelates(t *testing.T) {
	restore(t)
	if err := setDigestKeyForTest(t, "0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if err := setStrategyForTest(t, StrategyHash); err != nil {
		t.Fatal(err)
	}
	plain, _ := Apply(SurfaceInput, "13812345678")
	grouped, _ := Apply(SurfaceInput, "138 1234 5678")
	fullWidth, _ := Apply(SurfaceInput, toFullWidth("13812345678"))
	if plain != grouped || plain != fullWidth {
		t.Fatalf("同一值的不同形态应得同一摘要：plain=%q grouped=%q fullwidth=%q", plain, grouped, fullWidth)
	}
	if plain == "13812345678" {
		t.Fatal("hash 档不应原样输出")
	}
}

// TestInvalidUTF8BytesInNormalize（#912）：日志混入二进制垃圾 / 被按字节截断
// 的多字节字符是脱敏路径的常规输入。非法字节解成 U+FFFD 只消费 1 字节，宽度
// 必须取实际消费宽度——RuneLen(U+FFFD)==3 会让输出循环按 3 字节切片，串尾
// 越界 panic、串中把后续字节重复拷入归一化文本（偏移表错位、形态漏检）。
func TestInvalidUTF8BytesInNormalize(t *testing.T) {
	cases := []struct {
		name string
		in   string
		norm string // 非空＝预期归一化文本；空＝应退回恒等映射（origIdx==nil）
	}{
		{"尾部裸非法字节", "13812345678\xff", ""},
		{"尾部截断的三字节序列", "13812345678\xe4\xb8", ""},
		{"尾部完整三字节 CJK", "13812345678\xe4\xb8\xad", ""},
		{"中部非法字节", "13\xff812345678", ""},
		{"中部截断序列", "138\xe4\xb81 2345678", ""},
		{"全角数字 + 尾部非法字节", toFullWidth("13812345678") + "\xff", "13812345678\xff"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			norm, idx := normalizeForDetect(c.in)
			if c.norm == "" {
				if norm != c.in || idx != nil {
					t.Fatalf("无实际改动应退回恒等映射: norm=%q idx=%v", norm, idx)
				}
				return
			}
			if norm != c.norm {
				t.Fatalf("norm = %q, want %q", norm, c.norm)
			}
			if len(idx) != len(norm)+1 {
				t.Fatalf("偏移表长度 %d != len(norm)+1 (%d)", len(idx), len(norm)+1)
			}
			for i, off := range idx {
				if off < 0 || off > len(c.in) {
					t.Fatalf("偏移表[%d]=%d 越出原串边界 %d", i, off, len(c.in))
				}
				if i > 0 && off < idx[i-1] {
					t.Fatalf("偏移表非单调: idx[%d]=%d < idx[%d]=%d", i, off, i-1, idx[i-1])
				}
			}
			if idx[len(idx)-1] != len(c.in) {
				t.Fatalf("偏移表末位 = %d, want %d", idx[len(idx)-1], len(c.in))
			}
		})
	}
}

// TestDetectApplyInvalidUTF8Inputs（#912）：issue 复现输入——合法手机号 + 尾部
// 非法 UTF-8 字节 / 截断的多字节字符，Detect / Apply（含审计面）不得 panic，
// 命中与 span 偏移必须正确；中间非法字节按 1 字节透传，不得因重复拷贝后续
// 字节把数字段拼成形似号码（假命中）或拆坏本来命中的号码（漏检）。
func TestDetectApplyInvalidUTF8Inputs(t *testing.T) {
	restore(t)
	fullWidth := toFullWidth("13812345678")
	cases := []struct {
		name       string
		in         string
		wantSpans  int
		wantStart  int
		wantEnd    int
		wantMasked string
	}{
		{"尾部裸非法字节", "13812345678\xff", 1, 0, 11, "138****5678\xff"},
		{"尾部截断的「中」", "13812345678\xe4\xb8", 1, 0, 11, "138****5678\xe4\xb8"},
		{"尾部完整「中」", "13812345678\xe4\xb8\xad", 1, 0, 11, "138****5678中"},
		{"中部非法字节不拼数字", "13\xff812345678", 0, 0, 0, "13\xff812345678"},
		{"审计日志行尾部截断", "user 13812345678 logged in \xe4\xb8", 1, 5, 16, "user 138****5678 logged in \xe4\xb8"},
		{"全角数字 + 尾部非法字节", fullWidth + "\xff", 1, 0, len(fullWidth), "138****5678\xff"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spans := Detect(c.in)
			if len(spans) != c.wantSpans {
				t.Fatalf("Detect(%q) = %+v, want %d spans", c.in, spans, c.wantSpans)
			}
			if c.wantSpans > 0 {
				sp := spans[0]
				if sp.Kind != KindMobile {
					t.Fatalf("Kind = %v, want %v", sp.Kind, KindMobile)
				}
				if sp.Start != c.wantStart || sp.End != c.wantEnd {
					t.Fatalf("span = [%d,%d), want [%d,%d)（%q）", sp.Start, sp.End, c.wantStart, c.wantEnd, c.in[sp.Start:sp.End])
				}
			}
			got, blocked := Apply(SurfaceAudit, c.in)
			if blocked {
				t.Fatalf("mask 缺省策略下 audit 面不应要求阻断: %q", c.in)
			}
			if got != c.wantMasked {
				t.Fatalf("Apply(SurfaceAudit, %q) = %q, want %q", c.in, got, c.wantMasked)
			}
		})
	}
}
