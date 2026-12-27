package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// Key 用冒号连接各部分生成缓存 key。
//
//	cache.Key("user", "123", "profile") // "user:123:profile"
//
// ⚠️ 碰撞警示（[#188]，与同文件 HashKey 的 #146 同款事故、不同入口）：
// 段内含 ':' 即跨 key 碰撞——`Key("a","b:c") == Key("a:b","c")`。key 的
// 某段来自用户输入（租户名/路径/关键词）且含冒号时**静默串缓存**（A 的
// 结果被当成 B 的返回）。契约：**各段不得含 ':'**；参数形态的 key 或段值
// 不可信时用 HashKey（长度前缀无歧义编码）。
func Key(parts ...string) string {
	return strings.Join(parts, ":")
}

// HashKey 基于参数生成 hash key，适用于复杂参数的缓存 key。
//
// 摘要输入采用**长度前缀的无歧义编码**：每个参数写成两段——「类型名长度:类型名」
// 与「值长度:值」⇒ 参数值里的 ':' 与「参数边界」不再不可区分。
//
// 此前用 "%v:" 直接拼接，两种参数组会算出**完全相同**的 key：
//
//	HashKey("p", "a", "b") == HashKey("p", "a:b")   // 值里的 ':' 撞上参数边界
//	HashKey("p", 1)        == HashKey("p", "1")      // int 与 string 互撞
//
// ⇒ 语义不同的两组参数命中同一条缓存 ⇒ A 的结果被当成 B 的返回（静默、且在
// 参数含 ':' 时才触发 ⇒ 租户名/关键词/路径进参数时就是跨租户串数据）(#146)。
//
// 摘要取 SHA-256 前 16 位 hex（2026-09-15 治理轮：md5 → sha256，缓存 key
// 属非加密场景但无需为弱哈希留误用空间）。key 为进程/缓存生命周期内临时值，
// 无持久化契约 ⇒ 换编码方式不构成破坏性变更。
//
// 指针按**值**入摘要（#922）：参数本身是（或递归包含）指针时先解引用到
// 非指针值再入摘要——结构体字段、切片/数组元素、map 键值里的指针同样按
// 所指的值渲染（nil 指针写成 `<nil>`，自引用结构的环断成 `<cycle>`）。
//
// 此前用 fmt.Sprintf("%v", arg)：fmt 只对「顶层且指向 struct/slice/array/
// map」的指针解引用（打印 `&{…}`），顶层标量指针与结构体里的指针字段一律
// 打印内存地址 `0xc000…` ⇒ 值完全相等的两个参数算出**不同** key：
//
//	HashKey("cfg", Cfg{N: 1, P: &x}) == HashKey("cfg", Cfg{N: 1, P: &y}) // 修前 false
//	HashKey("p", &x)                 == HashKey("p", &y)                 // 修前 false
//
// 以「可选参数结构体」（*int/*string/*time.Duration 表示未设置字段）为键的
// 缓存因此命中率归零、退化为每次回源，且按地址入摘要意味着旧对象回收、
// 地址被新对象复用后可能命中陈旧条目。
//
// 兼容性（#146 已声明 key 无持久化契约，换编码不构成破坏性变更）：
//
//   - 纯值参数（string/int/bool/无指针字段的 struct/…）的摘要输入与旧实现
//     逐字节一致 ⇒ key 不变；
//
//   - 含指针的参数 key 与旧版不同——但旧版按地址入摘要，同一逻辑值的两次
//     调用本就必然 key 不同（缓存恒 miss），不存在会受影响的旧条目；
//
//   - 含 map 的参数按「键的渲染文本」排序（字符串键与 fmt 的字典序一致；
//     非字符串键的条目顺序可能与旧版 fmt 的按值序不同，仍确定性）；
//
//   - 实现 Stringer/error 的类型（time.Duration/time.Time/自定义类型…）
//     保持其 String()/Error() 输出，与 fmt 的 %v 口径一致（不拆字段）。
//
//     cache.HashKey("search", "keyword", 1, 20) // "search:a1b2c3d4e5f6g7h8"
func HashKey(prefix string, args ...any) string {
	h := sha256.New()
	for _, arg := range args {
		typ := fmt.Sprintf("%T", arg)
		val := hashArgValue(arg)
		// 长度前缀（字节数）后跟内容：按长度取字节 ⇒ 解析无歧义。
		// 类型名一并写入 ⇒ 1 与 "1"（不同类型的参数组）也不同键。
		fmt.Fprintf(h, "%d:%s%d:%s", len(typ), typ, len(val), val)
	}
	return prefix + ":" + hex.EncodeToString(h.Sum(nil))[:16]
}

