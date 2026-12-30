package encoding

import (
	"bytes"
	"crypto/sha256"
	"hash"
	"io"
	"os"
	"strings"
	"testing"
)

// probeHash 是 hash.Hash 探针：用于构造 typed-nil 的 hash.Hash 接口值
// （stdlib 未导出 hash.Hash 的具体实现类型）。
type probeHash struct{}

func (p *probeHash) Write(b []byte) (int, error) { return len(b), nil }
func (p *probeHash) Sum(b []byte) []byte         { return b }
func (p *probeHash) Reset()                      {}
func (p *probeHash) Size() int                   { return 32 }
func (p *probeHash) BlockSize() int              { return 64 }

func mustPanic973(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("%s: 期望构造期 panic（fail-fast 守卫漏判 typed-nil）", name)
		}
	}()
	fn()
}

// #973 回归钉：NewHashingReader 的 r/h 守卫必须拦 typed-nil（与无类型 nil
// 同口径：构造期 panic），否则放行后首次 Read 在 hr.r.Read 上懒 panic——
// 恰好复刻函数注释点名要防的形态。
func TestNewHashingReader_TypedNilPanics(t *testing.T) {
	rCases := []struct {
		name string
		r    io.Reader
	}{
		{"无类型 nil r", nil},
		{"typed-nil *bytes.Reader", (*bytes.Reader)(nil)},
		{"typed-nil *strings.Reader", (*strings.Reader)(nil)},
		{"typed-nil *os.File", (*os.File)(nil)},
	}
	for _, tc := range rCases {
		t.Run(tc.name, func(t *testing.T) {
			mustPanic973(t, "NewHashingReader("+tc.name+", sha256)", func() {
				NewHashingReader(tc.r, sha256.New())
			})
		})
	}

	hCases := []struct {
		name string
		h    hash.Hash
	}{
		{"无类型 nil h", nil},
		{"typed-nil *probeHash", (*probeHash)(nil)},
	}
	for _, tc := range hCases {
		t.Run(tc.name, func(t *testing.T) {
			mustPanic973(t, "NewHashingReader(reader, "+tc.name+")", func() {
				NewHashingReader(strings.NewReader("x"), tc.h)
			})
		})
	}
}
