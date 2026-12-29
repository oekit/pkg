package cli

// sanitize.go —— 输出侧控制字符归一（#952/#965）。
//
// 宽度计算侧（width.go）早已剥 ANSI，但输出侧原样写单元格/检查项文本：
// 数据载荷（日志/配置回显/远端 catalog）里的 LF 把一条数据行拆成两条（伪造
// 报告行），CR/退格在终端上改写已写内容，OSC（ESC ] ... BEL）改窗口标题。
// 这里做 stripANSI 的对偶：ANSI 上色（SGR：ESC '[' 参数 'm'）与三字节字符集
// 转义（ESC '(' 终止字节等，#875 的零宽口径，如 ESC ( B）原样保留；其余 C0
// 控制字符（含 LF/CR/BS/TAB）、DEL、C1 控制字符（U+0080–U+009F，含 NEL
// U+0085 与单字节 CSI U+009B）、Unicode 行分隔符（U+2028 / U+2029）与其余
// ESC（OSC 引入 ESC ']'、非 SGR 的 CSI 如清屏/移动光标、其它两字节 ESC）
// 转义成 \xNN（码点 ≤ U+00FF）或 \uXXXX（其余）字面量（#965：行边界不以
// C0 为界，Python splitlines / ECMAScript LineTerminator 都认 Unicode 行边界）。
//
// 与宽度侧的关系：转义发生在计宽之前（Table.Render / Report.String 先归一
// 再用同一份文本计宽与输出），转义产物（如 \x0a 四个可见字符）按可见文本
// 计宽，列对齐口径一致。

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// needsEscapeControl 判定码点是否必须转义：Unicode Cc 类（C0 0x00–0x1f、
// DEL 0x7f、C1 U+0080–U+009F）与 Unicode 行分隔符 U+2028 / U+2029。
func needsEscapeControl(r rune) bool {
	return unicode.Is(unicode.Cc, r) || r == '\u2028' || r == '\u2029'
}

// sanitizeControl 把会改变行结构/改写终端的控制字符转义成字面量。
//
// 保留：可见字符与 UTF-8 多字节文本、ANSI SGR 序列（ESC '[' 参数 'm'）、
// 三字节字符集转义（ESC '(' 终止字节）。
// 转义：其余 C0 控制字符（0x00–0x1f，含 LF/CR/BS/TAB）、DEL（0x7f）、
// C1 控制字符（U+0080–U+009F）、U+2028 / U+2029、不成 SGR 的 ESC（含 OSC
// 与 CSI 非 SGR 序列）。码点 ≤ U+00FF 转义为 \xNN，其余为 \uXXXX。
func sanitizeControl(s string) string {
	// 快路径：无控制字符原样返回（常见单元格零分配）。按 rune 扫描——
	// 字节级判定会漏掉以多字节 UTF-8 出现的 C1 与 U+2028/U+2029（#965）。
	needs := false
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if needsEscapeControl(r) {
			needs = true
			break
		}
		i += size
	}
	if !needs {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if end, ok := passthroughEscEnd(s, i); ok {
				b.WriteString(s[i:end])
				i = end
				continue
			}
			b.WriteString("\\x1b")
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if needsEscapeControl(r) {
			if r <= 0xff {
				fmt.Fprintf(&b, "\\x%02x", r)
			} else {
				fmt.Fprintf(&b, "\\u%04x", r)
			}
			i += size
			continue
		}
		b.WriteString(s[i : i+size])
		i += size
	}
	return b.String()
}

// passthroughEscEnd 判定 s[i:] 开头是否是原样保留的 ANSI 序列，返回结束
// 下标（不含）与 true：
//   - SGR 上色：ESC '[' [0-9;]* 'm'（消费方给单元格上色是常态）；
//   - 三字节字符集转义：ESC 中间字节(0x20–0x2f) 终止字节(0x30–0x7e)
//     （ESC ( B 等；width.go #875 按零宽计宽，原样保留才与宽度口径一致）。
//
// 其余 ESC（OSC 引入 ESC ']'、非 SGR 的 CSI 如清屏/移动光标、其它两字节
// ESC）返回 false，由调用方把 ESC 转义成 \x1b。
func passthroughEscEnd(s string, i int) (int, bool) {
	if i+1 >= len(s) || s[i] != 0x1b {
		return 0, false
	}
	if s[i+1] == '[' {
		j := i + 2
		for j < len(s) && (s[j] == ';' || (s[j] >= '0' && s[j] <= '9')) {
			j++
		}
		if j < len(s) && s[j] == 'm' {
			return j + 1, true
		}
		return 0, false
	}
	if s[i+1] >= 0x20 && s[i+1] <= 0x2f && i+2 < len(s) && s[i+2] >= 0x30 && s[i+2] <= 0x7e {
		return i + 3, true
	}
	return 0, false
}
