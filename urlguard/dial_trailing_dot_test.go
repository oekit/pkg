package urlguard

import (
	"context"
	"errors"
	"net"
	"testing"
)

// TestDialFunc_TrailingDotFQDNAgreesWithLayer1（#867）：层 1 放行的公网
// FQDN 尾点形态，拨号面的 resolve 也必须同一结论（不得被误判成 exotic IPv4
// 字面量），且传给底层拨号器。
func TestDialFunc_TrailingDotFQDNAgreesWithLayer1(t *testing.T) {
	g := withFakeLookup(t, mustGuard(t))
	if err := g.CheckHost("example.com."); err != nil {
		t.Fatalf("层 1 应放行公网 FQDN 尾点: %v", err)
	}
	var lookedUp string
	g.lookup = func(_ context.Context, host string) ([]net.IP, error) {
		lookedUp = host
		return []net.IP{publicIPv4}, nil
	}
	called := false
	dial := g.DialFunc(func(context.Context, string, string) (net.Conn, error) {
		called = true
		return nil, errors.New("stop here")
	})
	_, err := dial(context.Background(), "tcp", "example.com.:443")
	if errors.Is(err, ErrExoticLiteral) {
		t.Fatalf("FQDN 尾点被拨号面误判成 exotic IPv4 字面量: %v", err)
	}
	if !called {
		t.Fatalf("层 1 放行的 FQDN 尾点应放行到拨号器，got err=%v", err)
	}
	if lookedUp != "example.com" {
		t.Fatalf("resolve 使用 host = %q, want 归一后的 %q", lookedUp, "example.com")
	}
	// 对照：真 exotic IPv4 字面量仍须在拨号面拒绝。
	if _, err := dial(context.Background(), "tcp", "127.1:80"); !errors.Is(err, ErrExoticLiteral) {
		t.Fatalf("真 exotic IPv4 字面量应 ErrExoticLiteral, got %v", err)
	}
}
