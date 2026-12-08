package cache

// flight 键空间的**键空间隔离**回归测试（#692 审查发现 1/2 的钉子）：
//
// 两个高危缺陷的共同根因是「flight 键的构造不是单射」——两个语义不同的
// 回源落到同一个 flight 键 ⇒ 等待者拿到别人的结果（跨 key 交付错值，
// 且缓存条目归属一并被污染）。本文件把这两条钉死：
//
//	1. 合并键的编码必须无歧义：(cacheKey, mergeKey) → flight 键是**单射**。
//	   此前用 NUL 直接拼（prefix+cacheKey+"\x00"+mergeKey）⇒ 业务键里含
//	   NUL 时不可逆：(a+"\x00"+b, c) 与 (a, b+"\x00"+c) 拼出同一个键。
//	2. 三条路径的键空间必须**物理隔离**：普通 load / merge / refresh 各自
//	   带命名空间前缀 ⇒ 业务键内容再怎么像内部前缀也撞不进别条路径。
//
// 观察点：合并效果只在 flight 侧可观察 ⇒ 用 noStoreAside（不留条目），
// 否则缓存层会掩盖 flight 键空间的差异。

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestMergeFlightKeyIsInjective 合并键编码是单射：不同 (cacheKey, mergeKey)
// 组合必须得到不同 flight 键（否则两次语义不同的回源被合并成一次）。
//
// 钉子用例：业务键里含 NUL / 含冒号 / 前缀形似内部前缀——这些都不能让
// 两个不同组合撞进同一个 flight 键。
func TestMergeFlightKeyIsInjective(t *testing.T) {
	cases := []struct {
		name               string
		cacheKey, mergeKey string
	}{
		{"朴素", "a", "b"},
		{"cacheKey 含 NUL", "a\x00b", "c"},
		{"mergeKey 含 NUL", "a", "b\x00c"},
		{"两侧都含 NUL", "a\x00b", "c\x00d"},
		{"cacheKey 含冒号", "a:b", "c"},
		{"cacheKey 以内部前缀开头", "\x00merge:a\x00b", "c"},
		{"cacheKey 以 load 前缀开头", "\x00load:a", "b"},
		{"cacheKey 以 refresh 前缀开头", "\x00refresh:a", "b"},
		{"空 mergeKey 形态", "", "c"},
	}
	seen := make(map[string]string, len(cases))
	for _, c := range cases {
		k := mergeFlightKey(c.cacheKey, c.mergeKey)
		if prev, dup := seen[k]; dup {
			t.Fatalf("合并键编码非单射：(%q,%q) 与 %s 撞出同一个 flight 键 %q",
				c.cacheKey, c.mergeKey, prev, k)
		}
		seen[k] = "(" + c.cacheKey + "," + c.mergeKey + ")"
	}
}

