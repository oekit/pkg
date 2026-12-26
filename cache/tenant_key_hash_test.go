package cache

import "testing"

// TestTenantKeyColonCollisionDocumentedAndHashVariant（#861）：TenantKey 段含
// 冒号仍会碰撞（文档已补 ⚠️ 警示，契约要求改用 TenantKeyHash）；无歧义变体
// TenantKeyHash 对冒号形态必须产出不同 key。
func TestTenantKeyColonCollisionDocumentedAndHashVariant(t *testing.T) {
	a, b := TenantKeyHash("t:1", "cfg"), TenantKeyHash("t", "1:cfg")
	if a == b {
		t.Fatalf("TenantKeyHash 对含冒号输入仍碰撞: %q", a)
	}
	if got, want := TenantKeyHash("tenant1", "config"), "tenant:7:tenant1:6:config"; got != want {
		t.Fatalf("TenantKeyHash 编码 = %q, want %q", got, want)
	}
	// 确定性 + 不同输入不同 key。
	if TenantKeyHash("t:1", "cfg") != a {
		t.Fatal("TenantKeyHash 应确定性")
	}
	if TenantKeyHash("a", "bc") == TenantKeyHash("ab", "c") {
		t.Fatal("TenantKeyHash 边界歧义: (a,bc) 与 (ab,c) 碰撞")
	}
	if TenantKeyHash("a", "b:c") == TenantKeyHash("a:b", "c") {
		t.Fatal("TenantKeyHash 冒号歧义: (a,b:c) 与 (a:b,c) 碰撞")
	}
}
