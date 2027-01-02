package redact

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// 2026-12-09：脱敏的判据不是「看起来像打了码」，而是**密文片段一个字符都
// 不许残留**。历史上出过一次真实泄漏（取 Authorization[8:16] 写进审计表），
// 所以这里按「子串不残留」断言，而不是比对整个字符串。
func TestBodyNoCredentialFragmentSurvives(t *testing.T) {
	secrets := []string{
		"Zx9Qm2Wv7Rt4Lp1Nb6Yc3Kd8",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.payload.sig",
		"Hs5Tg0Uj3Iv8Ey2Aw4Mz7Qx9",
		"Bq1Nc6Vf9Kp3Wd7Xr2Ty5Zj8",
	}
	body := `{"password":"` + secrets[0] + `","access_token":"` + secrets[1] + `","x-api-key":"` + secrets[2] + `","nested":{"client_secret":"` + secrets[3] + `"}}`
	out := Body([]byte(body), 8192, "/api/v1/registry/create")
	for _, s := range secrets {
		// 任何 8 字符以上的片段残留都算泄漏
		for i := 0; i+8 <= len(s); i++ {
			if strings.Contains(out, s[i:i+8]) {
				t.Fatalf("密文片段仍残留：%q（原文 %q，输出 %q）", s[i:i+8], s, out)
			}
		}
	}
	if !strings.Contains(out, Masked) {
		t.Fatalf("应出现全量打码标记，输出 %q", out)
	}
}

func TestBodyKeepsNonSensitiveFields(t *testing.T) {
	out := Body([]byte(`{"name":"demo","replicas":3}`), 8192, "/api/v1/project")
	if !strings.Contains(out, "demo") || !strings.Contains(out, "replicas") {
		t.Fatalf("非敏感字段不应被抹掉：%q", out)
	}
}

func TestBodyAuthPathRedactsCode(t *testing.T) {
	body := []byte(`{"code":"authz-code-xyz","state":"ok"}`)
	if got := Body(body, 8192, "/api/v1/auth/callback"); strings.Contains(got, "authz-code-xyz") {
		t.Fatalf("auth 路径下 code 必须脱敏：%q", got)
	}
	// 非 auth 路径下 code 是业务字段，不该被抹（避免误伤）
	if got := Body(body, 8192, "/api/v1/project/create"); !strings.Contains(got, "authz-code-xyz") {
		t.Fatalf("非 auth 路径的 code 不应被误脱敏：%q", got)
	}
}

func TestRawTextRedactsFormBody(t *testing.T) {
	out := RawText("username=bob&password=hunter2&token=abc123")
	if strings.Contains(out, "hunter2") || strings.Contains(out, "abc123") {
		t.Fatalf("表单体敏感值未脱敏：%q", out)
	}
	if !strings.Contains(out, "bob") {
		t.Fatalf("非敏感值不应被抹：%q", out)
	}
}

func TestFingerprintIrreversible(t *testing.T) {
	fp := Fingerprint("Bearer eyJhbGciOiJIUzI1NiJ9.secret.sig")
	if !strings.HasPrefix(fp, "key:") || len(fp) != 12 {
		t.Fatalf("指纹形态不符：%q", fp)
	}
	if strings.Contains(fp, "eyJ") || strings.Contains(fp, "secret") {
		t.Fatalf("指纹不得包含原文片段：%q", fp)
	}
	if Fingerprint("") != "" {
		t.Fatal("空输入应返回空串")
	}
}

// pkg#1003：顶层 JSON 数组（批量接口常见）此前被挡在 JSON 分支外落 RawText，
// 而 RawText 只认 key=value ⇒ 凭证原样透出。
func TestBodyTopLevelArrayRedacts(t *testing.T) {
	secrets := []string{
		"Zx9Qm2Wv7Rt4Lp1Nb6Yc3Kd8",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.batch.sig",
		"Hs5Tg0Uj3Iv8Ey2Aw4Mz7Qx9",
		"Bq1Nc6Vf9Kp3Wd7Xr2Ty5Zj8",
	}
	body := `[{"password":"` + secrets[0] + `","name":"alice"},{"token":"` + secrets[1] + `","nested":[{"client_secret":"` + secrets[2] + `","items":[{"access_token":"` + secrets[3] + `"}]}]}]`
	out := Body([]byte(body), 8192, "/api/v1/project/batch")
	for _, s := range secrets {
		for i := 0; i+8 <= len(s); i++ {
			if strings.Contains(out, s[i:i+8]) {
				t.Fatalf("顶层数组密文片段仍残留：%q（原文 %q，输出 %q）", s[i:i+8], s, out)
			}
		}
	}
	var arr []map[string]interface{}
	if err := json.Unmarshal([]byte(out), &arr); err != nil {
		t.Fatalf("输出应为合法 JSON：%v（输出 %q）", err, out)
	}
	if len(arr) != 2 || arr[0]["name"] != "alice" {
		t.Fatalf("非敏感字段应保留：%q", out)
	}
	if !strings.Contains(out, Masked) {
		t.Fatalf("应出现全量打码标记，输出 %q", out)
	}
}

