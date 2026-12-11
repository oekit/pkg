package pathx

import (
	"strings"
	"testing"
)

// TestContentDisposition 收编自 zeus media 的实战回归（header 注入 / RFC 5987
// 非 ASCII 与空格名两形态）。
func TestContentDisposition(t *testing.T) {
	cases := []struct {
		name     string
		kind     string
		filename string
		wantHas  []string // 值必须含
		wantNot  []string // 值必须不含
	}{
		{
			name: "ascii 普通名", kind: "attachment", filename: "my file.txt",
			wantHas: []string{`attachment; filename="my file.txt"`, "filename*=UTF-8''my%20file.txt"},
		},
		{
			name: "中文回退 download", kind: "attachment", filename: "中文.txt",
			wantHas: []string{`attachment; filename="download"`, "filename*=UTF-8''%E4%B8%AD%E6%96%87.txt"},
			wantNot: []string{"attachment; filename*="},
		},
		{
			name: "CRLF 注入转义", kind: "attachment", filename: "evil\"\r\nX-Injected: 1.png",
			wantHas: []string{`attachment; filename="evil___X-Injected: 1.png"`},
			wantNot: []string{"\r\n"},
		},
		{
			name: "inline 透传", kind: "inline", filename: "a.png",
			wantHas: []string{`inline; filename="a.png"`},
		},
		{
			name: "空名回退", kind: "attachment", filename: "",
			wantHas: []string{`attachment; filename="download"`},
		},
		{
			name: "引号名消毒为下划线", kind: "attachment", filename: "\"\"",
			wantHas: []string{`attachment; filename="__"`},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ContentDisposition(c.kind, c.filename)
			for _, w := range c.wantHas {
				if !strings.Contains(got, w) {
					t.Fatalf("ContentDisposition(%q,%q) = %q, want contains %q", c.kind, c.filename, got, w)
				}
			}
			for _, w := range c.wantNot {
				if strings.Contains(got, w) {
					t.Fatalf("ContentDisposition(%q,%q) = %q, want NOT contains %q", c.kind, c.filename, got, w)
				}
			}
		})
	}
}

// TestRFC5987Encode 白名单边界：attr-char 直通、空格/中文/引号编码、UTF-8 逐字节。
func TestRFC5987Encode(t *testing.T) {
	if got := RFC5987Encode("a z.txt"); got != "a%20z.txt" {
		t.Fatalf("RFC5987Encode(space) = %q", got)
	}
	if got := RFC5987Encode("中.txt"); got != "%E4%B8%AD.txt" {
		t.Fatalf("RFC5987Encode(cjk) = %q", got)
	}
	if got := RFC5987Encode("a!#$&+-.^_`|~b"); got != "a!#$&+-.^_`|~b" {
		t.Fatalf("RFC5987Encode(attr-char) = %q", got)
	}
}
