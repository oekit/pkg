package envx

import (
	"errors"
	"strings"
	"testing"
)

// TestResolveWhitelistFromDuplicateKey（#856）：白名单解析与 ValidateKVList /
// MergeKVNoOverride 同纪律——重复键（字面/裸键混用）返回 ErrDuplicateKey，
// 文案只报序号与键、不携值。
func TestResolveWhitelistFromDuplicateKey(t *testing.T) {
	// 字面重复。
	if _, err := ResolveWhitelistFrom(nil, []string{"A=1", "A=2"}); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("字面重复应 ErrDuplicateKey, got %v", err)
	}
	// bare + 字面同键（host 有 A）。
	host := []string{"A=host-secret"}
	_, err := ResolveWhitelistFrom(host, []string{"A", "A=literal"})
	if !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("bare+字面同键应 ErrDuplicateKey, got %v", err)
	}
	if err != nil && (strings.Contains(err.Error(), "host-secret") || strings.Contains(err.Error(), "literal")) {
		t.Fatalf("错误文案不得携值: %v", err)
	}
	// bare 重复。
	if _, bareErr := ResolveWhitelistFrom(host, []string{"A", "A"}); !errors.Is(bareErr, ErrDuplicateKey) {
		t.Fatalf("bare 重复应 ErrDuplicateKey, got %v", bareErr)
	}
	// 不同键正常。
	got, err := ResolveWhitelistFrom([]string{"A=1", "B=2"}, []string{"A", "B=3", "C=4"})
	if err != nil || len(got) != 3 {
		t.Fatalf("不同键应成功: got=%v err=%v", got, err)
	}
}

// TestMergeKVNoOverrideIntraExtraDupLabel（#870）：extra 侧内部重复不得被
// 误报为「extra 与 base 都提供了键」。
func TestMergeKVNoOverrideIntraExtraDupLabel(t *testing.T) {
	_, err := MergeKVNoOverride([]string{"A=1"}, []string{"B=2", "B=3"})
	if !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("应 ErrDuplicateKey, got %v", err)
	}
	if strings.Contains(err.Error(), "extra 与 base 都提供了键") {
		t.Fatalf("extra 侧内重复被误标为跨侧冲突: %v", err)
	}
	if !strings.Contains(err.Error(), "extra") || !strings.Contains(err.Error(), "B") {
		t.Fatalf("文案应指明 extra 侧与键 B: %v", err)
	}
	// base 为 nil 时同理。
	_, err = MergeKVNoOverride(nil, []string{"X=1", "X=2"})
	if !errors.Is(err, ErrDuplicateKey) || strings.Contains(err.Error(), "extra 与 base 都提供了键") {
		t.Fatalf("base 为空时 extra 侧内重复误标: %v", err)
	}
	// 真跨侧冲突文案不变。
	_, err = MergeKVNoOverride([]string{"A=1"}, []string{"A=9"})
	if !errors.Is(err, ErrDuplicateKey) || !strings.Contains(err.Error(), "extra 与 base 都提供了键") {
		t.Fatalf("跨侧冲突文案应保持不变: %v", err)
	}
}
