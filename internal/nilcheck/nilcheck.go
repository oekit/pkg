// Package nilcheck 是 pkg 内部 fail-fast 守卫的 typed-nil 判定单源（#966）。
//
// 各子包的构造期守卫（webhook.Registry.Register / sse.NewResponder /
// resumable.NewManager 等）共用同一口径：接口值 == nil 只拦无类型 nil，
// typed-nil（接口非 nil 但动态值是可 nil 种类的零值，如 (*MyStore)(nil)）
// 放行后在首次使用点懒 panic。本包收拢 #947 起在 webhook 内手写的
// isNilInterface，供各包复用。
//
// 生命周期: Experimental——内部件，Go 可见性规则已挡住外部引用，不承诺兼容。
package nilcheck

import "reflect"

// IsNilInterface 判定接口值是否为 nil 或 typed-nil（接口非 nil 但动态值是
// 可 nil 种类的零值，如 (*MyStore)(nil)）——fail-fast 守卫必须两种都拦，
// 否则放行后在首次使用点懒 panic（#947/#966）。
func IsNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
