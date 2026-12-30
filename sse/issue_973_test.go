package sse

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

// #973 回归钉：sse 三个 io.Reader 入口的构造期 nil 守卫必须拦 typed-nil
// （与无类型 nil 同口径：构造期 panic，不得放行后在首次 ReadFrame 懒 panic
// 或懒报 invalid argument）。
func TestFrameReaderEntrypoints_TypedNilReaderPanics(t *testing.T) {
	cases := []struct {
		name string
		r    io.Reader
	}{
		{"无类型 nil", nil},
		{"typed-nil *bytes.Reader", (*bytes.Reader)(nil)},
		{"typed-nil *strings.Reader", (*strings.Reader)(nil)},
		{"typed-nil *os.File", (*os.File)(nil)},
	}
	for _, tc := range cases {
		t.Run("NewFrameReader/"+tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("NewFrameReader(%s) 未 panic（构造期 fail-fast 守卫漏判 typed-nil）", tc.name)
				}
			}()
			_ = NewFrameReader(tc.r)
		})
		t.Run("NewFrameReaderWithOptions/"+tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("NewFrameReaderWithOptions(%s) 未 panic（构造期 fail-fast 守卫漏判 typed-nil）", tc.name)
				}
			}()
			_ = NewFrameReaderWithOptions(tc.r)
		})
		t.Run("ParseFrame/"+tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("ParseFrame(%s) 未 panic（构造期 fail-fast 守卫漏判 typed-nil）", tc.name)
				}
			}()
			_, _ = ParseFrame(tc.r)
		})
	}
}
