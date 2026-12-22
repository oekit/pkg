package envx

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestCheckKVEntry(t *testing.T) {
	tests := []struct {
		in   string
		key  string
		want bool
	}{
		{"K=V", "K", true},
		{"K=", "K", true},    // 空值合法（显式置空是常见语义）
		{"=V", "", false},    // 键缺失
		{"K", "", false},     // 没有 =（白名单名形态，不是 K=V）
		{" K=V", "", false},  // 键含首部空白
		{"K =V", "", false},  // 键含尾部空白
		{"K=A=B", "K", true}, // 值含 = 原样（Cut 只切第一个）
		{"", "", false},      // 空条目
	}
	for _, tt := range tests {
		key, ok := CheckKVEntry(tt.in)
		if ok != tt.want || key != tt.key {
			t.Errorf("CheckKVEntry(%q) = (%q, %v)，want (%q, %v)", tt.in, key, ok, tt.key, tt.want)
		}
	}
}

func TestValidateKVList(t *testing.T) {
	if err := ValidateKVList("spec", []string{"A=1", "B=2"}); err != nil {
		t.Fatalf("合法清单不应报错: %v", err)
	}
	if err := ValidateKVList("spec", []string{"A=1", "A=2"}); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("侧内重复应判 ErrDuplicateKey: %v", err)
	}
	if err := ValidateKVList("spec", []string{"A=1", "bad"}); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("形态非法应判 ErrInvalidEntry: %v", err)
	}
	err := ValidateKVList("workspace", []string{"bad"})
	if got := err.Error(); !strings.Contains(got, "workspace") || !strings.Contains(got, "第 1 条") {
		t.Fatalf("文案应带 label 与序号: %q", got)
	}
	// 值可能是机密：文案不得携带条目值
	if strings.Contains(err.Error(), "bad=") {
		t.Fatalf("文案不应携带条目值: %q", err.Error())
	}
}

func TestMergeKVNoOverride(t *testing.T) {
	out, err := MergeKVNoOverride([]string{"B=2", "A=1"}, []string{"C=3"})
	if err != nil {
		t.Fatalf("无冲突合并: %v", err)
	}
	if !slices.Equal(out, []string{"A=1", "B=2", "C=3"}) {
		t.Fatalf("结果应按整条确定性排序: %v", out)
	}
	// 跨侧冲突即拒（不静默覆盖）
	_, err = MergeKVNoOverride([]string{"A=1"}, []string{"A=9"})
	if !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("跨侧键冲突应判 ErrDuplicateKey: %v", err)
	}
	// 侧内重复也要先判出来
	if _, err = MergeKVNoOverride([]string{"A=1", "A=2"}, nil); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("base 侧内重复应判: %v", err)
	}
	if _, err = MergeKVNoOverride(nil, []string{"X=1", "X=2"}); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("extra 侧内重复应判: %v", err)
	}
	if out, err = MergeKVNoOverride(nil, nil); err != nil || len(out) != 0 {
		t.Fatalf("空输入: %v %v", out, err)
	}
}

func TestResolveWhitelistFrom(t *testing.T) {
	environ := []string{"HOME=/home/u", "PATH=/bin", "含=号=值"}
	got, err := ResolveWhitelistFrom(environ, []string{"HOME", "K=V", "MISSING", "含=号"})
	if err != nil {
		t.Fatalf("合法白名单不应报错: %v", err)
	}
	// K=V 已具形 → 原样透传（含 = 即具形，不再查环境）；MISSING 取不到 → 静默跳过
	want := []string{"HOME=/home/u", "K=V", "含=号"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got, err2 := ResolveWhitelistFrom(environ, nil); err2 != nil || len(got) != 0 {
		t.Fatalf("空白名单: got=%v err=%v", got, err2)
	}
	if got, err2 := ResolveWhitelistFrom(nil, []string{"HOME"}); err2 != nil || len(got) != 0 {
		t.Fatalf("空环境取不到应跳过: got=%v err=%v", got, err2)
	}
	// 严格校验是唯一口径：畸形条目返回 ErrInvalidEntry，文案只报序号不携值。
	_, err = ResolveWhitelistFrom(environ, []string{"=super-secret-value"})
	if !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("空键条目应判 ErrInvalidEntry: %v", err)
	}
	if !strings.Contains(err.Error(), "第 1 条") || strings.Contains(err.Error(), "super-secret-value") {
		t.Fatalf("错误文案应只报序号不携值: %q", err.Error())
	}
}
