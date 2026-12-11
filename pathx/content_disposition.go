package pathx

import (
	"fmt"
	"strings"
	"unicode"
)

// ContentDisposition 构造 Content-Disposition 响应头值（RFC 6266 + RFC 5987）：
// filename 消毒（控制字符/引号/反斜杠/单引号 → 下划线，CR/LF 防响应头注入；
// 空名回退 "download"）；纯 ASCII 名进引号内 filename=，含非 ASCII 时引号内
// 回退 "download"、精确名走 RFC 5987 ext-value（filename*=UTF-8”...）percent
// 编码（attr-char 白名单，UTF-8 逐字节）。kind 原样进值首段（attachment/inline
// 由调用方按业务策略选择，本 helper 只管 filename 面的安全转义，不校验 kind）。
//
// 灵感来源（收编自 zeus media 的实战实现）：此前 mime.FormatMediaType + 字符串
// 手术的写法在非 ASCII / 空格两形态都会把畸形串拼进 filename*（中文名下载成
// "attachment"）。kind+filename 两参形态把 mime 白名单策略留给调用方——
// 附件策略因服务而异，转义机制因服务而同。
func ContentDisposition(kind, filename string) string {
	// 控制字符与引号族全部替换为下划线：CR/LF 可注入响应头。
	name := strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r == '\'' || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, filename)
	if name == "" {
		name = "download"
	}
	ascii := name
	for _, r := range ascii {
		if r > 126 { // 含非 ASCII：引号内用 ASCII 兜底名，精确名走 filename*
			ascii = "download"
			break
		}
	}
	disposition := fmt.Sprintf(`%s; filename="%s"`, kind, ascii)
	if fallback := RFC5987Encode(name); fallback != ascii {
		disposition += fmt.Sprintf("; filename*=UTF-8''%s", fallback)
	}
	return disposition
}

// RFC5987Encode RFC 5987 ext-value 的 percent 编码（RFC 5987 §3.2.1：
// attr-char = 0-9A-Za-z!#$&+-.^_`|~，其余字节 %HH；UTF-8 逐字节编码）。
// 导出给需要自拼 disposition 的调用方（如 size 伴随时）复用同一白名单。
func RFC5987Encode(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, c := range []byte(s) {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '!' || c == '#' || c == '$' || c == '&' || c == '+' || c == '-' || c == '.' ||
			c == '^' || c == '_' || c == '`' || c == '|' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
