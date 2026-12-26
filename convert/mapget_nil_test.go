package convert

import "testing"

// TestMapGetStringMapNilValueEmpty（#873）：map[string]any 里的 nil 值归空串
// ""（与 AnyToStr(nil)=="" #295 同口径），不渲染成 Go 内部表示字面 "<nil>"。
func TestMapGetStringMapNilValueEmpty(t *testing.T) {
	payload := map[string]any{
		"labels": map[string]any{
			"region":  "cn-north",
			"owner":   nil,
			"version": float64(3),
		},
	}
	out := MapGetStringMap(payload, "labels")
	if out == nil {
		t.Fatal("labels 应解析为非 nil map")
	}
	if got, ok := out["owner"]; !ok || got != "" {
		t.Fatalf("nil 值 = (%q, exists=%v), want (\"\", true)（不得为 \"<nil>\"）", got, ok)
	}
	if out["owner"] == "<nil>" {
		t.Fatal("nil 值仍渲染成字面 <nil>")
	}
	if out["region"] != "cn-north" || out["version"] != "3" {
		t.Fatalf("其他字段受影响: %v", out)
	}
	if AnyToStr(nil) != out["owner"] {
		t.Fatalf("与 AnyToStr(nil)=%q 口径不一致: got %q", AnyToStr(nil), out["owner"])
	}
}
