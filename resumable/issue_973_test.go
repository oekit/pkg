package resumable

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
)

// #973 回归钉：PutChunk 的 nil reader 守卫必须拦 typed-nil，与无类型 nil
// 同口径返回 "resumable: PutChunk: nil reader"（不得进分片写后在 io.ReadAll
// 上 panic，也不得懒报 invalid argument）。
func TestPutChunk_TypedNilReaderRejected(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		r    io.Reader
	}{
		{"无类型 nil", nil},
		{"typed-nil *bytes.Reader", (*bytes.Reader)(nil)},
		{"typed-nil *os.File", (*os.File)(nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := newTestManager()
			s := initSession(t, m)

			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("PutChunk(%s) panic: %v（守卫应拦下 typed-nil 并返回错误）", tc.name, r)
					}
				}()
				err = m.PutChunk(ctx, s.ID, 0, tc.r, 4)
			}()
			if err == nil {
				t.Fatalf("PutChunk(%s) = nil, want error", tc.name)
			}
			const want = "resumable: PutChunk: nil reader"
			if err.Error() != want {
				t.Fatalf("PutChunk(%s) err = %q, want %q", tc.name, err.Error(), want)
			}
			// 拒收不登记进度。
			if recv, _, _, lerr := m.ListParts(ctx, s.ID); lerr != nil || len(recv) != 0 {
				t.Fatalf("PutChunk(%s) 拒收后仍登记进度: received=%v err=%v", tc.name, recv, lerr)
			}
		})
	}
}

// 正对照：真实 reader 正常收片（守卫不误伤正常路径）。
func TestPutChunk_RealReaderStillWorks(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newTestManager()
	s := initSession(t, m)
	if err := m.PutChunk(ctx, s.ID, 0, strings.NewReader("AAAA"), 4); err != nil {
		t.Fatalf("PutChunk 正常路径被误伤: %v", err)
	}
}
