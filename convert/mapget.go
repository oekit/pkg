package convert

import (
	"maps"
	"math"
)

// mapget.go —— map[string]any 宽松取值家族（#721）。
//
// 事件载荷/配置面经 JSON 往返后是 map[string]any（数值退化为 float64、
// 嵌套对象退化为 map[string]any），进程内直发又是原生形态——消费方要同时
// 判得到两种形态。此前各宿主各写一套 payloadXxx（goagent-runtime trace 包
// 三份起），本家族把「取值 + 形态收敛」的口径单源到 convert：
//
//   - 严格形态（MapGetString/MapGetBool）：值本就是该形态才返回 true，
//     不做兜底转换——判据面（开关/名称）用严格口径，避免 "false" 字符串
//     被误当 false。
//   - 数值形态（MapGetInt64/MapGetInt）：anyToInt64OK 同一单源，bool/string
//     十进制超集口径与 AnyToInt64 一致。
//   - 收敛形态（MapGetStringMap）：map[string]any → map[string]string，
//     非字符串值走 [AnyToStr] 兜底（维度/标签展示面：数字与布尔也要能进
//     字符串列；nil 值归空串而非字面 "<nil>"，#873 与 AnyToStr #295 同口径）。

// MapGetString 取 m[key] 的 string 形态：仅当值本就是 string 返回 (v, true)，
// 否则 ("", false)。nil map 安全（取不到即 false）。
func MapGetString(m map[string]any, key string) (string, bool) {
	s, ok := m[key].(string)
	return s, ok
}

// MapGetBool 取 m[key] 的 bool 形态：仅当值本就是 bool 返回 (v, true)，
// 否则 (false, false)——缺失与「值不是布尔」合流为 false（判据面只需要
// 「判得不到即按 false」时直接忽略 ok 位）。nil map 安全。
func MapGetBool(m map[string]any, key string) (bool, bool) {
	b, ok := m[key].(bool)
	return b, ok
}

// MapGetInt64 取 m[key] 转 int64，判定走 anyToInt64OK 单源（数值全形态 +
// bool/string 十进制超集，与 AnyToInt64 一致）；第二个返回值 = 是否转换成功，
// 用于区分「字段缺失/形态不对」与「值恰为零」。nil map 安全。
func MapGetInt64(m map[string]any, key string) (int64, bool) {
	return anyToInt64OK(m[key])
}

// MapGetInt 取 m[key] 转 int：口径与 AnyToInt 对齐——int64 成功但超出当前
// 平台 int 表示范围时按「无法转换」返回 (0, false)，不做静默截断回绕。
func MapGetInt(m map[string]any, key string) (int, bool) {
	i, ok := anyToInt64OK(m[key])
	if !ok || i < math.MinInt || i > math.MaxInt {
		return 0, false
	}
	return int(i), true
}

// MapGetStringMap 取 m[key] 收敛成 map[string]string：map[string]any 的
// 非字符串值走 [AnyToStr] 兜底（维度/标签展示面；nil 值归空串 ""，与
// AnyToStr(nil)=="" 同口径，#873——不再渲染成字面 "<nil>"）；原生
// map[string]string 克隆透传（返回副本，调用方改写不污染原值）。取不到
// 或形态不对返回 nil。
func MapGetStringMap(m map[string]any, key string) map[string]string {
	switch v := m[key].(type) {
	case map[string]any:
		out := make(map[string]string, len(v))
		for k, val := range v {
			if s, ok := val.(string); ok {
				out[k] = s
			} else {
				out[k] = AnyToStr(val)
			}
		}
		return out
	case map[string]string:
		return maps.Clone(v)
	}
	return nil
}
