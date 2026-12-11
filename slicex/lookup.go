package slicex

import (
	"sort"
)

// ===== 查找面（#737）=====
//
// 泛型查找三件套的自然成员：Contains（成员判定）/ IndexOf（位置定位）/
// Find（谓词查找）。此前本包只有 First——谓词查找有了，但返回裸零值
// 且参数序倒挂（谓词在前、切片变参在后），「没找到」与「找到了零值」
// 调用方分不开：对 []string 找不到返回 ""，与「找到了空串」不可分。
//
// 家族单源纪律：stringx.Contains 是 []string 特化版（stringx/string.go:24），
// 泛型版在本包补齐后，泛型切片判定不再被迫走 stdlib slices.Contains
// （绕开家族单源）或手写 for range 循环。

// Contains 判定 v 是否在 s 中（等值查找，成员判定面）。
//
// nil 切片 / 空切片返回 false。零值元素正常参与判定：
// Contains([]string{""}, "") == true——「找到了零值」与「没找到」在
// 这里本来就是两个不同的布尔结论（与 Find 的 ok 位语义分工见 Find）。
func Contains[E comparable](s []E, v E) bool {
	for _, e := range s {
		if e == v {
			return true
		}
	}
	return false
}

// IndexOf 返回 v 在 s 中首次出现的下标；未命中返回 -1。
//
// nil 切片 / 空切片返回 -1。零值元素正常参与定位：
// IndexOf([]string{""}, "") == 0（命中在首位），与未命中的 -1 分得开。
func IndexOf[E comparable](s []E, v E) int {
	for i, e := range s {
		if e == v {
			return i
		}
	}
	return -1
}

// Find 返回 s 中第一个满足 fn 的元素，第二个返回值 = 是否命中。
//
// 这是查找面的**规范形态**：显式 ok 位让「没找到」与「找到了零值」分得开
// ——裸零值返回（本包的 First）是隐性 footgun，本函数是它的替代形态。
//
// 参数序为 slice-first（与本包 Filter/Map/Partition/GroupBy 一致）；
// 谓词在前的形态是历史遗留（见 First），新代码用本函数。
//
// nil 切片 / 空切片返回 (零值, false)。fn 命中零值元素时返回 (零值, true)
// ——ok 位为 true 表示命中，与未命中的 false 分得开。
func Find[E any](s []E, fn func(E) bool) (E, bool) {
	for _, e := range s {
		if fn(e) {
			return e, true
		}
	}
	var zero E
	return zero, false
}

// ===== 集合原语（#741）=====

// Union 合并两个切片并去重（保序：先 first 后 second）。
//
// 口径与 stringx.Union 逐字对齐（stringx/string.go:263）——
// stringx 是 []string 特化版，本函数是泛型版：同一判据两包两形态的
// 家族分裂在此收口（stringx 两函数保留，下游兼容）。
//
// nil / 空切片返回非 nil 空切片（make 的零长切片）——调用方直接 append
// 即可，不必判 nil。
func Union[T comparable](first, second []T) []T {
	seen := make(map[T]struct{}, len(first)+len(second))
	merged := make([]T, 0, len(first)+len(second))
	for _, e := range first {
		if _, ok := seen[e]; !ok {
			seen[e] = struct{}{}
			merged = append(merged, e)
		}
	}
	for _, e := range second {
		if _, ok := seen[e]; !ok {
			seen[e] = struct{}{}
			merged = append(merged, e)
		}
	}
	return merged
}

// Remove 从 list 中移除 vs 里出现的所有元素（保序，其余元素顺序不变）。
//
// 口径与 stringx.Remove 对齐（stringx/string.go:187）：被移除的元素全部
// 移除（不是只移除首个），未出现在 list 中的 vs 是空操作。
//
// 返回新切片，不修改入参（stringx.Remove 同语义）。
func Remove[T comparable](list []T, vs ...T) []T {
	if len(vs) == 0 {
		return append([]T(nil), list...)
	}
	drop := make(map[T]struct{}, len(vs))
	for _, v := range vs {
		drop[v] = struct{}{}
	}
	out := make([]T, 0, len(list))
	for _, e := range list {
		if _, ok := drop[e]; !ok {
			out = append(out, e)
		}
	}
	return out
}

// ===== 键序化（#748）=====

// SortedKeys 返回 m 的键，按键的字典序升序（确定性）。
//
// 「range map + sort.Strings」是键序化的样板（下游三处手写）——
// 每次 range 的顺序随机 ⇒ 直接拼进签名串 / 缓存 key / 审计日志会让
// 同输入产出不同输出（diff 噪声、快照比对 flaky、缓存命中率玄学下降）。
// 本函数把那三处的判据单源化。
//
// nil / 空 map 返回非 nil 空切片。K 约束为 ~string：键序化按字符串
// 字典序，不要求 K 恰好是 string（具名字符串类型同样适用）。
func SortedKeys[K ~string, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

// SortedKeysFunc 返回 m 的键，按 cmp 给出的顺序升序（确定性）。
//
// 键类型不限于字符串时用本函数（如按数值、按长度、按业务序）。cmp 必须
// 满足严格弱序（与 sort.Slice 的要求一致）——不满足则排序结果未定义。
//
// nil / 空 map 返回非 nil 空切片。
func SortedKeysFunc[K comparable, V any](m map[K]V, cmp func(a, b K) int) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return cmp(keys[i], keys[j]) < 0 })
	return keys
}

// ===== 重复检测（#749）=====

// FirstDuplicate 返回 s 中首次出现的重复元素、它的位次与是否重复。
//
// 「seen map + 首个重复报错」是校验样板（下游多处手写）。本函数把
// 「首个」口径固定下来：**位次 = 该值第二次出现的下标**（即重复被
// 发现的位置），不是首次出现的位置——调用方要报「哪个值重复了」时
// 拿到的就是重复值本身，要报「哪里开始重复」时用位次。
//
// 无重复返回 (零值, -1, false)。nil / 空切片同样返回 (零值, -1, false)。
func FirstDuplicate[T comparable](s []T) (T, int, bool) {
	seen := make(map[T]struct{}, len(s))
	for i, e := range s {
		if _, ok := seen[e]; ok {
			return e, i, true
		}
		seen[e] = struct{}{}
	}
	var zero T
	return zero, -1, false
}
