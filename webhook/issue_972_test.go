package webhook

import (
	"strings"
	"testing"
	"unicode"
)

// splitlinesLike972 模拟 Python str.splitlines / ECMAScript LineTerminator 的
// 行边界口径：LF、CR、VT(0x0B)、FF(0x0C)、IS1–IS3(0x1C–0x1E)、NEL(U+0085)、
// LS(U+2028)、PS(U+2029)。
func splitlinesLike972(s string) int {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	n := 0
	cur := false
	for _, r := range s {
		switch r {
		case '\n', '\r', 0x000B, 0x000C, 0x001C, 0x001D, 0x001E, 0x0085, 0x2028, 0x2029:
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

// #972 回归钉：FormatRFC5424 的 MSG 行分隔归一必须覆盖全部 Unicode 行边界
// （Cc 全集含 VT/FF/IS1–IS3/NEL，加 U+2028/U+2029），否则按行切分的 SIEM
// 消费面仍把一帧拆成多行。旧实现只替换 CR/LF，本用例在其上判红。
func TestFormatRFC5424_MessageLineSeparatorsNormalized(t *testing.T) {
	cases := []struct {
		name string
		sep  string
		want string
	}{
		{"CR LF baseline", "\r", "line1 line2"},
		{"LF baseline", "\n", "line1 line2"},
		{"VT 0x0B", "\v", "line1 line2"},
		{"FF 0x0C", "\f", "line1 line2"},
		{"IS1 0x1C", "\x1c", "line1 line2"},
		{"IS2 0x1D", "\x1d", "line1 line2"},
		{"IS3 0x1E", "\x1e", "line1 line2"},
		{"NEL U+0085", "\u0085", "line1 line2"},
		{"LS U+2028", "\u2028", "line1 line2"},
		{"PS U+2029", "\u2029", "line1 line2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame := FormatRFC5424(RFC5424Message{
				Facility:  FacilityAuthPriv,
				Severity:  SeverityInformational,
				Timestamp: fixedClock,
				Hostname:  "host01",
				AppName:   "audit",
				Message:   "line1" + tc.sep + "line2",
			})
			if got := splitlinesLike972(frame); got != 1 {
				t.Fatalf("帧按行切分 = %d 行, want 1（分隔符 %q 不得拆行）: %q", got, tc.sep, frame)
			}
			for _, r := range frame {
				if unicode.Is(unicode.Cc, r) || r == '\u2028' || r == '\u2029' {
					t.Fatalf("帧仍含原始控制/行分隔码点 U+%04X: %q", r, frame)
				}
			}
			const header = "<86>1 2027-01-15T08:00:00.000Z host01 audit - - - "
			if !strings.HasPrefix(frame, header) {
				t.Fatalf("帧头漂移:\n got %q\n want 前缀 %q", frame, header)
			}
			if got := strings.TrimPrefix(frame, header); got != tc.want {
				t.Fatalf("MSG 归一形态 = %q, want %q（分隔符应替换为空格）", got, tc.want)
			}
		})
	}
}

// #972 C1 全集与 DEL/C0 同样归一到空格（Cc 口径），不留给消费面任何行边界。
func TestFormatRFC5424_MessageAllCcReplacedWithSpace(t *testing.T) {
	for _, r := range []rune{0x00, 0x01, 0x09, 0x0b, 0x0c, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f, 0x7f, 0x80, 0x85, 0x9b, 0x9f} {
		msg := "a" + string(r) + "b"
		frame := FormatRFC5424(RFC5424Message{
			Facility:  FacilityAuthPriv,
			Severity:  SeverityInformational,
			Timestamp: fixedClock,
			Message:   msg,
		})
		if got := splitlinesLike972(frame); got != 1 {
			t.Fatalf("U+%04X: 帧按行切分 = %d 行, want 1: %q", r, got, frame)
		}
		if strings.ContainsRune(frame, r) {
			t.Fatalf("U+%04X 原样进帧: %q", r, frame)
		}
		if !strings.HasSuffix(frame, " - a b") {
			t.Fatalf("U+%04X: MSG 应归一为 %q, got %q", r, "a b", frame)
		}
	}
}

// 正对照：可见文本（含多字节中文/emoji）原样保留，归一不误伤。
func TestFormatRFC5424_MessageVisibleUnicodePreserved(t *testing.T) {
	const msg = "中文报表 ✓ emoji 😀 ok"
	frame := FormatRFC5424(RFC5424Message{
		Facility:  FacilityAuthPriv,
		Severity:  SeverityInformational,
		Timestamp: fixedClock,
		Message:   msg,
	})
	if !strings.HasSuffix(frame, " "+msg) {
		t.Fatalf("可见文本被改动: %q", frame)
	}
}
