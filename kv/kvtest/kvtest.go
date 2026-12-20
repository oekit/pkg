// Package kvtest 是 kv.Store 的契约测试套件（cachetest 同形态）：同一套
// 场景参数化后端工厂，任何 Store 实现都必须同过——语义对齐的证据由套件
// 权威化，不靠各后端自己写一遍「差不多的测试」。
//
// 用法（实现方在各自仓的 _test.go 里）：
//
//	func TestContract(t *testing.T) {
//	    kvtest.Run(t, func(t *testing.T) (kv.Store, kvtest.Advance) {
//	        // 返回被测 Store 与时钟推进函数（TTL 场景用）
//	    })
//	}
//
// 生命周期: Experimental
package kvtest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oekit/pkg/kv"
)

// Advance 推进后端时钟（TTL 场景的确定性来源：本地后端=假时钟步进；
// redis 后端=miniredis FastForward）。
type Advance func(time.Duration)

// Run 跑全量契约场景：读/写/覆盖/删除计数、TTL 到点即逝、Expire 重置与
// 立即删、散列读写删与删光即键消失、string/hash 类型互斥、过期键 HSet
// 复活。newStore 每次调用返回全新空 Store 与时钟推进函数。
func Run(t *testing.T, newStore func(t *testing.T) (kv.Store, Advance)) {
	t.Helper()
	t.Run("basics", func(t *testing.T) { scenarioBasics(t, newStore) })
	t.Run("ttl", func(t *testing.T) { scenarioTTL(t, newStore) })
	t.Run("hash", func(t *testing.T) { scenarioHash(t, newStore) })
	t.Run("wrong-type", func(t *testing.T) { scenarioWrongType(t, newStore) })
}

// scenarioBasics 读/写/覆盖/永久键/Del 计数。
func scenarioBasics(t *testing.T, newStore func(t *testing.T) (kv.Store, Advance)) {
	t.Helper()
	ctx := context.Background()
	s, _ := newStore(t)

	if v, found, err := s.GetString(ctx, "nope"); err != nil || found || v != "" {
		t.Fatalf("miss 应 (\"\",false,nil), got (%q,%v,%v)", v, found, err)
	}
	if err := s.SetString(ctx, "k", "v1", 0); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	if v, found, _ := s.GetString(ctx, "k"); !found || v != "v1" {
		t.Fatalf("命中应 (v1,true), got (%q,%v)", v, found)
	}
	if err := s.SetString(ctx, "k", "v2", 0); err != nil {
		t.Fatalf("SetString 覆盖: %v", err)
	}
	if v, _, _ := s.GetString(ctx, "k"); v != "v2" {
		t.Fatalf("覆盖后应 v2, got %q", v)
	}
	// 空串值是合法值：与 miss 必须可区分（found 位）。
	if err := s.SetString(ctx, "empty", "", 0); err != nil {
		t.Fatalf("SetString 空串: %v", err)
	}
	if v, found, _ := s.GetString(ctx, "empty"); !found || v != "" {
		t.Fatalf("空串值应 (\"\",true), got (%q,%v)", v, found)
	}
	n, err := s.Del(ctx, "k", "ghost")
	if err != nil || n != 1 {
		t.Fatalf("Del 应删 1 计 1, got (%d,%v)", n, err)
	}
	if _, found, _ := s.GetString(ctx, "k"); found {
		t.Fatal("Del 后应 miss")
	}
}

// scenarioTTL TTL 到点即逝 + Expire 重置 + 不存在键 false + ttl<=0 立即删。
func scenarioTTL(t *testing.T, newStore func(t *testing.T) (kv.Store, Advance)) {
	t.Helper()
	ctx := context.Background()
	s, advance := newStore(t)

	if err := s.SetString(ctx, "tk", "v", 30*time.Second); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	advance(29 * time.Second)
	if _, found, _ := s.GetString(ctx, "tk"); !found {
		t.Fatal("29s 时键应仍在")
	}
	advance(2 * time.Second)
	if _, found, _ := s.GetString(ctx, "tk"); found {
		t.Fatal("31s 时键应已过期")
	}
	if ok, err := s.Expire(ctx, "ghost", time.Minute); err != nil || ok {
		t.Fatalf("不存在键 Expire 应 (false,nil), got (%v,%v)", ok, err)
	}
	if err := s.SetString(ctx, "ek", "v", time.Hour); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	if ok, err := s.Expire(ctx, "ek", time.Minute); err != nil || !ok {
		t.Fatalf("Expire 应 (true,nil), got (%v,%v)", ok, err)
	}
	advance(59 * time.Second)
	if _, found, _ := s.GetString(ctx, "ek"); !found {
		t.Fatal("59s 时键应仍在（Expire 已重置为 1m）")
	}
	advance(2 * time.Second)
	if _, found, _ := s.GetString(ctx, "ek"); found {
		t.Fatal("Expire 重置后 61s 应过期")
	}
	if err := s.SetString(ctx, "dz", "v", 0); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	if ok, err := s.Expire(ctx, "dz", 0); err != nil || !ok {
		t.Fatalf("Expire 0 应立即删除并返回 true, got (%v,%v)", ok, err)
	}
	if _, found, _ := s.GetString(ctx, "dz"); found {
		t.Fatal("Expire 0 后应已删除")
	}
}

