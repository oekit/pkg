package procx

import "testing"

// TestEnvAllowedWindowsCaseFold（#854）：windows 分支先大写归一查表——
// 混合大小写键（原 SystemRoot/windir/ComSpec）对任何合法大小写的父变量名
// 都必须命中；非 windows 平台保持精确匹配。
func TestEnvAllowedWindowsCaseFold(t *testing.T) {
	withCaseFold(t, true)
	for _, name := range []string{
		"SYSTEMROOT", "SystemRoot", "systemroot",
		"WINDIR", "windir",
		"COMSPEC", "ComSpec",
		"USERPROFILE", "userprofile",
		"LOCALAPPDATA", "localappdata",
		"Path", "PATH", "http_proxy",
	} {
		if !envAllowed(name) {
			t.Errorf("windows 下 envAllowed(%q) 应为 true", name)
		}
	}
	if envAllowed("SECRET_TOKEN") {
		t.Error("白名单外变量不应放行")
	}

	withCaseFold(t, false)
	if envAllowed("SystemRoot") || envAllowed("windir") || envAllowed("ComSpec") {
		t.Error("非 windows 平台仅精确匹配表键（混合大小写名不应命中）")
	}
	if !envAllowed("PATH") || !envAllowed("http_proxy") {
		t.Error("非 windows 平台精确表键应命中")
	}
}
