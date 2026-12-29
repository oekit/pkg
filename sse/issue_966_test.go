package sse

import (
	"context"
	"testing"
)

// #966 回归钉：NewResponder 的 fail-fast 守卫必须拦 typed-nil Source。
func TestNewResponder_TypedNilSourcePanics(t *testing.T) {
	replay := func(context.Context, uint64) []Event { return nil }
	cases := []struct {
		name string
		src  Source
	}{
		{"无类型 nil", nil},
		{"typed-nil *Hub", (*Hub)(nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("NewResponder(%s) 未 panic（构造期 fail-fast 守卫漏判）", tc.name)
				}
			}()
			NewResponder(tc.src, replay)
		})
	}
}
