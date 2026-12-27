package pathx

import "strings"

// SanitizeRel 清洗仓库相对路径：统一分隔符为 "/"、消除 "." 与 ".." 段，
// 绝对路径或越出根目录（".."）时 ok=false。
//
// 定位：仓库相对路径常来自外部输入（webhook 载荷里的文件路径），
// 清洗与 traversal 拒绝是同一件事的两面——消费方各写各的清洗逻辑时，
// 口径会漂移（实测同一仓内三档：宽松 / 严格 / 只看 Clean 后的结果）。
// 本原语给基线，调用方在基线上选严格档。
//
// 分隔符口径：**"/" 与 "\" 都当作分隔符**。仓库路径来自外部载荷时
// Windows 风格分隔符同样是路径的一部分；若按运行平台解释（Linux 上
// "\" 只是普通字符），同一段载荷在 Linux 与 Windows 上会得到不同结论——
// 而 Linux 才是绝大多数服务端环境，那正是 "..\..\" 形绕过最容易漏掉的地方。
//
// 判定口径：
//   - 绝对路径（"/foo"、UNC "//host/share"、Windows 盘符 "C:\foo"）→ ok=false；
//   - 越出根目录（"../x"、"/../x"、"a/../../x"）→ ok=false；
//   - 清洗后为空（"."、"a/.." —— 指向仓库根目录本身，非具体条目）→ ok=false；
//   - 空串 / 纯空白 → ok=false。
//   - 含 NUL 字节（"\x00"）→ ok=false（#920）：按 C 字符串语义消费该路径的
//     下游（C 绑定、归档解压器、sqlite 等）会在 NUL 处截断，段级 ".." 判定
//     被 "..\x00/x" 截成 ".." 绕过；段内字节无论形态如何都不允许携带 NUL。
//   - 盘符判定按**输出**首段（#253）："./C:/x"、"a/./C:/x" 这类带冗余段
//     的输入，盘符段在输入下标非 0，此前按输入下标判定会被绕过——放行后
//     落盘或再次拼接就得到绝对盘符路径，越出目标目录。
//
// ".." 段的处理：宽松档下 ".." 抵消前一段（"a/../b" → "b"），但抵消后
// 仍要留在根目录内（"a/../../b" 越界 → ok=false）。
//
// 用法:
//
//	cleaned, ok := pathx.SanitizeRel("src/./main.go")   // "src/main.go", true
//	cleaned, ok := pathx.SanitizeRel("../../etc/passwd") // "", false
func SanitizeRel(p string) (cleaned string, ok bool) {
	return sanitizeRel(p, false)
}

// SanitizeRelStrict 是 SanitizeRel 的严格档：除 SanitizeRel 的全部判定外，
// **输入中显式出现的 ".." 段一律拒绝**，即使它能被 Clean 抵消掉
// （"a/../b" 在宽松档得到 "b"，在严格档直接 ok=false）。
//
// 为什么需要这一档：宽松档的 ".." 抵消是纯文本语义，看不见符号链接。
// 路径先过一层符号链接再按相对路径解析时，文本上合法的 "a/../b" 可能
// 指向预期之外的位置——安全档宁可拒绝，也不做这层推断。
//
// 用法:
//
//	cleaned, ok := pathx.SanitizeRelStrict("a/../b") // "", false（宽松档是 "b"）
func SanitizeRelStrict(p string) (cleaned string, ok bool) {
	return sanitizeRel(p, true)
}

// sanitizeRel 是两档口径的共同实现；strict 决定 ".." 段是抵消还是直接拒绝。
func sanitizeRel(p string, strict bool) (string, bool) {
	if strings.TrimSpace(p) == "" {
		return "", false
	}
	// NUL 字节闸门（#920）：与绝对路径同一档拒绝。段级 ".." 判定只看整段
	// 字节相等，"..\x00/x" 过审后输出携带 NUL；下游按 C 字符串语义消费时
	// 截断成 ".."，越出目标根目录（IsSafeFileName 经严格档同源继承此闸门）。
	if strings.IndexByte(p, 0) >= 0 {
		return "", false
	}
	norm := strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(norm, "/") {
		return "", false // 绝对路径 / UNC（//host/share）
	}
	segs := strings.Split(norm, "/")
	out := make([]string, 0, len(segs))
	for _, seg := range segs {
		switch seg {
		case "":
			continue // 重复分隔符（"a//b"）
		case ".":
			continue // 当前目录段（"a/./b"）
		case "..":
			if strict {
				return "", false // 严格档：显式 ".." 段一律拒绝
			}
			if len(out) == 0 {
				return "", false // 越出根目录
			}
			out = out[:len(out)-1] // 抵消前一段
			continue
		}
		// Windows 盘符闸门按**输出**首段判（#253）：盘符要成为输出首段
		// 就构成盘符绝对路径，无论它在输入里排在第几个下标——此前按
		// 输入下标 i==0 判，"./C:/x" 的盘符段下标非 0 被绕过。判定放在
		// append 处（len(out)==0 即将落为输出首段），".." 抵消后盘符段
		// 重新成为首段的形态（"C:/../x"）同样被拒。
		if len(out) == 0 && isWindowsDrive(seg) {
			return "", false // Windows 盘符绝对路径（"C:\foo"、"C:foo"、"./C:/x"）
		}
		out = append(out, seg)
	}
	if len(out) == 0 {
		return "", false // 清洗后为空（"." / "a/.." → 指向仓库根目录本身）
	}
	return strings.Join(out, "/"), true
}

// isWindowsDrive 判断路径首段是否带 Windows 盘符前缀（"C:" / "c:"）。
func isWindowsDrive(seg string) bool {
	if len(seg) < 2 || seg[1] != ':' {
		return false
	}
	c := seg[0]
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}
