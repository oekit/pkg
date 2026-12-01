package cache

// LocalCache.Refresh 的 Source 未配置 fail-fast 测试（2026-12-02 第七轮审计·
// 数据族 条目 2）：与 redisx#215 的 RedisCache.Refresh 对齐——两者均空时入口
// 返回 error，在 Del 之前拦截，既有条目不被误清。契约面由 cachetest 场景
// refresh_source_not_configured 跨后端钉住，本文件是 LocalCache 直连的行为钉。

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestLocalCache_RefreshFailFastWithoutSource 未配置 Source/SourceWithTTL 时
// Refresh 必须 fail-fast：返回 error（文案对齐 redisx#215）且**在 Del 之前
// 拦截**——既有条目保持可读，不被「先 Del 再 (nil, nil)」静默清空。
func TestLocalCache_RefreshFailFastWithoutSource(t *testing.T) {
	ctx := context.Background()
	c := NewLocalCache(LocalConfig[string]{TTL: time.Minute, NoBackgroundSweep: true})
	t.Cleanup(func() { _ = c.Close(ctx) })

	v := "v0"
	if err := c.Set(ctx, "k", &v); err != nil {
		t.Fatalf("Set: %v", err)
	}

	got, err := c.Refresh(ctx, "k")
	if err == nil {
		t.Fatalf("未配置回源时 Refresh 必须 fail-fast 返回 error，got (%v, nil)", got)
	}
	if got != nil {
		t.Fatalf("Refresh fail-fast 时不得返回值，got %v", got)
	}
	if !strings.Contains(err.Error(), "Source not configured") {
		t.Fatalf("错误文案应对齐 redisx#215（cache Refresh: Source not configured），got %q", err.Error())
	}

	// fail-fast 发生在 Del 之前：既有条目保持可读（不被误清）。
	still, hit, err := c.GetEx(ctx, "k")
	if err != nil || !hit || still == nil || *still != "v0" {
		t.Fatalf("fail-fast 必须在 Del 之前拦截：既有条目应保持可读，got (%v, %v, %v)", still, hit, err)
	}
}

// TestLocalCache_RefreshWorksWhenSourceWithTTLConfigured 只配 SourceWithTTL
// （无 Source）也算「已配置回源」——Refresh 正常删除重载，不 fail-fast。
func TestLocalCache_RefreshWorksWhenSourceWithTTLConfigured(t *testing.T) {
	ctx := context.Background()
	c := NewLocalCache(LocalConfig[string]{
		TTL:               time.Minute,
		NoBackgroundSweep: true, // 语义不依赖清扫协程（同文件首测注释）
		SourceWithTTL: func(ctx context.Context, key string) (*string, time.Duration, error) {
			v := "fresh"
			return &v, time.Minute, nil
		},
	})
	t.Cleanup(func() { _ = c.Close(ctx) })

	v := "v0"
	if err := c.Set(ctx, "k", &v); err != nil {
		t.Fatalf("Set: %v", err)
	}

	got, err := c.Refresh(ctx, "k")
	if err != nil {
		t.Fatalf("SourceWithTTL 已配置时 Refresh 不应 fail-fast，got %v", err)
	}
	if got == nil || *got != "fresh" {
		t.Fatalf("Refresh 应取回 SourceWithTTL 新值，got %v", got)
	}
}

// TestLocalCache_RefreshWorksWhenSourceConfigured 构造期 Source 在位时
// Refresh 维持既有行为（删除重载返回新值）——fail-fast 只针对两皆空。
func TestLocalCache_RefreshWorksWhenSourceConfigured(t *testing.T) {
	ctx := context.Background()
	c := NewLocalCache(LocalConfig[string]{
		TTL:               time.Minute,
		NoBackgroundSweep: true, // 语义不依赖清扫协程（同文件首测注释）
		Source: func(ctx context.Context, key string) (*string, error) {
			v := "fresh"
			return &v, nil
		},
	})
	t.Cleanup(func() { _ = c.Close(ctx) })

	v := "v0"
	if err := c.Set(ctx, "k", &v); err != nil {
		t.Fatalf("Set: %v", err)
	}

	got, err := c.Refresh(ctx, "k")
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if got == nil || *got != "fresh" {
		t.Fatalf("Refresh 应取回 Source 新值，got %v", got)
	}
}