// scenarioHash 散列读/写/覆盖/HDel 计数/删光即键消失/Expire 连带字段/
// 过期键 HSet 复活为全新 hash。
func scenarioHash(t *testing.T, newStore func(t *testing.T) (kv.Store, Advance)) {
	t.Helper()
	ctx := context.Background()
	s, advance := newStore(t)

	if v, found, err := s.HGetString(ctx, "nope", "f"); err != nil || found || v != "" {
		t.Fatalf("hash miss 应三态归一, got (%q,%v,%v)", v, found, err)
	}
	if err := s.HSet(ctx, "h", "f1", "a"); err != nil {
		t.Fatalf("HSet: %v", err)
	}
	if err := s.HSet(ctx, "h", "f2", "b"); err != nil {
		t.Fatalf("HSet: %v", err)
	}
	if v, found, _ := s.HGetString(ctx, "h", "f1"); !found || v != "a" {
		t.Fatalf("HGet f1 应 (a,true), got (%q,%v)", v, found)
	}
	if err := s.HSet(ctx, "h", "f1", "a2"); err != nil {
		t.Fatalf("HSet 覆盖: %v", err)
	}
	if v, _, _ := s.HGetString(ctx, "h", "f1"); v != "a2" {
		t.Fatalf("覆盖后应 a2, got %q", v)
	}
	n, err := s.HDel(ctx, "h", "f2", "ghost")
	if err != nil || n != 1 {
		t.Fatalf("HDel 应删 1 计 1, got (%d,%v)", n, err)
	}
	if n, _ := s.HDel(ctx, "h", "f1"); n != 1 {
		t.Fatalf("删最后字段应计 1, got %d", n)
	}
	if _, found, _ := s.HGetString(ctx, "h", "f1"); found {
		t.Fatal("字段删光后键应消失")
	}

	// 散列 TTL 走 Expire：到期连带全部字段消失。
	if err := s.HSet(ctx, "ht", "f1", "a"); err != nil {
		t.Fatalf("HSet: %v", err)
	}
	if err := s.HSet(ctx, "ht", "f2", "b"); err != nil {
		t.Fatalf("HSet: %v", err)
	}
	if ok, err := s.Expire(ctx, "ht", time.Minute); err != nil || !ok {
		t.Fatalf("hash Expire 应 (true,nil), got (%v,%v)", ok, err)
	}
	advance(30 * time.Second)
	if _, found, _ := s.HGetString(ctx, "ht", "f1"); !found {
		t.Fatal("30s 时字段应仍在")
	}
	advance(31 * time.Second)
	if _, found, _ := s.HGetString(ctx, "ht", "f2"); found {
		t.Fatal("61s 时整键应过期连带字段")
	}
	// 对过期键 HSet = 全新 hash（无 TTL 复活，旧字段作废）。
	if err := s.HSet(ctx, "ht", "fresh", "c"); err != nil {
		t.Fatalf("HSet 复活: %v", err)
	}
	if v, found, _ := s.HGetString(ctx, "ht", "fresh"); !found || v != "c" {
		t.Fatalf("复活后新字段应可读, got (%q,%v)", v, found)
	}
	if _, found, _ := s.HGetString(ctx, "ht", "f1"); found {
		t.Fatal("复活后旧字段不应存在")
	}
}

// scenarioWrongType 类型互斥：string key 上散列读写、hash key 上 string
// 读写均返回 ErrWrongType（errors.Is 可判——redis 适配器负责把 go-redis
// 的 WRONGTYPE 归一成本哨兵）。
func scenarioWrongType(t *testing.T, newStore func(t *testing.T) (kv.Store, Advance)) {
	t.Helper()
	ctx := context.Background()
	s, _ := newStore(t)

	if err := s.SetString(ctx, "str", "v", 0); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	if _, _, err := s.HGetString(ctx, "str", "f"); !errors.Is(err, kv.ErrWrongType) {
		t.Fatalf("string key 上 HGetString 应 ErrWrongType, got %v", err)
	}
	if err := s.HSet(ctx, "str", "f", "v"); !errors.Is(err, kv.ErrWrongType) {
		t.Fatalf("string key 上 HSet 应 ErrWrongType, got %v", err)
	}
	if err := s.HSet(ctx, "hs", "f", "v"); err != nil {
		t.Fatalf("HSet: %v", err)
	}
	if _, _, err := s.GetString(ctx, "hs"); !errors.Is(err, kv.ErrWrongType) {
		t.Fatalf("hash key 上 GetString 应 ErrWrongType, got %v", err)
	}
	// string key 上的 HDel 同为类型冲突（须在删除 str 之前断言）。
	if _, err := s.HDel(ctx, "str", "f"); !errors.Is(err, kv.ErrWrongType) {
		t.Fatalf("string key 上 HDel 应 ErrWrongType, got %v", err)
	}
	if _, err := s.Del(ctx, "str"); err != nil {
		t.Fatalf("Del: %v", err)
	}
}