// maxHashValueDepth 值渲染的最大嵌套深度（#922 防环兜底）：指针解引用后
// 自引用结构（链表环节点、树父指针、自含 map）会无限递归——可识别引用
// 身份（指针/非空切片/map）由路径集合断成 `<cycle>`，深度上限是最后的
// 栈保护（等值参数在任何深度都渲染出同一文本 ⇒ 不破坏确定性）。
const maxHashValueDepth = 64

// hashVisit 路径上正在展开的引用身份（指针/非空切片/map）：同一身份在
// 当前路径上再次出现即环。
type hashVisit struct {
	ptr uintptr
	typ reflect.Type
}

// hashArgValue 把单个参数渲染成 HashKey 的摘要输入文本（#922：指针按值
// 渲染，见 HashKey 文档）。
func hashArgValue(arg any) string {
	var b strings.Builder
	appendHashValue(&b, reflect.ValueOf(arg), make(map[hashVisit]struct{}), 0)
	return b.String()
}

// appendHashValue 递归渲染 reflect.Value 到摘要输入（#922）。
//
// 口径与 fmt 的 %v 对齐的部分：Stringer/error 优先；primitive 的字面形态；
// struct 为 `{f1 f2}`、切片/数组为 `[e1 e2]`、map 为 `map[k:v …]`（键按
// 渲染文本排序）。偏离旧 fmt %v 的唯一一点（#922 的目的）：指针**处处**
// 解引用到所指的值（含结构体字段里的指针），nil 指针写 `<nil>`，环写
// `<cycle>`；不可比较身份的 chan/func/unsafe.Pointer 保留 fmt 的地址形态。
// 只读（未导出）字段不经 Interface() 取值（reflect 会 panic），按 Kind
// 读取——fmt 自身对未导出字段也是这套走法。
func appendHashValue(b *strings.Builder, v reflect.Value, onPath map[hashVisit]struct{}, depth int) {
	if !v.IsValid() {
		b.WriteString("<nil>")
		return
	}
	if depth > maxHashValueDepth {
		b.WriteString("<max-depth>")
		return
	}
	// 空指针/空接口先判：与 fmt 的 `<nil>` 一致，也避免对 nil 接收者调 String()。
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			b.WriteString("<nil>")
			return
		}
	}
	// 方法面优先（与 fmt %v 口径一致）：Stringer/error 由其类型自己定义值形态。
	if v.CanInterface() {
		if s, ok := v.Interface().(fmt.Stringer); ok {
			b.WriteString(s.String())
			return
		}
		if e, ok := v.Interface().(error); ok {
			b.WriteString(e.Error())
			return
		}
	}
	switch v.Kind() {
	case reflect.Interface:
		appendHashValue(b, v.Elem(), onPath, depth+1)
	case reflect.Pointer:
		key := hashVisit{ptr: v.Pointer(), typ: v.Type()}
		if _, seen := onPath[key]; seen {
			b.WriteString("<cycle>")
			return
		}
		onPath[key] = struct{}{}
		appendHashValue(b, v.Elem(), onPath, depth+1)
		delete(onPath, key)
	case reflect.Struct:
		b.WriteByte('{')
		for i := 0; i < v.NumField(); i++ {
			if i > 0 {
				b.WriteByte(' ')
			}
			appendHashValue(b, v.Field(i), onPath, depth+1)
		}
		b.WriteByte('}')
	case reflect.Slice:
		if v.Len() == 0 {
			b.WriteString("[]")
			return
		}
		key := hashVisit{ptr: v.Pointer(), typ: v.Type()}
		if _, seen := onPath[key]; seen {
			b.WriteString("<cycle>")
			return
		}
		onPath[key] = struct{}{}
		appendHashSlice(b, v, onPath, depth)
		delete(onPath, key)
	case reflect.Array:
		appendHashSlice(b, v, onPath, depth)
	case reflect.Map:
		key := hashVisit{ptr: uintptr(v.UnsafePointer()), typ: v.Type()}
		if _, seen := onPath[key]; seen {
			b.WriteString("<cycle>")
			return
		}
		onPath[key] = struct{}{}
		appendHashMap(b, v, onPath, depth)
		delete(onPath, key)
	case reflect.Bool:
		b.WriteString(strconv.FormatBool(v.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		b.WriteString(strconv.FormatInt(v.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		b.WriteString(strconv.FormatUint(v.Uint(), 10))
	case reflect.Float32:
		b.WriteString(strconv.FormatFloat(v.Float(), 'g', -1, 32))
	case reflect.Float64:
		b.WriteString(strconv.FormatFloat(v.Float(), 'g', -1, 64))
	case reflect.Complex64:
		b.WriteString(strconv.FormatComplex(v.Complex(), 'g', -1, 64))
	case reflect.Complex128:
		b.WriteString(strconv.FormatComplex(v.Complex(), 'g', -1, 128))
	case reflect.String:
		b.WriteString(v.String())
	default:
		// Chan/Func/UnsafePointer 等没有值形态（只有身份）——保留 fmt 的地址形态。
		fmt.Fprintf(b, "%v", v)
	}
}

// appendHashSlice 渲染切片/数组元素（`[e1 e2 …]`，与 fmt %v 同形）。
func appendHashSlice(b *strings.Builder, v reflect.Value, onPath map[hashVisit]struct{}, depth int) {
	b.WriteByte('[')
	for i := 0; i < v.Len(); i++ {
		if i > 0 {
			b.WriteByte(' ')
		}
		appendHashValue(b, v.Index(i), onPath, depth+1)
	}
	b.WriteByte(']')
}

// appendHashMap 渲染 map（`map[k:v …]`，与 fmt %v 同形，键按渲染文本排序 ⇒
// 确定性）。
func appendHashMap(b *strings.Builder, v reflect.Value, onPath map[hashVisit]struct{}, depth int) {
	type entry struct{ k, val string }
	entries := make([]entry, 0, v.Len())
	iter := v.MapRange()
	for iter.Next() {
		var kb, vb strings.Builder
		appendHashValue(&kb, iter.Key(), onPath, depth+1)
		appendHashValue(&vb, iter.Value(), onPath, depth+1)
		entries = append(entries, entry{k: kb.String(), val: vb.String()})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].k != entries[j].k {
			return entries[i].k < entries[j].k
		}
		return entries[i].val < entries[j].val
	})
	b.WriteString("map[")
	for i, e := range entries {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(e.k)
		b.WriteByte(':')
		b.WriteString(e.val)
	}
	b.WriteByte(']')
}

// UserKey 生成用户维度的缓存 key。
//
//	cache.UserKey(123, "profile") // "user:123:profile"
func UserKey(userID int64, suffix string) string {
	return "user:" + strconv.FormatInt(userID, 10) + ":" + suffix
}

// TenantKey 生成租户维度的缓存 key。
//
//	cache.TenantKey("tenant1", "config") // "tenant:tenant1:config"
//
// ⚠️ 碰撞警示（[#861]，与 [Key] 的 #188 同款事故）：tenantID 或 suffix 含
// ':' 即跨 key 碰撞——`TenantKey("t:1", "cfg") == TenantKey("t", "1:cfg")`
// （同为 "tenant:t:1:cfg"）。租户 ID 常来自用户输入/外部身份（如 "org:42"
// 命名空间形态），含冒号时静默跨租户串缓存（A 租户的条目被当成 B 租户的
// 返回）。契约：**tenantID 与 suffix 不得含 ':'**；租户 ID 不可信或含冒号
// 时改用无歧义编码的 [TenantKeyHash]（长度前缀，不依赖分隔符）。
func TenantKey(tenantID, suffix string) string {
	return "tenant:" + tenantID + ":" + suffix
}

// TenantKeyHash 是 [TenantKey] 的无歧义变体（#861）：租户 ID 与后缀都用
// **长度前缀**编码（"tenant:<len(tenantID)>:<tenantID>:<len(suffix)>:<suffix>"），
// 段内含 ':' 也不再碰撞：
//
//	cache.TenantKeyHash("t:1", "cfg") // "tenant:3:t:1:3:cfg"
//	cache.TenantKeyHash("t", "1:cfg") // "tenant:1:t:5:1:cfg"
//
// 可读性略差于 TenantKey（前缀长度数字进 key），但输入不受分隔符约束——
// 租户 ID 来自用户输入/外部身份时首选本函数。无冒号输入的 TenantKey 与
// TenantKeyHash 属于两套 key 空间，同一缓存/业务不要混用。
func TenantKeyHash(tenantID, suffix string) string {
	return "tenant:" + strconv.Itoa(len(tenantID)) + ":" + tenantID +
		":" + strconv.Itoa(len(suffix)) + ":" + suffix
}
