package container

import "sync"

// Map 并发安全的泛型映射（sync.Map 背书，对标 go-kratos/kit container/maps）。
// 读多写少、key 集合趋于稳定时性能优于 SafeMap；写冲突频繁或需要 GetOrSet
// 语义时用 SafeMap。零值即可用（底层 sync.Map 的零值语义，#476——此前
// 「零值不可直接使用」与构造器返回零值自相矛盾），NewMap 仅是可读性糖。
type Map[K comparable, V any] struct {
	m sync.Map
}

// mapValueOf 把 sync.Map 里保存的 any 还原成 V 并安全处理 nil（#874）：
// V 为接口类型（any/error/io.Closer…）时 nil 是合法值，但 sync.Map 存的就是
// 无类型 nil 接口——直接 v.(V) 必 panic（「interface is nil」）。nil 归 V 的
// 零值；非 nil 按类型断言（容器只经 Store/LoadOrStore 写入 V，必成功）。
func mapValueOf[V any](v any) V {
	if v == nil {
		var zero V
		return zero
	}
	return v.(V)
}

// mapKeyOf 是 mapValueOf 的键侧对偶：K 为接口类型时 nil 键合法，nil 归零值。
func mapKeyOf[K comparable](k any) K {
	if k == nil {
		var zero K
		return zero
	}
	return k.(K)
}

// NewMap 创建空映射。
func NewMap[K comparable, V any]() *Map[K, V] {
	return &Map[K, V]{}
}

// Load 读取键值；不存在返回零值与 false。V 为接口类型时可与 nil 值区分
// （存入 nil 得 (nil, true)，不存在得 (zero, false)）。
func (m *Map[K, V]) Load(k K) (V, bool) {
	v, ok := m.m.Load(k)
	if !ok {
		var zero V
		return zero, false
	}
	return mapValueOf[V](v), true
}

// Store 写入键值。V 为接口类型时 nil 是合法可存值（各出口按零值还原，
// 不 panic，#874）。
func (m *Map[K, V]) Store(k K, v V) {
	m.m.Store(k, v)
}

// LoadOrStore 原子地"不存在则写入"：返回当前值与是否本已存在。
func (m *Map[K, V]) LoadOrStore(k K, v V) (V, bool) {
	actual, loaded := m.m.LoadOrStore(k, v)
	return mapValueOf[V](actual), loaded
}

// Delete 删除键（不存在为 no-op）。
func (m *Map[K, V]) Delete(k K) {
	m.m.Delete(k)
}

// Range 遍历快照；fn 返回 false 提前终止。遍历期间其他 goroutine 的写入
// 不阻塞，但可见性不保证（标准 sync.Map Range 语义）。
func (m *Map[K, V]) Range(fn func(k K, v V) bool) {
	m.m.Range(func(k, v any) bool {
		return fn(mapKeyOf[K](k), mapValueOf[V](v))
	})
}

// Snapshot 返回全部键值的整体拷贝（plain map，调用方持有独立副本，可安全
// 修改/交给非并发安全代码）。副本与容器此后互不影响。
//
// 与 SafeMap.Snapshot 对偶（#393）：「容器内容出口」的键值形态有单调用
// 原语，调用方不再手写「Range 构建副本」的样板循环——那段样板写错成边遍历
// 边写活体会绕开容器纪律。两个类型的 godoc 互链，出口原语对偶闭合。
//
// sync.Map 的 Range 本身就是锁外遍历语义，收集不持有任何锁；遍历期间的
// 并发写入可见性不保证（同 Range 的标准 sync.Map 语义）。
//
// 返回值永不为 nil（容器为空时返回空 map），可直接交给序列化/调试转储。
func (m *Map[K, V]) Snapshot() map[K]V {
	out := make(map[K]V)
	m.m.Range(func(k, v any) bool {
		out[mapKeyOf[K](k)] = mapValueOf[V](v)
		return true
	})
	return out
}

// Len 返回键值对数量（通过一次全量 Range 统计，O(n)；高频调用请自行缓存）。
func (m *Map[K, V]) Len() int {
	n := 0
	m.m.Range(func(k, v any) bool {
		n++
		return true
	})
	return n
}

// Clear 清空全部键值。
func (m *Map[K, V]) Clear() {
	m.m.Range(func(k, _ any) bool {
		m.m.Delete(mapKeyOf[K](k))
		return true
	})
}
