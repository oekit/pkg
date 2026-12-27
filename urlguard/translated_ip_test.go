package urlguard

import (
	"errors"
	"testing"
)

// #919 回归钉：IPv4-translated 形态（RFC 2765 SIIT，::ffff:0:0:0/96）此前绕过
// 全部 IP 判定——net.IP.To4 只认规范 mapped 形态（::ffff:a.b.c.d），
// ::ffff:0:a.b.c.d 落不进 To4 归一，blockedCIDRs 又缺此段，整段放行。
// 现阻断清单补 ::ffff:0:0:0/96：CheckURL / CheckHost / CheckIP / IsBlockedIP
// 同口径整段拒绝（含云 metadata 169.254.169.254 的 translated 形态），
// 负对照（公网 IPv6 / 规范 mapped 公网 IPv4）不得误伤。
func TestIPv4Translated_Blocked(t *testing.T) {
	g := mustGuard(t)
	blocked := []struct {
		host string
		url  string
	}{
		{"::ffff:0:127.0.0.1", "http://[::ffff:0:127.0.0.1]/hook"},             // translated loopback
		{"::ffff:0:7f00:1", "http://[::ffff:0:7f00:1]/hook"},                   // 同上（十六进制写法）
		{"::ffff:0:169.254.169.254", "http://[::ffff:0:169.254.169.254]/hook"}, // translated 云 metadata
		{"::ffff:0:10.0.0.1", "http://[::ffff:0:10.0.0.1]/hook"},               // translated RFC1918
		{"::ffff:0:8.8.8.8", "http://[::ffff:0:8.8.8.8]/hook"},                 // 整段阻断（公网 IPv4 的 translated 形态亦不放行）
	}
	for _, c := range blocked {
		if err := g.CheckURL(c.url); err == nil {
			t.Errorf("CheckURL(%q) 应被阻断（IPv4-translated，RFC 2765）", c.url)
		} else if !errors.Is(err, ErrBlockedRange) {
			t.Errorf("CheckURL(%q) err = %v, want ErrBlockedRange", c.url, err)
		}
		if err := g.CheckHost(c.host); err == nil {
			t.Errorf("CheckHost(%q) 应被阻断", c.host)
		}
		ip := mustParseIP(t, c.host)
		if err := g.CheckIP(ip); err == nil {
			t.Errorf("CheckIP(%q) 应被阻断", c.host)
		}
		if !IsBlockedIP(ip) {
			t.Errorf("IsBlockedIP(%q) = false, want true", c.host)
		}
	}

	// 负对照：公网 IPv6 与规范 mapped 公网 IPv4 仍放行。
	for _, host := range []string{"2606:4700:4700::1111", "2001:4860:4860::8888"} {
		if err := g.CheckHost(host); err != nil {
			t.Errorf("CheckHost(%q) 应放行（负对照），got %v", host, err)
		}
		if IsBlockedIP(mustParseIP(t, host)) {
			t.Errorf("IsBlockedIP(%q) = true, want false（负对照）", host)
		}
	}
	if err := g.CheckIP(mustParseIP(t, "::ffff:8.8.8.8")); err != nil {
		t.Errorf("规范 mapped 公网 IPv4 应放行（负对照），got %v", err)
	}
}

// 阻断清单单源（BlockedCIDRSpecs）显式登记 ::ffff:0:0:0/96，避免跨仓消费面
// 取清单后重新漏掉该段。
func TestBlockedCIDRSpecs_ContainsIPv4Translated(t *testing.T) {
	want := "::ffff:0:0:0/96"
	for _, spec := range BlockedCIDRSpecs() {
		if spec == want {
			return
		}
	}
	t.Fatalf("BlockedCIDRSpecs() 缺少 %s（IPv4-translated，RFC 2765）", want)
}
