// Package envx —— K=V 环境变量清单纪律（#722 收编件）。
//
// 「[]string 形态的 K=V 清单」是子进程/容器/凭证面的通用载体，纪律三件套
// 此前在下游三个包各写一份（workspace/spec.go、profile/resolve.go、
// container runner 的白名单解析）：逐条 K=V 形态校验、键冲突即拒不静默覆盖、
// 结果确定性排序、错误文案只报键与序号不携值（值可能是宿主误放的机密）。
// 本包把判据单源化，宿主注入 label 前缀。
//
// 生命周期: Experimental（新立包，API 面未经过第二轮消费方打磨）
package envx

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

var (
	// ErrInvalidEntry 条目不是合法的 K=V 形态（键缺失/键含首尾空白）。
	ErrInvalidEntry = errors.New("envx: 环境变量条目不是合法的 K=V 形态")
	// ErrDuplicateKey 键重复（不静默覆盖——后者顶掉前者是配置漂移的常见根因）。
	ErrDuplicateKey = errors.New("envx: 环境变量键重复（不静默覆盖）")
)

// CheckKVEntry 判一条环境变量条目是合法的 K=V：含 =、键非空且无首尾空白。
// 返回键与合法性；值不解释（可能是宿主误放的机密，不进日志）。
func CheckKVEntry(kv string) (key string, ok bool) {
	k, _, found := strings.Cut(kv, "=")
	if !found || !checkKeyShape(k) {
		return "", false
	}
	return k, true
}

// checkKeyShape 判键名形态合法：非空且无首尾空白。K=V 条目的键侧
// （[CheckKVEntry]）与白名单裸键条目（[ResolveWhitelistFrom]）共用本判据
// ——两个入口不得各说各话，否则白名单会被裸键形态绕开。
func checkKeyShape(k string) bool {
	return strings.TrimSpace(k) != "" && k == strings.TrimSpace(k)
}

// ValidateKVList 逐条校验 entries：每条合法 K=V 且键不重复。
// label 注入错误文案前缀（如 "workspace"）；文案只报序号与键，不携值。
func ValidateKVList(label string, entries []string) error {
	seen := make(map[string]bool, len(entries))
	for i, kv := range entries {
		k, ok := CheckKVEntry(kv)
		if !ok {
			return fmt.Errorf("%w（%s: 第 %d 条）", ErrInvalidEntry, label, i+1)
		}
		if seen[k] {
			return fmt.Errorf("%w（%s: 键 %q）", ErrDuplicateKey, label, k)
		}
		seen[k] = true
	}
	return nil
}

// MergeKVNoOverride 合并两份 K=V 清单：先各自全量校验（形态 + 侧内不重复），
// 跨侧键冲突即拒绝（base 与 extra 都提供了同一个键，覆盖语义不该静默发生）；
// 返回按整条排序的确定性结果（同输入恒同输出、同序）。错误文案不携值。
func MergeKVNoOverride(base, extra []string) ([]string, error) {
	if err := ValidateKVList("base", base); err != nil {
		return nil, err
	}
	// extra 侧内查重先于跨侧冲突判定（#870）：否则 extra 内部重复（base 根本
	// 没有该键）会落入跨侧分支，误报「extra 与 base 都提供了键」。
	if err := ValidateKVList("extra", extra); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(base)+len(extra))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		seen[k] = true
	}
	out := make([]string, 0, len(base)+len(extra))
	out = append(out, base...)
	for _, kv := range extra {
		k, _, _ := strings.Cut(kv, "=")
		if seen[k] {
			return nil, fmt.Errorf("%w（extra 与 base 都提供了键 %q）", ErrDuplicateKey, k)
		}
		seen[k] = true
		out = append(out, kv)
	}
	slices.Sort(out)
	return out, nil
}