// TestSingleFlightCache_MergeKeyPairsDoNotCrossDeliver 不同 (cacheKey,
// mergeKey) 组合**不得**互相交付对方回源的值（编码歧义的端到端后果）。
//
// 复现路径（审查发现 1 的原始用例）：cacheKey="a\x00b" + mergeKey="c"
// 与 cacheKey="a" + mergeKey="b\x00c" 在旧的 NUL 拼接下拼出同一个键 ⇒
// 后者拿到前者的回源结果，且它自己的 source 一次都没执行。
func TestSingleFlightCache_MergeKeyPairsDoNotCrossDeliver(t *testing.T) {
	ctx := context.Background()

	type pair struct {
		cacheKey, mergeKey string
		want               string
	}
	pairs := []pair{
		{"a\x00b", "c", "VALUE-FOR-a-NUL-b"},
		{"a", "b\x00c", "VALUE-FOR-a"},
	}

	inner := &noStoreAside[string]{}
	inner.ctor = func(ctx context.Context, key string) (*string, error) {
		return ptr("CTOR-" + key), nil
	}
	sf := NewSingleFlightCache(inner)

	// 先占住第一个组合的 flight（阻塞在 source 里），让第二个组合在同一
	// 时刻发起 ⇒ 若两者 flight 键相同，第二个会挂起并最终拿到第一个的值。
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)

	firstStarted := make(chan struct{})
	var firstStartedOnce sync.Once
	var firstCalls atomic.Int64

	go func() {
		_, _ = sf.GetOrLoadWithSourceTTLKeyed(ctx, pairs[0].cacheKey, pairs[0].mergeKey,
			func(ctx context.Context, key string) (*string, time.Duration, error) {
				firstCalls.Add(1)
				firstStartedOnce.Do(func() { close(firstStarted) })
				<-release
				return ptr(pairs[0].want), 0, nil
			}, 0)
	}()
	select {
	case <-firstStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("第一个组合未进入回源")
	}

	done := make(chan string, 1)
	go func() {
		got, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, pairs[1].cacheKey, pairs[1].mergeKey,
			func(ctx context.Context, key string) (*string, time.Duration, error) {
				return ptr(pairs[1].want), 0, nil
			}, 0)
		if err != nil {
			t.Errorf("第二个组合: %v", err)
			return
		}
		if got != nil {
			done <- *got
		}
	}()

	select {
	case v := <-done:
		if v != pairs[1].want {
			t.Fatalf("第二个组合拿到了别的组合的回源结果：want %q got %q",
				pairs[1].want, v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("第二个组合被第一个组合的 flight 阻塞（合并键编码歧义 ⇒ 键空间重叠）")
	}
	releaseAll()
}

// TestSingleFlightCache_PlainPathKeyCannotCollideWithMergePath 普通 load
// 路径的 flight 键不得与合并路径撞键（审查发现 2）。
//
// 复现路径：普通路径此前直接用**裸 cacheKey** 当 flight 键 ⇒ 任何调用方
// 只要把 cacheKey 取成合并路径的 flight 键形状，就能撞进合并路径的 flight
// ⇒ 拿到合并路径的回源值（而它自己的构造期 source 一次都没执行）。
func TestSingleFlightCache_PlainPathKeyCannotCollideWithMergePath(t *testing.T) {
	ctx := context.Background()

	// 合并路径的 flight 键形状（内部构造）——普通路径不得与它撞键。
	mergeKeyShape := mergeFlightKey("k", "tenant-a")

	inner := &noStoreAside[string]{}
	inner.ctor = func(ctx context.Context, key string) (*string, error) {
		return ptr("CTOR-VALUE"), nil
	}
	sf := NewSingleFlightCache(inner)

	// 先占住合并路径的 flight。
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)

	mergeStarted := make(chan struct{})
	var mergeStartedOnce sync.Once
	go func() {
		_, _ = sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a",
			func(ctx context.Context, key string) (*string, time.Duration, error) {
				mergeStartedOnce.Do(func() { close(mergeStarted) })
				<-release
				return ptr("MERGE-PATH-VALUE"), 0, nil
			}, 0)
	}()
	select {
	case <-mergeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("合并路径未进入回源")
	}

	// 普通路径用「长得像合并 flight 键」的 cacheKey 发起 ⇒ 必须走自己的
	// 回源，不能拿到合并路径的值。
	done := make(chan string, 1)
	go func() {
		got, err := sf.GetOrLoad(ctx, mergeKeyShape)
		if err != nil {
			t.Errorf("普通路径: %v", err)
			return
		}
		if got != nil {
			done <- *got
		}
	}()

	select {
	case v := <-done:
		if v == "MERGE-PATH-VALUE" {
			t.Fatal("普通路径拿到了合并路径的回源值（flight 键空间未隔离）")
		}
		if v != "CTOR-VALUE" {
			t.Fatalf("普通路径应拿到自己的构造期回源值 CTOR-VALUE，got %q", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("普通路径被合并路径的 flight 阻塞（flight 键空间未隔离）")
	}
	releaseAll()
}

// TestSingleFlightCache_FlightKeySpacesAreDisjoint 四条路径（普通 load /
// merge / 复合条目 merge（#701）/ refresh）的 flight 键前缀互不相同且互不为
// 前缀 ⇒ 任何业务键内容都撞不进别条路径（结构性隔离，不靠「业务键不会长得
// 像内部前缀」的约定兜着）。
func TestSingleFlightCache_FlightKeySpacesAreDisjoint(t *testing.T) {
	prefixes := []string{loadFlightKeyPrefix, mergeFlightKeyPrefix, keyedEntryFlightKeyPrefix, refreshFlightKeyPrefix}
	for i, a := range prefixes {
		if !strings.HasPrefix(a, "\x00") {
			t.Fatalf("命名空间前缀 %q 须以 NUL 开头（业务键不会以 NUL 开头）", a)
		}
		for j, b := range prefixes {
			if i == j {
				continue
			}
			if a == b {
				t.Fatalf("命名空间前缀重复：%q", a)
			}
			if strings.HasPrefix(a, b) {
				t.Fatalf("命名空间前缀 %q 是 %q 的前缀 ⇒ 键空间可被构造碰撞", a, b)
			}
		}
	}
}
