package envx

import (
	"fmt"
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

// ===== 白名单透传校验（#743）=====

// ResolveWhitelistStrict 是 [ResolveWhitelist] 的**严格档**：白名单条目
// 含 "=" 时视为已具形的 K=V 并**逐条过 CheckKVEntry 校验**；**裸键条目**
// （不含 "="，按名从宿主环境取值的那种）也过**同一套键名形态校验**
// （空键 / 首尾空白键拒绝，判据与 K=V 条目的键侧单源于 checkKeyShape）——
// 否则 host 环境表里的畸形键（""、" KEY"）会经裸键条目原样中转进
// 子进程环境表，正是本档要堵的后门。空键（"=value"）、带首尾空白的键
// （" KEY =value"）原样透传是白名单面的后门：容器/子进程拿到的环境变量
// 表里出现空键，宿主侧的键归一/脱敏/审计三面全部对不上（键为空 ⇒ 脱敏
// 跳过、审计无键可记、冲突检测无从比对）。
//
// 非严格档 [ResolveWhitelist] 保留原样（透传不校验）——存量调用方
// 的行为不变；**新代码用本函数**。
//
// 非法条目返回 error（哨兵 [ErrInvalidEntry] 包装，label="whitelist"，
// 错误文案只报**序号**不携值——对齐 [ValidateKVList] 口径）。
//
// 值含 "=" 是合法的（"K=a=b" 的值是 "a=b"）——[CheckKVEntry] 按首个
// "=" 切分，值部分不解释。
//
// 形态合法的输入输出与宽松档逐位一致（严格档只**加堵**畸形形态，
// 不改合法路径）。
func ResolveWhitelistStrict(entries []string) ([]string, error) {
	return ResolveWhitelistFromStrict(os.Environ(), entries)
}

// ResolveWhitelistFromStrict 是 [ResolveWhitelistStrict] 的纯函数形态：
// environ 由调用方提供（测试/自定义来源），判据与严格档一致。
func ResolveWhitelistFromStrict(environ, entries []string) ([]string, error) {
	host := make(map[string]string, len(environ))
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			host[k] = v
		}
	}
	out := make([]string, 0, len(entries))
	for i, entry := range entries {
		if strings.Contains(entry, "=") {
			if _, ok := CheckKVEntry(entry); !ok {
				return nil, fmt.Errorf("%w（whitelist: 第 %d 条）", ErrInvalidEntry, i+1)
			}
			out = append(out, entry)
			continue
		}
		// 裸键条目：同判据过键名形态校验（空键 / 首尾空白拒绝）——
		// 否则畸形键经宿主查表原样中转，严格档被裸键形态绕开。
		if !checkKeyShape(entry) {
			return nil, fmt.Errorf("%w（whitelist: 第 %d 条）", ErrInvalidEntry, i+1)
		}
		if v, ok := host[entry]; ok {
			out = append(out, entry+"="+v)
		}
	}
	return out, nil
}
