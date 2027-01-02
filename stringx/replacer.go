package stringx

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/oekit/pkg/errors"
)

// 本文件提供基于 rune 级 trie 的多模式替换器。
//
// 扫描语义：从左到右逐 rune 扫描，同一起点命中多个 pattern 时取最长
// （命中后整体跳过该词，不再回溯）；未命中的 rune 原样保留。
// Replacer 构造完成后只读，可安全并发使用。

// replacerNode trie 节点。terminal 标记词尾——替换串允许为空串
// （删除语义），因此词尾不能以 repl 是否非空判断。
type replacerNode struct {
	children map[rune]*replacerNode
	repl     string
	terminal bool
}

// replacerRuneChild 是根节点非 ASCII 子节点（rune → *replacerNode），构造期
// 按 rune 升序排序，首字符非 ASCII 时二分查找替代 map[rune] 查找。
type replacerRuneChild struct {
	rn   rune
	node *replacerNode
}

// Replacer 多模式字符串替换器。
// 与 strings.Replacer 的差异：按 rune 对齐匹配（不撕裂 UTF-8），
// 且同一起点恒取最长匹配。
type Replacer struct {
	root *replacerNode
	// ascii 是 root 的 ASCII 首字符直查表：无命中文本占绝大多数，逐 rune
	// DecodeRuneInString + map[rune] 查找是热路径大头；ASCII 字节 < 0x80
	// 直接数组索引（免解码、免哈希）。
	ascii [utf8.RuneSelf]*replacerNode
	// nonASCII 是 root 的非 ASCII 子节点（构造期按 rune 升序排序）：首字符
	// 非 ASCII（中文/日文遮罩词表）时二分查找替代 map[rune] 查找。
	nonASCII []replacerRuneChild
}

// NewReplacer 创建多模式替换器：patterns[i] 命中的子串替换为 repls[i]。
// 两者长度必须一致；空 pattern 或 nil patterns（不替换任何词）的处理见
// 返回值。同名 pattern 后写覆盖先写。
func NewReplacer(patterns, repls []string) (*Replacer, error) {
	if len(patterns) != len(repls) {
		return nil, errors.Newf("stringx: patterns 数 %d 与 repls 数 %d 不一致", len(patterns), len(repls))
	}
	root := &replacerNode{}
	for i, p := range patterns {
		if p == "" {
			return nil, errors.Newf("stringx: pattern 不能为空串（索引 %d）", i)
		}
		if !utf8.ValidString(p) {
			return nil, errors.Newf("stringx: pattern 含非法 UTF-8 序列（索引 %d）", i)
		}
		node := root
		for _, r := range p {
			if node.children == nil {
				node.children = make(map[rune]*replacerNode)
			}
			next := node.children[r]
			if next == nil {
				next = &replacerNode{}
				node.children[r] = next
			}
			node = next
		}
		node.terminal = true
		//nolint:gosec // G602 误报：等长性已在函数入口校验（len(patterns) != len(repls) 即返回）
		node.repl = repls[i]
	}
	r := &Replacer{root: root}
	for rn, child := range root.children {
		if rn < utf8.RuneSelf {
			r.ascii[rn] = child
			continue
		}
		r.nonASCII = append(r.nonASCII, replacerRuneChild{rn: rn, node: child})
	}
	sort.Slice(r.nonASCII, func(i, j int) bool { return r.nonASCII[i].rn < r.nonASCII[j].rn })
	return r, nil
}

// rootRuneChild 返回根节点对非 ASCII rune rn 的子节点：排序切片二分查找
// （root.children 是 map，热路径哈希查找换成连续内存二分）。
func (r *Replacer) rootRuneChild(rn rune) *replacerNode {
	lo, hi := 0, len(r.nonASCII)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		switch {
		case r.nonASCII[mid].rn < rn:
			lo = mid + 1
		case r.nonASCII[mid].rn > rn:
			hi = mid
		default:
			return r.nonASCII[mid].node
		}
	}
	return nil
}

// NewMask 创建遮罩替换器：把 words 中每个词替换为等 rune 数的 mask 串。
// 用于敏感词遮罩场景，是 NewReplacer 的薄壳。
func NewMask(words []string, mask rune) (*Replacer, error) {
	repls := make([]string, len(words))
	for i, w := range words {
		repls[i] = strings.Repeat(string(mask), utf8.RuneCountInString(w))
	}
	return NewReplacer(words, repls)
}

// Replace 按 trie 最长匹配扫描 text 并替换。
// 按 rune 边界迭代：未命中的 rune 原字节保留（非法 UTF-8 序列不被
// 改写为 U+FFFD），命中的词整体替换。
func (r *Replacer) Replace(text string) string {
	if r == nil || r.root == nil || len(r.root.children) == 0 {
		return text
	}
	// 惰性构建：无命中时直接返回原串（0 分配、0 字节写出）——敏感词遮罩等
	// 场景绝大多数文本都不命中，旧实现无条件 Grow(len(text)) 并逐 rune
	// 回写整段，无命中路径也整段拷贝。首次命中后才建 Builder，且未命中
	// 区间按段一次写出（不再逐 rune WriteString）。
	var b strings.Builder
	built := false
	start := 0 // 上一个替换点之后尚未写出的区间起点
	for i := 0; i < len(text); {
		node := r.root
		lastEnd, lastRepl := -1, ""
		firstSize := 0
		for j := i; j < len(text); {
			var size int
			var next *replacerNode
			if j == i {
				if b := text[j]; b < utf8.RuneSelf {
					// 根层 ASCII 直查（node == r.root）：免 DecodeRune + map 哈希
					size = 1
					next = r.ascii[b]
				} else {
					// 根层非 ASCII：排序切片二分查找替代 map[rune]
					var rn rune
					rn, size = utf8.DecodeRuneInString(text[j:])
					next = r.rootRuneChild(rn)
				}
			} else {
				var rn rune
				rn, size = utf8.DecodeRuneInString(text[j:])
				next = node.children[rn]
			}
			if j == i {
				firstSize = size
			}
			if next == nil {
				break
			}
			node = next
			j += size
			if node.terminal {
				lastEnd, lastRepl = j, node.repl
			}
		}
		if lastEnd > 0 {
			if !built {
				b.Grow(len(text))
				built = true
			}
			b.WriteString(text[start:i])
			b.WriteString(lastRepl)
			i = lastEnd
			start = i
			continue
		}
		// 未命中的 rune：复用首轮解码的宽度推进（旧实现回落分支再次
		// DecodeRuneInString 解同一个 rune）；按原始字节宽度跳过，非法
		// UTF-8 序列原样保留不被改写为 U+FFFD。
		i += firstSize
	}
	if !built {
		return text
	}
	b.WriteString(text[start:])
	return b.String()
}
