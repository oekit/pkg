package encoding

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
)

// ===== #740 HashingReader =====

func TestHashingReader(t *testing.T) {
	content := "hello hashing reader"
	hr := NewHashingReader(strings.NewReader(content), sha256.New())

	buf := make([]byte, 64)
	n, err := hr.Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("Read 报错: %v", err)
	}
	if n != len(content) {
		t.Fatalf("Read 读到 %d 字节, want %d", n, len(content))
	}
	want := sha256.Sum256([]byte(content))
	if got := hr.Sum(); got != hex.EncodeToString(want[:]) {
		t.Fatalf("Sum = %s, want %s", got, hex.EncodeToString(want[:]))
	}
}

// Sum 幂等：重复取同值。
func TestHashingReader_SumIsIdempotent(t *testing.T) {
	hr := NewHashingReader(strings.NewReader("abc"), sha256.New())
	_, _ = hr.Read(make([]byte, 8))
	first := hr.Sum()
	for i := 0; i < 5; i++ {
		if got := hr.Sum(); got != first {
			t.Fatalf("第 %d 次 Sum = %s, want %s（摘要须幂等）", i, got, first)
		}
	}
}

// 分块读：喂给哈希器的字节必须与整体读一致（否则摘要失真）。
func TestHashingReader_ChunkedReadMatchesWhole(t *testing.T) {
	content := strings.Repeat("abcdefghij", 50)
	whole := NewHashingReader(strings.NewReader(content), sha256.New())
	_, _ = io.Copy(io.Discard, whole)

	chunked := NewHashingReader(strings.NewReader(content), sha256.New())
	buf := make([]byte, 7)
	for {
		_, err := chunked.Read(buf)
		if err != nil {
			break
		}
	}
	if whole.Sum() != chunked.Sum() {
		t.Fatalf("分块读与整体读摘要不一致: %s vs %s", chunked.Sum(), whole.Sum())
	}
}

// 中途错误原样透传（不包装成别的错误）。
type errReader struct{ err error }

func (e *errReader) Read(p []byte) (int, error) { return 0, e.err }

func TestHashingReader_ErrorPassthrough(t *testing.T) {
	sentinel := errors.New("底层读失败")
	hr := NewHashingReader(&errReader{err: sentinel}, sha256.New())
	_, err := hr.Read(make([]byte, 8))
	if !errors.Is(err, sentinel) {
		t.Fatalf("Read err = %v, want %v（err 须原样透传）", err, sentinel)
	}
}

// 空流：读出来是 EOF，摘要是空内容的摘要。
func TestHashingReader_EmptyStream(t *testing.T) {
	hr := NewHashingReader(strings.NewReader(""), sha256.New())
	_, err := hr.Read(make([]byte, 8))
	if !errors.Is(err, io.EOF) {
		t.Fatalf("空流 Read err = %v, want io.EOF", err)
	}
	empty := sha256.Sum256(nil)
	if got := hr.Sum(); got != hex.EncodeToString(empty[:]) {
		t.Fatalf("空流 Sum = %s, want %s", got, hex.EncodeToString(empty[:]))
	}
}

// 构造期 fail-fast：nil 参数 panic。
func TestHashingReader_NilParamsPanic(t *testing.T) {
	mustPanic := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatalf("%s: 期望 panic（构造期 fail-fast）", name)
			}
		}()
		fn()
	}
	mustPanic("nil reader", func() { NewHashingReader(nil, sha256.New()) })
	mustPanic("nil hash", func() { NewHashingReader(strings.NewReader("x"), nil) })
}

// ===== #744 Base64URL 字节对 =====

func TestBase64URLBytesPair(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"普通字节", []byte("hello world")},
		{"URL 敏感字符", []byte("a?b&c=d")},
		{"空切片", []byte{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			enc := Base64URLEncodeBytes(tc.data)
			got, err := Base64URLDecodeBytes(enc)
			if err != nil {
				t.Fatalf("解码报错: %v", err)
			}
			if string(got) != string(tc.data) {
				t.Fatalf("往返不一致: %q vs %q", got, tc.data)
			}
		})
	}
}

// 带填充变体：与无填充变体产出不同（填充位存在）。
func TestBase64URLBytes_IsPaddedVariant(t *testing.T) {
	data := []byte("a")
	padded := Base64URLEncodeBytes(data)
	raw := Base64RawURLEncodeBytes(data)
	if padded == raw {
		t.Fatalf("带填充与无填充产出相同: %s", padded)
	}
	if !strings.Contains(padded, "=") {
		t.Fatalf("带填充变体应含 '=': %s", padded)
	}
}
