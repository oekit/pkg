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
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"strings"

	"github.com/oekit/pkg/stringx"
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

// rawKVRe 匹配非 JSON 文本（表单 / 查询串 / 日志行）里的 key=value 对。
// 是否是敏感键统一交 IsSensitiveKey 判定——与 JSON 路径共用同一份 sensitiveKeys
// 词表，不再另维护一套正则词表（pkg#1005：两套口径漂移会让 authorization /
// cookie / session / apikey / x-api-key 换 Content-Type 即绕过）。
var rawKVRe = regexp.MustCompile(`([A-Za-z0-9_.\-]+)=([^&\s]+)`)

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
// 键词表与 IsSensitiveKey 同源（含分隔符归一：x-api-key / api.k ey 等）；
// 值以空白续段的形态（authorization=Bearer eyJ...）会整段遮掉，不残留后半截。
func RawText(s string) string {
	matches := rawKVRe.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		if start < last {
			continue // 已落在上一个敏感值的续段里
		}
		key := s[m[2]:m[3]]
		if !IsSensitiveKey(key) {
			continue
		}
		// 值可能含空白分隔的续段（authorization=Bearer eyJ...）：向后吸收
		// 直到遇到 & / 换行 / 串尾，或下一个 key=value 形态（含 '=' 的 token）为止。
		for end < len(s) && (s[end] == ' ' || s[end] == '\t') {
			j := end
			for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			k := j
			for k < len(s) && s[k] != ' ' && s[k] != '\t' && s[k] != '&' && s[k] != '\n' && s[k] != '\r' {
				k++
			}
			if k == j || strings.Contains(s[j:k], "=") {
				break
			}
			end = k
		}
		b.WriteString(s[last:start])
		b.WriteString(key)
		b.WriteString("=")
		b.WriteString(Masked)
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// authPathExtraKeys 授权路径下的额外敏感键：code 太通用（业务里遍地都是），
// 只在 /api/v1/auth/ 前缀下按顶层键强制脱敏。
var authPathExtraKeys = []string{"code", "refresh_token"}

// Body 脱敏请求体并按 maxSize 截断。path 用于判定路径限定的额外敏感键。
// 顶层对象与顶层数组（批量接口常见）都走 JSON 路径递归脱敏；解码用
// json.Number 保留数字原文，避免 float64 往返丢精度。只有真正的非 JSON
// （或顶层标量）才落 RawText 兜底（pkg#1003：顶层数组此前被挡在 JSON 分支外
// 直接落 RawText，而 RawText 只认 key=value，凭证原样透出）。
func Body(body []byte, maxSize int, path string) string {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return Truncate(RawText(string(body)), maxSize)
	}
	// 解码后必须正好到输入末尾：`{"a":1} trailing` 不算合法 JSON，走兜底。
	if _, err := dec.Token(); err != io.EOF {
		return Truncate(RawText(string(body)), maxSize)
	}
	var extra []string
	if strings.HasPrefix(path, "/api/v1/auth/") {
		extra = authPathExtraKeys
	}
	switch t := v.(type) {
	case map[string]interface{}:
		Map(t, extra...)
	case []interface{}:
		// 顶层数组逐元素递归脱敏；path 限定的顶层额外键只对对象形态有意义。
		sanitizeValue(t)
	default:
		// 顶层标量（字符串 / 数字 / 布尔 / null）没有键值结构可脱敏。
		return Truncate(RawText(string(body)), maxSize)
	}
	out, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return Truncate(string(out), maxSize)
}

// Truncate 按字节预算截断 s，发生时追加 "..."；maxLen <= 0 表示不截断。
// maxLen 是**原文预算**（不含省略号，故输出最长 maxLen+3 字节）；切点落在
// 多字节字符中间时按 rune 边界回退（经 stringx.TruncBytes），返回值恒为
// 合法 UTF-8（pkg#1004：此前按字节硬切会把中文/emoji 腰斩成非法 UTF-8）。
func Truncate(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	cut, _ := stringx.TruncBytes(s, maxLen)
	return cut + "..."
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
