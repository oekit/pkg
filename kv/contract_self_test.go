package kv_test

// 契约套件自举放外部测试包：kvtest 断言本包实现，放 package kv 内会成
// import 环（kvtest -> kv，kv 的测试 -> kvtest）。

import (
	"context"
	"testing"
	"time"

	"github.com/oekit/pkg/kv"
	"github.com/oekit/pkg/kv/kvtest"
)

// TestContractSelfBootstrap 契约套件自举：LocalStore 全场景过 = 套件与
// 实现同仓互证（redisx/kv 的 Redis 后端在其仓内跑同一套件）。
func TestContractSelfBootstrap(t *testing.T) {
	kvtest.Run(t, func(t *testing.T) (kv.Store, kvtest.Advance) {
		t.Helper()
		now := time.Unix(1767225600, 0)
		// 关清扫：TTL 断言确定性 + 假时钟无并发竞争。
		ls := kv.NewLocalStore(kv.WithClock(func() time.Time { return now }), kv.WithNoSweep())
		t.Cleanup(func() { _ = ls.Close(context.Background()) })
		return ls, func(d time.Duration) { now = now.Add(d) }
	})
}
