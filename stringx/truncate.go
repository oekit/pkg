package stringx

import "unicode/utf8"

// TruncRunes 按 rune 截断，避免多字节字符被腰斩产生非法 UTF-8。
// 第二个返回值 = 是否真发生了截断。n<0 视为非法上限，按"全部截断"处理
// （返回空串），不 panic。
func TruncRunes(s string, n int) (string, bool) {
	if n < 0 {
		return "", true
	}
	// 先计数再转换：无需截断时不产生 []rune 全量分配
	if utf8.RuneCountInString(s) <= n {
		return s, false
	}
	r := []rune(s)
	return string(r[:n]), true
}

// TruncBytes 按字节预算截断（rune 对齐：预算落点切进多字节字符时回退到
// RuneStart 边界，不产生非法 UTF-8 尾字节）。第二个返回值 = 是否真发生了
// 截断。budget<0 视为非法上限，按"全部截断"处理（返回空串），不 panic。
func TruncBytes(s string, budget int) (string, bool) {
	if budget < 0 {
		return "", true
	}
	if len(s) <= budget {
		return s, false
	}
	cut := budget
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// TruncTailBytes 按字节预算保留 s 的**尾部**（TruncBytes 的对偶：保头 vs 保尾），
// 切点前移对齐到 RuneStart 边界——直接按字节切 `s[len(s)-budget:]` 会腰斩
// UTF-8 多字节字符，半个字符进错误文案后下游日志/JSON 序列化拿到非法 UTF-8
// （oekit/pkg#419 同源判词；下游 stderr 尾部取样场景见 #720）。第二个返回值 =
// 是否真发生了截断。budget<0 视为非法上限，按"全部截断"处理（返回空串），
// 不 panic；回退只会让结果更短（最多少一个码点），不会超过 budget。
func TruncTailBytes(s string, budget int) (string, bool) {
	if budget < 0 {
		return "", true
	}
	if len(s) <= budget {
		return s, false
	}
	cut := len(s) - budget
	// cut < len(s) 恒成立（len(s) > budget）；utf8.RuneStart 对非法字节也返回
	// true（非 10xxxxxx 续字节），故不会越过一个坏序列继续回退。
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:], true
}

// TruncEllipsis 截断并追加省略号（列表/标题/事件载荷展示面统一语义）。
// n<=0 返回省略号；无需截断时原样返回。
//
// **n 的语义是「截断到 n 个 rune」，不含省略号**：返回值长度为 n（未截断）或
// n+1（发生截断，省略号算 1 个 rune）。若调用方的 n 是"总长度预算"
// （如提交状态描述的 140 字符上限），本函数会超出预算 1 个字符——那种场景用
// TruncRunes 自行拼接，或先按预算减 1 再调用。
func TruncEllipsis(s string, n int) string {
	if n <= 0 {
		return "…"
	}
	out, truncated := TruncRunes(s, n)
	if truncated {
		return out + "…"
	}
	return out
}
