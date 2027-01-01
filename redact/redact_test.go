package redact

import (
	"strings"
	"testing"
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
