package encoding

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestSha256Hex(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{"empty", []byte(""), "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"hello", []byte("hello"), "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Sha256Hex(tt.data); got != tt.want {
				t.Errorf("Sha256Hex() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSha256(t *testing.T) {
	result := Sha256("hello")
	if result != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Errorf("Sha256() = %v, want %v", result, "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824")
	}
}

func TestBase64Encode(t *testing.T) {
	result := Base64Encode("hello")
	if result != "aGVsbG8=" {
		t.Errorf("Base64Encode() = %v, want %v", result, "aGVsbG8=")
	}
}

func TestBase64Decode(t *testing.T) {
	result, err := Base64Decode("aGVsbG8=")
	if err != nil {
		t.Fatal(err)
	}
	if result != "hello" {
		t.Errorf("Base64Decode() = %v, want %v", result, "hello")
	}
}

func TestBase64URLEncode(t *testing.T) {
	result := Base64URLEncode("hello")
	if result != "aGVsbG8=" {
		t.Errorf("Base64URLEncode() = %v, want %v", result, "aGVsbG8=")
	}
}

func TestBase64URLDecode(t *testing.T) {
	result, err := Base64URLDecode("aGVsbG8=")
	if err != nil {
		t.Fatal(err)
	}
	if result != "hello" {
		t.Errorf("Base64URLDecode() = %v, want %v", result, "hello")
	}
}

func TestFnv1a64(t *testing.T) {
	result := Fnv1a64([]byte("hello"))
	if result == 0 {
		t.Error("Fnv1a64() should not return 0")
	}
	// FNV-1a 64 位标准向量："hello" 的已知值，锁定算法不被无意更改
	if result != 0xa430d84680aabd0b {
		t.Errorf("Fnv1a64(hello) = %#x, want %#x", result, uint64(0xa430d84680aabd0b))
	}
}

// TestBase64BytesSiblings 字节↔字节兄弟方法（pkg#12）：与 string 版编码互通，
// 解码返回原始字节（凭据还原/PEM DER 场景从类型层面表达意图）。
func TestBase64BytesSiblings(t *testing.T) {
	raw := []byte{0x00, 0xff, 0x10, 0xde, 0xad, 0xbe, 0xef}
	enc := Base64EncodeBytes(raw)
	if enc != Base64Encode(string(raw)) {
		t.Fatalf("Base64EncodeBytes 与 string 版编码不一致: %q", enc)
	}
	dec, err := Base64DecodeBytes(enc)
	if err != nil {
		t.Fatalf("Base64DecodeBytes err = %v", err)
	}
	if !bytes.Equal(dec, raw) {
		t.Fatalf("Base64DecodeBytes = %v, want %v", dec, raw)
	}
	// 非法输入报错
	if _, err := Base64DecodeBytes("!!not-base64!!"); err == nil {
		t.Fatal("invalid input must error")
	}
}

// TestSha256Tee #723：单遍 tee 的摘要与字节数判据——摘要与 Sha256Hex 同口径、
// 写失败时摘要无效（调用方不得拿部分摘要做比对）。
func TestSha256Tee(t *testing.T) {
	content := []byte("hello 你好 🎉 tee")
	var buf bytes.Buffer
	n, digest, err := Sha256Tee(bytes.NewReader(content), &buf)
	if err != nil {
		t.Fatalf("Sha256Tee err = %v", err)
	}
	if n != int64(len(content)) || buf.Len() != len(content) {
		t.Fatalf("字节数 n=%d buf=%d want %d", n, buf.Len(), len(content))
	}
	if digest != Sha256Hex(content) {
		t.Fatalf("摘要与 Sha256Hex 不同口径: %s", digest)
	}
	// 空输入
	var empty bytes.Buffer
	if n, digest, err = Sha256Tee(strings.NewReader(""), &empty); err != nil || n != 0 || digest != Sha256Hex(nil) {
		t.Fatalf("空输入: n=%d digest=%s err=%v", n, digest, err)
	}
	// 写失败：返回 err 且摘要无效，已写部分如实上报
	if _, digest, err = Sha256Tee(bytes.NewReader(content), &failWriterAt{limit: 5}); err == nil {
		t.Fatal("写失败必须报错")
	}
	if digest != "" {
		t.Fatalf("失败路径摘要必须无效: %s", digest)
	}
}

// failWriterAt 写到 limit 字节后永远报错。
type failWriterAt struct{ limit int }

func (f *failWriterAt) Write(p []byte) (int, error) {
	if f.limit <= 0 {
		return 0, errors.New("boom")
	}
	f.limit -= len(p)
	if f.limit < 0 {
		return len(p) + f.limit, errors.New("boom mid-write")
	}
	return len(p), nil
}
