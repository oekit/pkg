package convert

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ===== 嵌套路径取值（#738）=====
//
// MapGet 家族全是**单层键**——嵌套 payload（{"a":{"b":{"c":1}}}）的取值
// 此前由各宿主手写断言链（「断言 map[string]any → 取键 → 再断言
// map[string]any → 取键」），链断在哪一环、缺失还是类型不符，判据
// 各宿主自定 ⇒ 同一份嵌套 payload 在不同宿主拿到不同答案。
//
// 本文件把嵌套路径取值收进 MapGet 家族：判据单源（中途遇非 map /
// 键缺失 / 终态类型不符，一律 (nil,false) 不 panic）。

// MapPath 按点分路径（"a.b.c"）取嵌套值，第二个返回值 = 是否命中。
//
// 判据（与单层 MapGet 家族同口径）：
//   - path 为空 ⇒ (nil, false)；
//   - 路径含空段（"a..b" / ".a" / "a."）⇒ (nil, false)；
//   - 中途遇非 map[string]any ⇒ (nil, false)；
//   - 键缺失 ⇒ (nil, false)。
//
// 命中时返回的可能是 nil 值本身（{"a":{"b":null}}）⇒ ok 位为 true 而
// 值为 nil 是合法组合，调用方用 ok 位区分「没有这一层」与「这一层是 null」。
func MapPath(m map[string]any, path string) (any, bool) {
	if m == nil || path == "" {
		return nil, false
	}
	segments := strings.Split(path, ".")
	for _, seg := range segments {
		if seg == "" {
			return nil, false
		}
	}
	var cur any = m
	for _, seg := range segments {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		val, exists := mm[seg]
		if !exists {
			return nil, false
		}
		cur = val
	}
	return cur, true
}

// MapPathString 按点分路径取嵌套值并要求 string 形态。
//
// 严格形态口径（对齐 MapGetString）：值本就是 string 才返回 (v, true)，
// 不做兜底转换——判据面（名称/标识）用严格口径，避免 "false" 字符串被误当。
func MapPathString(m map[string]any, path string) (string, bool) {
	v, ok := MapPath(m, path)
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// MapPathInt64 按点分路径取嵌套值并转 int64。
//
// 数值判定走 anyToInt64OK 单源（数值全形态 + bool/string 十进制超集，
// 与 MapGetInt64 一致）——JSON 往返后 float64 退化也认。
func MapPathInt64(m map[string]any, path string) (int64, bool) {
	v, ok := MapPath(m, path)
	if !ok {
		return 0, false
	}
	return anyToInt64OK(v)
}

// ===== float64 档（#742）=====
//
// MapGet/Opt 家族此前缺 float64 档：JSON 往返后小数一律是 float64，
// 消费方只能挤进 Int64 档（MapGetInt64）⇒ 1.5 被静默截断成 1
// （float64ToInt64OK 不报错，直接 int64(f)）——「小数被吞」是静默的。
//
// 本文件补 float64 档：命中口径与 [AnyToFloat64] 逐形态一致
// （原生 float64 / float32 / int 家族 / uint 家族 / bool / string /
// []byte / json.Number）。

// MapGetFloat64 取 m[key] 的 float64 形态。
//
// 命中口径与 [AnyToFloat64] **逐形态一致**（原生 float64 / float32 /
// int 家族 / uint 家族 / bool / string / []byte / json.Number）：数值归一
// 走 anyToFloat64OK 单源，字符串与字节按十进制浮点解析（与 MapGetInt64
// 的宽松十进制超集同族口径）。
//
// 补这一档的根因：JSON 往返后小数一律是 float64，此前只能挤进
// MapGetInt64（int64 档）⇒ 1.5 被静默截断成 1（float64ToInt64OK
// 不报错，直接 int64(f)）——「小数被吞」是静默的。
func MapGetFloat64(m map[string]any, key string) (float64, bool) {
	return anyToFloat64OK(m[key])
}

// OptFloat64 返回 v 的 float64 形态指针；v 为 nil 或非数值形态时返回 nil。
//
// nil 的含义是「**没有这个字段**」——不是「字段的值是 0.0」
// （与 OptStr / OptInt64 同族语义）。
//
// 数值判定与 AnyToFloat64 共用同一口径：OptFloat64(1.5) 与
// AnyToFloat64(1.5) 都是 1.5，不会一边给指针一边给 0。
func OptFloat64(v any) *float64 {
	f, ok := anyToFloat64OK(v)
	if !ok {
		return nil
	}
	return &f
}

// anyToFloat64OK 是 any→float64 的**唯一实现**：OptFloat64 /
// MapGetFloat64 直接消费 ok 位——「转换不了」与「转换成了 0」在此分得开，
// Opt* 一族靠它不把零值伪装成「没有这个字段」。
//
// 数值判定口径与 [AnyToFloat64] 逐形态一致（含 string / []byte 的
// 十进制浮点解析）；额外支持 json.Number（经 encoding.UnmarshalUseNumber
// 进来的数值形态）。
func anyToFloat64OK(v any) (float64, bool) {
	switch val := v.(type) {
	case nil:
		return 0, false
	case bool:
		// 与 anyToInt64OK 的 bool 档同口径：true=1 / false=0。
		if val {
			return 1, true
		}
		return 0, true
	case float64:
		return val, true
	case float32:
		return float64(val), true
	case int:
		return float64(val), true
	case int8:
		return float64(val), true
	case int16:
		return float64(val), true
	case int32:
		return float64(val), true
	case int64:
		return float64(val), true
	case uint:
		return float64(val), true
	case uint8:
		return float64(val), true
	case uint16:
		return float64(val), true
	case uint32:
		return float64(val), true
	case uint64:
		return float64(val), true
	case string:
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return 0, false
		}
		return f, true
	case []byte:
		f, err := strconv.ParseFloat(string(val), 64)
		if err != nil {
			return 0, false
		}
		return f, true
	case json.Number:
		f, err := val.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	}
	return 0, false
}
