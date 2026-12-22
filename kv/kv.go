package kv

import (
	"context"
	"errors"
	"time"
)

// ErrWrongType 表示对 string key 执行散列读、或对 hash key 执行 string/
// hash 写——与 redis 的 WRONGTYPE 同语义。各后端把它作为类型冲突的统一
// 哨兵（redis 适配器将 go-redis 的 WRONGTYPE 归一成本哨兵，调用方
// errors.Is 判定跨后端一致）。
var ErrWrongType = errors.New("kv: wrong type for this operation")

// ErrClosed 表示对已关闭的 [LocalStore] 调用 Store 操作（Close 幂等；关闭后
// 后台清扫停止、状态清空，后续读写一律返回本哨兵而非静默成功）。
var ErrClosed = errors.New("kv: store is closed")

// Store 是后端中立的 KV 门面接口（pkg#806，原 redisx/kv 中立面迁入）：
// string 与 hash 两族、读删写六个操作 + Expire，三态契约与
// redisx.GetString / redisx.HGetString 同型——key miss 归一
// ("", false, nil)，真实故障原样上抛。
//
// 实现约定（kvtest 契约套件逐条钉住，双后端必须同过）：
//   - [Store.SetString] 的 ttl<=0 表示永久键（不过期），对齐 redis SET
//     缺省与 redisx.Set 的 #216 口径；
//   - TTL 按 key 计：string 与 hash 同一个 key 空间，整 key 过期连带全部
//     散列字段；
//   - 同一 key 上 string / hash 互斥（redis WRONGTYPE 语义，
//     [ErrWrongType]）；
//   - 删除不存在的 key 不是错误，返回实际删除条数；已过期 key 视为
//     不存在（redis 惰性过期口径：DEL 命中已过期 key 计 0）；
//   - [Store.Expire] 的 ttl<=0 ⇒ 立即过期删除且返回 true（redis EXPIRE
//     口径）。
//
// 本接口只收口语义层；Pipeline / Lua / 发布订阅等 Redis 特有能力不在
// 门面范围，需要时直接用 redisx.Client。Redis 后端适配器见
// github.com/oekit/redisx/kv；进程内后端见 [LocalStore]。
//
// 生命周期: Experimental
type Store interface {
	// GetString 读 string key。key miss ⇒ ("", false, nil)。
	GetString(ctx context.Context, key string) (value string, found bool, err error)

	// SetString 写 string key。ttl<=0 ⇒ 永久键；同 key 覆盖旧值并重置 TTL。
	SetString(ctx context.Context, key, value string, ttl time.Duration) error

	// Del 批量删除 key，返回实际删除条数。
	Del(ctx context.Context, keys ...string) (int64, error)

	// HGetString 读 hash key 的单字段。key 或 field miss ⇒ ("", false, nil)。
	HGetString(ctx context.Context, key, field string) (value string, found bool, err error)

	// HSet 写 hash key 的单字段。key 不存在则创建；对 string key 调用
	// 返回 ErrWrongType。
	HSet(ctx context.Context, key, field, value string) error

	// HDel 删除 hash key 的指定字段，返回实际删除的字段数；字段全部删光
	// 或 key 本就不存在时 key 随之消失（redis 语义）。
	HDel(ctx context.Context, key string, fields ...string) (int64, error)

	// Expire 给 key 设 TTL（覆盖旧 TTL），返回 key 是否存在且未过期——
	// redis EXPIRE 口径：key 不存在（或已过期）⇒ false 不设置。
	Expire(ctx context.Context, key string, ttl time.Duration) (bool, error)
}
