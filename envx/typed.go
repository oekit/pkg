package envx

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// ===== 强类型解析件（#739）=====
//
// envx 此前只有 KV **清单**纪律（逐条 K=V 形态校验/键冲突即拒不静默覆盖/
// 确定性排序/白名单解析），没有**取值**侧的强类型解析件——
// 「这个开关是不是开着」「这个超时是多少」此前由各宿主各写一份
// os.Getenv + strconv 兜底，真值集（1/true/yes/on）各家自定 ⇒
// 同一份配置在不同宿主得到不同的布尔结论。
//
// 本文件把取值侧的判据单源化：真值集**逐字冻结**（见下表），
// 缺省/空串/非法三态语义各自明确。

// 真值集（**逐字冻结**，大小写不敏感）：
//
//	真：1 / true / yes / on
//	假：0 / false / no / off
//
// 冻结理由（家族惯例）：真值集是**配置契约**——同一份 .env / 容器 env
// 在不同宿主必须得到同一结论。历史上各宿主自定集合（有的只认 "1"，
// 有的只认 "true"），配置作者无从得知哪一份被认 ⇒ 同一份配置在
// A 服务开着、在 B 服务关着，且两边都「正常」。
//
// 本表一旦发布即冻结：新增别名（如 "y"/"n"）是**破坏性变更**
// （已按另一套集合写的配置会静默翻转），须走 BREAKING + 公告。
var (
	truthyValues = map[string]bool{
		"1": true, "true": true, "yes": true, "on": true,
	}
	falsyValues = map[string]bool{
		"0": true, "false": true, "no": true, "off": true,
	}
)

// Bool 取环境变量的布尔值。
//
// 三态语义：
//   - **未设**（os.LookupEnv 报不存在）⇒ 返回缺省 def，无错误；
//   - **空串**（设了但值为空）⇒ 同未设，返回 def，无错误
//     （容器编排里 FOO= 与不设 FOO 语义相同）；
//   - **值不在真值集内** ⇒ 返回 (false, error)，错误只报**变量名**
//     与「不在真值集内」，**不携值**（值可能是宿主误放的机密）。
//
// 真值集逐字冻结，见本文件的 truthyValues / falsyValues 注释。
func Bool(name string, def bool) (bool, error) {
	raw, ok := os.LookupEnv(name)
	if !ok || raw == "" {
		return def, nil
	}
	key := strings.ToLower(strings.TrimSpace(raw))
	if truthyValues[key] {
		return true, nil
	}
	if falsyValues[key] {
		return false, nil
	}
	return false, fmt.Errorf("envx: 环境变量 %s 的值不在真值集内（真：1/true/yes/on，假：0/false/no/off）", name)
}

// Duration 取环境变量的时长值。
//
// 三态语义与 [Bool] 一致：未设 / 空串 ⇒ 返回缺省 def，无错误；
// 非法值 ⇒ 返回 (0, error)，错误只报**变量名**，不携值。
//
// 解析走 stdlib time.ParseDuration（"300ms" / "1h30m" / "-5s"）。
func Duration(name string, def time.Duration) (time.Duration, error) {
	raw, ok := os.LookupEnv(name)
	if !ok || raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("envx: 环境变量 %s 的值不是合法时长", name)
	}
	return d, nil
}

// Float 取环境变量的浮点值（#831）。
//
// 三态语义与 [Bool] 一致：未设 / 空串 ⇒ 返回缺省 def，无错误；
// 非法值 ⇒ 返回 (0, error)，错误只报**变量名**，不携值。
//
// 严格解析：走 stdlib strconv.ParseFloat(strings.TrimSpace(raw), 64)，
// 尾部垃圾（如 "0.5abc"）判非法——不走 fmt.Sscanf（会把 "0.5abc" 静默
// 接受为 0.5）。NaN / ±Inf 一律拒绝（不能作配置值：参与比较恒不等，
// 序列化也失败，且难在日志里辨别）；十六进制浮点等 ParseFloat 接受的
// 非常规写法按 ParseFloat 语义放行。
func Float(name string, def float64) (float64, error) {
	raw, ok := os.LookupEnv(name)
	if !ok || raw == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("envx: 环境变量 %s 的值不是合法浮点数", name)
	}
	return f, nil
}

// Int 取环境变量的整数值。
//
// 三态语义与 [Bool] 一致：未设 / 空串 ⇒ 返回缺省 def，无错误；
// 非法值 ⇒ 返回 (0, error)，错误只报**变量名**，不携值。
//
// 解析走 stdlib strconv.Atoi（十进制，可带符号）。
func Int(name string, def int) (int, error) {
	raw, ok := os.LookupEnv(name)
	if !ok || raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("envx: 环境变量 %s 的值不是合法整数", name)
	}
	return n, nil
}