// 大整数不因 float64 往返丢精度（UseNumber）。
func TestBodyArrayKeepsNumberPrecision(t *testing.T) {
	out := Body([]byte(`[{"id":12345678901234567890,"password":"p"}]`), 8192, "/api/v1/project/batch")
	if !strings.Contains(out, "12345678901234567890") {
		t.Fatalf("数字精度被改写：%q", out)
	}
	if strings.Contains(out, `"p"`) {
		t.Fatalf("密码应被脱敏：%q", out)
	}
}

// pkg#1004：Truncate 按字节硬切会把中文/emoji 腰斩成非法 UTF-8。
func TestTruncateRuneBoundary(t *testing.T) {
	cases := []struct {
		s   string
		max int
	}{
		{"中文测试", 4}, {"中文测试", 5}, {"中文测试", 6},
		{"🙂🙂🙂", 5}, {"🙂🙂🙂", 7}, {"abc中文", 4},
	}
	for _, c := range cases {
		out := Truncate(c.s, c.max)
		if !utf8.ValidString(out) {
			t.Fatalf("Truncate(%q, %d) 产出非法 UTF-8：%q", c.s, c.max, out)
		}
		if !strings.HasSuffix(out, "...") {
			t.Fatalf("Truncate(%q, %d) 应带省略号：%q", c.s, c.max, out)
		}
		if len(out) > c.max+3 {
			t.Fatalf("Truncate(%q, %d) 超出原文预算+省略号：%q", c.s, c.max, out)
		}
		if !strings.HasPrefix(c.s, strings.TrimSuffix(out, "...")) {
			t.Fatalf("Truncate(%q, %d) 不是原文前缀：%q", c.s, c.max, out)
		}
	}
	if got := Truncate("中文", 6); got != "中文" {
		t.Fatalf("未超预算不应截断：%q", got)
	}
	if got := Truncate("中文", 0); got != "中文" {
		t.Fatalf("maxLen<=0 不应截断：%q", got)
	}
}

// Body 的截断路径（中文 JSON）同样必须保持合法 UTF-8。
func TestBodyTruncateKeepsUTF8(t *testing.T) {
	body := []byte(`{"name":"中文名字很长很长","password":"x"}`)
	for _, max := range []int{3, 4, 5, 8, 13, 17} {
		out := Body(body, max, "/api/v1/project")
		if !utf8.ValidString(out) {
			t.Fatalf("Body(max=%d) 产出非法 UTF-8：%q", max, out)
		}
	}
}

// pkg#1005：RawText 的键词表与 IsSensitiveKey 同源——authorization / cookie /
// session / apikey / x-api-key 等此前在非 JSON 表单里原样泄漏。
func TestRawTextKeyVocabularySameAsIsSensitiveKey(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		absent []string
		keep   []string
	}{
		{
			name:   "authorization percent-encoded",
			in:     "authorization=Bearer%20eyJhbGciOiJIUzI1NiJ9.abc.def&user=bob",
			absent: []string{"eyJhbGciOiJIUzI1NiJ9"},
			keep:   []string{"user=bob"},
		},
		{
			name:   "authorization raw space value",
			in:     "authorization=Bearer eyJhbGciOiJIUzI1NiJ9.abc.def",
			absent: []string{"Bearer", "eyJhbGciOiJIUzI1NiJ9.abc.def"},
		},
		{
			name:   "session and cookie",
			in:     "session=sess-abc123&cookie=cook-xyz789",
			absent: []string{"sess-abc123", "cook-xyz789"},
		},
		{
			name:   "apikey and x-api-key",
			in:     "apikey=key-12345&x-api-key=key-67890",
			absent: []string{"key-12345", "key-67890"},
		},
		{
			name:   "api-key and access-key separator variants",
			in:     "api-key=key-abcde&access_key=acc-12345",
			absent: []string{"key-abcde", "acc-12345"},
		},
		{
			name:   "non-sensitive pair does not swallow later sensitive pair",
			in:     "note=hello token=tok-abc123",
			absent: []string{"tok-abc123"},
			keep:   []string{"note=hello"},
		},
	}
	for _, c := range cases {
		out := RawText(c.in)
		for _, s := range c.absent {
			if strings.Contains(out, s) {
				t.Fatalf("%s：凭证片段 %q 仍残留，输出 %q", c.name, s, out)
			}
		}
		for _, s := range c.keep {
			if !strings.Contains(out, s) {
				t.Fatalf("%s：非敏感内容 %q 不应被抹，输出 %q", c.name, s, out)
			}
		}
		if !strings.Contains(out, Masked) {
			t.Fatalf("%s：应出现全量打码标记，输出 %q", c.name, out)
		}
	}
}
