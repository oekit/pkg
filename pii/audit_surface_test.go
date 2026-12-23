package pii

import (
	"strings"
	"testing"
)

// SurfaceAudit（#834）：服务端审计/访问日志面的登记与缺省开启（不变量 1：
// 默认全开）、ParseSurfaces 可解析、Apply 在开启/关闭时按既有面语义处置。
func TestSurfaceAudit(t *testing.T) {
	restore(t)
	if !SurfaceAll.Has(SurfaceAudit) {
		t.Fatal("SurfaceAll 应含 SurfaceAudit（默认全开）")
	}
	if err := ValidateSurface(SurfaceAudit); err != nil {
		t.Fatalf("SurfaceAudit 应已登记: %v", err)
	}
	if !SurfaceEnabled(SurfaceAudit) {
		t.Fatal("SurfaceAudit 缺省应开启")
	}

	ss, err := ParseSurfaces("audit")
	if err != nil {
		t.Fatalf("ParseSurfaces(audit) 应可解析: %v", err)
	}
	if !ss.Has(SurfaceAudit) {
		t.Fatal("解析结果应含 SurfaceAudit")
	}
	if ss.Has(SurfaceInput) || ss.Has(SurfaceOutput) || ss.Has(SurfaceToolResults) {
		t.Fatal("只解析 audit 时不应带上其它面")
	}

	// 缺省开启：审计面文本被处置（与其它面一致）。
	text := "user " + synMobile + " logged in"
	got, blocked := Apply(SurfaceAudit, text)
	if got == text || blocked {
		t.Fatalf("缺省开启时 Apply(SurfaceAudit) 应打码且不阻断，got=%q blocked=%v", got, blocked)
	}
	if strings.Contains(got, synMobile) {
		t.Fatalf("审计面输出仍含手机号: %q", got)
	}

	// 关闭审计面：原样透传且不阻断。
	setSurfacesForTest(t, SurfaceAll&^mustBit(t, SurfaceAudit))
	got, blocked = Apply(SurfaceAudit, text)
	if got != text || blocked {
		t.Fatalf("关闭审计面应原样透传且不阻断，got=%q blocked=%v", got, blocked)
	}
	// 其它面不受影响。
	if !SurfaceEnabled(SurfaceInput) {
		t.Fatal("只关 audit 不应影响 input 面")
	}
}

func mustBit(t *testing.T, s Surface) SurfaceSet {
	t.Helper()
	bit, err := SurfaceBit(s)
	if err != nil {
		t.Fatalf("SurfaceBit(%q): %v", s, err)
	}
	return bit
}
