// Package redact 提供请求体与日志字段的敏感信息脱敏原语。
//
// 2026-12-09 收敛：此前 6 个服务仓各存一份 sanitizeBody（其中 5 份 md5 完全
// 相同、engine 一份变体），凭证脱敏口径随各仓独立漂移——已实测到一次真实
// 泄漏（engine 27f9c52：operator 回落曾取 Authorization[8:16]，把 JWT/API key
// 的一段明文写进审计表）。
//
// ★ 为什么**没有**直接用 pkg/stringx.Masker 或 pkg/pii：
// Masker 的定位口径是「保留首尾各不超过 4 字符作为定位线索」——对手机号/工号
// 这类定位字段合适，对凭证则等于重新泄漏一段明文。凭证要不可复原、PII 要可
// 定位，两者目标不同，不能复用同一原语。本包对凭证一律全量打码为
// ***REDACTED***，不保留任何字符。
//
// 生命周期: Experimental——新落地子包（#989，0 消费方），API 面待服务仓接入反馈后定型，先不承诺兼容。
package redact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
)

// Masked 是凭证类字段的替换值：全量替换，不保留前缀/后缀。
const Masked = "***REDACTED***"

// sensitiveKeys 敏感键子集（小写子串匹配）。子串口径是刻意的：
// refresh_token / access_token / x-api-key / client_secret 这类派生键
// 必须一并命中，精确匹配会漏。
var sensitiveKeys = []string{
	"password", "passwd", "pwd",
	"token", "secret", "credential",
	"api_key", "apikey", "api_token",
	"access_key", "private_key", "secret_key",
	"authorization", "cookie", "session",
	"signature",
}

// rawSecretRe 兜底非 JSON 请求体（表单 / 查询串）里的敏感键值对。
var rawSecretRe = regexp.MustCompile(
	`(?i)(password|passwd|pwd|token|secret|api_key|api_token|access_key|private_key|credential|signature)=([^&\s]+)`)

// normalizeKey 把键名归一为小写并折叠分隔符：x-api-key / X_API_KEY /
// x.api.key 都必须命中 api_key 这一类。原实现只做小写化，`x-api-key`
// 这类连字符写法会整条漏脱敏（2026-12-09 收敛时由测试实测发现）。
func normalizeKey(k string) string {
	k = strings.ToLower(k)
	k = strings.NewReplacer("-", "_", ".", "_", " ", "_").Replace(k)
	return k
}

// IsSensitiveKey 判定键名是否属于凭证类（归一化后子串匹配）。
func IsSensitiveKey(k string) bool {
	lk := normalizeKey(k)
	for _, s := range sensitiveKeys {
		if strings.Contains(lk, s) {
			return true
		}
	}
	return false
}

// Map 就地脱敏 map（递归进嵌套 map / 数组）。extraTopKeys 是路径限定的
// 额外顶层敏感键（如 auth 路由下的 code / refresh_token）。
func Map(m map[string]interface{}, extraTopKeys ...string) {
	sanitizeMap(m)
	for _, k := range extraTopKeys {
		if _, ok := m[k]; ok {
			m[k] = Masked
		}
	}
}

func sanitizeMap(m map[string]interface{}) {
	for k, v := range m {
		if IsSensitiveKey(k) {
			m[k] = Masked
			continue
		}
		m[k] = sanitizeValue(v)
	}
}

func sanitizeValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		sanitizeMap(t)
		return t
	case []interface{}:
		for i := range t {
			t[i] = sanitizeValue(t[i])
		}
		return t
	default:
		return v
	}
}

// RawText 兜底脱敏非 JSON 文本（表单 / 查询串）里的敏感键值对。
func RawText(s string) string {
	return rawSecretRe.ReplaceAllString(s, "$1="+Masked)
}

// authPathExtraKeys 授权路径下的额外敏感键：code 太通用（业务里遍地都是），
// 只在 /api/v1/auth/ 前缀下按顶层键强制脱敏。
var authPathExtraKeys = []string{"code", "refresh_token"}

// Body 脱敏请求体并按 maxSize 截断。path 用于判定路径限定的额外敏感键。
// 语义与收敛前的 6 份 sanitizeBody 逐字等价，差别只在单源实现。
func Body(body []byte, maxSize int, path string) string {
	var m map[string]interface{}
	if err := json.Unmarshal(body, &m); err != nil {
		return Truncate(RawText(string(body)), maxSize)
	}
	var extra []string
	if strings.HasPrefix(path, "/api/v1/auth/") {
		extra = authPathExtraKeys
	}
	Map(m, extra...)
	out, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return Truncate(string(out), maxSize)
}

// Truncate 按字节截断（附省略号）；maxLen <= 0 表示不截断。
func Truncate(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// Fingerprint 返回凭证头的不可逆短指纹（8 hex），用于「记住是谁来访」
// 但不泄漏凭证本身。空输入返回空串。
func Fingerprint(v string) string {
	if v == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(v))
	return "key:" + hex.EncodeToString(sum[:4])
}
