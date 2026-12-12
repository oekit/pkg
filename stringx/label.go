package stringx

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ===== rune 面对偶：TruncTailRunes（#745）=====

// TruncTailRunes 按 rune 保留 s 的**尾部**（TruncRunes 的对偶：保头 vs 保尾），
// 第二个返回值 = 是否真发生了截断。
//
// 为什么需要它：截断家族的**字节面**已齐备（TruncBytes 保头 / TruncTailBytes
// 保尾），**rune 面只有单向**（TruncRunes 保头）——
// 「按字符数保尾」这一形态此前无单源，各宿主按 []rune 转换手写：
// 一是**整串分配**（大文本按字符截断要先把全文转成 []rune），
// 二是**字节/rune 口径分叉**（同一段中英混排文本，按字节截断的边界与
// 按 rune 截断的边界落在不同字符上，两侧产出不同）。
//
// 实现复用 [utf8.DecodeLastRuneInString] 的回退法（从尾部逐字解码，
// **零 []rune 分配**），语义对齐 [TruncTailBytes]：
// 截断时保留尾部 n 个 rune，边界天然落在 rune 边界（不腰斩 UTF-8）。
//
// n<0 视为非法上限，按"全部截断"处理（返回空串），不 panic；
// n=0 返回空串 + true（一切内容都被截掉）；
// 串本身短于 n 个 rune 时原样返回 + false（未截断）。
func TruncTailRunes(s string, n int) (string, bool) {
	if n < 0 {
		return "", true
	}
	if n == 0 {
		if s == "" {
			return "", false
		}
		return "", true
	}
	// 从尾部数 n 个 rune：逐个解码并回退切点。
	cut := len(s)
	count := 0
	for count < n && cut > 0 {
		_, size := utf8.DecodeLastRuneInString(s[:cut])
		cut -= size
		count++
	}
	if cut == 0 {
		// 整个串不足 n 个 rune ⇒ 未发生截断。
		return s, false
	}
	return s[cut:], true
}

// ===== 身份串判据（#750）=====

// ErrInvalidLabel 身份串判据不通过（空串 / 含首尾空白 / 含换行或 NUL）。
//
// 哨兵化：调用方要 errors.Is 判定「这串不是合法身份串」时，
// 不必解析错误文案。[CheckLabel] 的返回值**包装**本哨兵（%w，不替换），
// 因此 errors.Is 判定恒成立；文案在哨兵之后追加**不过的判据名**，
// 不同判据的错误文本可区分（见 [CheckLabel]）。
var ErrInvalidLabel = errors.New("stringx: 身份串不合法")

// FirstNonEmpty 返回 vals 中第一个非空串；全为空（或 vals 为空）时返回 ""。
//
// 常见的「取第一个有值的配置项」此前各宿主手写循环；本函数是判据单源。
//
// 注意「非空」= **长度非零**，不做 trim：值 " "（单空格）是**有值**的
// ——有些场景里空格就是有意义的值（缩进、占位）。要「非空白」语义
// 用 [HasEmpty] 的对偶自行判定。
func FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// CheckLabel 校验 s 是合法身份串（label / 标识串）：
//
//   - 非空；
//   - 不含换行（LF / CR）与 NUL；
//   - 无**首尾空白**。
//
// 判据为什么是这三条：身份串进日志行、文件名、配置键、指标标签——
// 首尾空白让同一身份在不同面被读成不同的串（"svc " vs "svc"），
// 换行/NUL 让身份串**劈开承载结构**（日志行注入、文件名截断、
// 标签值畸形）⇒ 都是「看起来是数据、实际是结构」的那类字符。
//
// 错误**包装** [ErrInvalidLabel]（%w，哨兵不被替换——errors.Is 判定恒
// 成立），文案在哨兵之后追加**不过的判据名**（"空串" / "含换行/NUL" /
// "首尾空白"），不同判据的错误文本可区分；判据按上面列出的顺序取**首个
// 命中**归因（换行/NUL 先于首尾空白——"svc\n" 两条都不过，报更危险的
// 结构破坏字符那条）。文案不回显 s 本身（s 可能是用户标识）。
//
// 合法/非法的**判定结论**与只看三条判据的旧实现完全一致：本函数只修
// 「文案不带判据、四类输入 100% 同文」的归因失真。
func CheckLabel(s string) error {
	switch {
	case s == "":
		return fmt.Errorf("%w：空串", ErrInvalidLabel)
	case strings.ContainsAny(s, "\n\r\x00"):
		return fmt.Errorf("%w：含换行/NUL", ErrInvalidLabel)
	case strings.TrimSpace(s) != s:
		return fmt.Errorf("%w：首尾空白", ErrInvalidLabel)
	}
	return nil
}
