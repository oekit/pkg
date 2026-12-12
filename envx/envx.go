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
// （[CheckKVEntry]）与白名单严格档的**裸键条目**（[ResolveWhitelistFromStrict]）
// 共用本判据——两个入口不得各说各话，否则严格档会被裸键形态绕开。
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
	seen := make(map[string]bool, len(base)+len(extra))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		seen[k] = true
	}
	out := make([]string, 0, len(base)+len(extra))
	out = append(out, base...)
	for i, kv := range extra {
		k, ok := CheckKVEntry(kv)
		if !ok {
			return nil, fmt.Errorf("%w（extra: 第 %d 条）", ErrInvalidEntry, i+1)
		}
		if seen[k] {
			return nil, fmt.Errorf("%w（extra 与 base 都提供了键 %q）", ErrDuplicateKey, k)
		}
		seen[k] = true
		out = append(out, kv)
	}
	slices.Sort(out)
	return out, nil
}

// ResolveWhitelist 把白名单条目解析成字面 K=V：条目含 = 时视为已具形的
// K=V 原样透传；否则视为宿主环境变量名，从 os.Environ() 取值拼 K=V
// （取不到的名字静默跳过——白名单语义是「放行存在的」，不是「必须存在」）。
func ResolveWhitelist(entries []string) []string {
	return ResolveWhitelistFrom(os.Environ(), entries)
}

// ResolveWhitelistFrom 是 ResolveWhitelist 的纯函数形态：environ 由调用方
// 提供（测试/自定义来源），判据与白名单语义一致。
func ResolveWhitelistFrom(environ, entries []string) []string {
	host := make(map[string]string, len(environ))
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			host[k] = v
		}
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.Contains(entry, "=") {
			out = append(out, entry)
			continue
		}
		if v, ok := host[entry]; ok {
			out = append(out, entry+"="+v)
		}
	}
	return out
}