// ResolveWhitelist 把白名单条目解析成字面 K=V（严格校验是唯一口径）：
// 条目含 "=" 时视为已具形的 K=V 并**逐条过 CheckKVEntry 校验**；**裸键条目**
// （不含 "="，按名从宿主环境取值）也过**同一套键名形态校验**（空键 / 首尾
// 空白键拒绝，判据与 K=V 条目的键侧单源于 checkKeyShape）——否则 host
// 环境表里的畸形键（""、" KEY"）会经裸键条目原样中转进子进程环境表，正是
// 本校验要堵的后门。空键（"=value"）、带首尾空白的键（" KEY =value"）原样
// 透传会让容器/子进程拿到的环境变量表里出现空键，宿主侧的键归一/脱敏/审计
// 三面全部对不上（键为空 ⇒ 脱敏跳过、审计无键可记、冲突检测无从比对）。
//
// 合法条目中：含 "=" 的条目原样透传；裸键从 os.Environ() 按名取值拼 K=V
// （取不到的名字静默跳过——白名单语义是「放行存在的」，不是「必须存在」）。
//
// 非法条目返回 error（哨兵 [ErrInvalidEntry] 包装，label="whitelist"，
// 错误文案只报**序号**与键不携值——对齐 [ValidateKVList] 口径）。
//
// 重复键（不静默覆盖，#856）：字面 K=V 与裸键条目统一按最终键查重，第二
// 次出现同一键即返回包装 [ErrDuplicateKey] 的错误（只报序号与键）——白名单
// 是要进子进程/部署清单的环境变量，同键多值会依 libc 实现产生不确定取值。
//
// 值含 "=" 是合法的（"K=a=b" 的值是 "a=b"）——[CheckKVEntry] 按首个
// "=" 切分，值部分不解释。
func ResolveWhitelist(entries []string) ([]string, error) {
	return ResolveWhitelistFrom(os.Environ(), entries)
}

// ResolveWhitelistFrom 是 ResolveWhitelist 的纯函数形态：environ 由调用方
// 提供（测试/自定义来源），判据与白名单语义一致（同样严格校验，不存在
// 宽松/严格双档）。environ 内同名键按先到先得取值（#950，与 procx.ChildEnv
// 及 libc getenv 口径一致——子进程实际拿到的就是第一个值）。
func ResolveWhitelistFrom(environ, entries []string) ([]string, error) {
	// #950：environ 内同名键按**先到先得**建表——与 procx.ChildEnv 的去重
	// 纪律及 libc getenv 口径一致（environ 同名两项时子进程实际取首个）。
	// 此前 host[k] = v 后写覆盖前写，envx 解析结论给最后一个值，与实际
	// 生效的子进程环境（第一个值）相反，审计/脱敏账实不符。
	host := make(map[string]string, len(environ))
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			if _, dup := host[k]; !dup {
				host[k] = v
			}
		}
	}
	out := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for i, entry := range entries {
		if strings.Contains(entry, "=") {
			k, ok := CheckKVEntry(entry)
			if !ok {
				return nil, fmt.Errorf("%w（whitelist: 第 %d 条）", ErrInvalidEntry, i+1)
			}
			if seen[k] {
				return nil, fmt.Errorf("%w（whitelist: 第 %d 条，键 %q）", ErrDuplicateKey, i+1, k)
			}
			seen[k] = true
			out = append(out, entry)
			continue
		}
		// 裸键条目：同判据过键名形态校验（空键 / 首尾空白拒绝）——
		// 否则畸形键经宿主查表原样中转，白名单被裸键形态绕开。
		if !checkKeyShape(entry) {
			return nil, fmt.Errorf("%w（whitelist: 第 %d 条）", ErrInvalidEntry, i+1)
		}
		if seen[entry] {
			return nil, fmt.Errorf("%w（whitelist: 第 %d 条，键 %q）", ErrDuplicateKey, i+1, entry)
		}
		seen[entry] = true
		if v, ok := host[entry]; ok {
			out = append(out, entry+"="+v)
		}
	}
	return out, nil
}
