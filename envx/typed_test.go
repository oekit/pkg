package envx

import (
	"errors"
	"os"
	"testing"
	"time"
)

// ===== #739 强类型解析件 =====

// 真值集**逐字冻结测试**：家族惯例——真值集是配置契约，
// 一旦发布即冻结（新增别名 = 破坏性变更，须走 BREAKING + 公告）。
// 本用例把集合逐字写死，将来有人往 truthyValues / falsyValues 里
// 加别名时本测试即红，逼他走 BREAKING 流程。
func TestBool_TruthSetFrozen(t *testing.T) {
	truthy := []string{"1", "true", "TRUE", "True", "yes", "YES", "Yes", "on", "ON", "On"}
	falsy := []string{"0", "false", "FALSE", "False", "no", "NO", "No", "off", "OFF", "Off"}

	for _, v := range truthy {
		t.Setenv("EK_BOOL", v)
		got, err := Bool("EK_BOOL", false)
		if err != nil {
			t.Fatalf("Bool(%q) 报错: %v", v, err)
		}
		if !got {
			t.Fatalf("Bool(%q) = false, want true（真值集已冻结，不得增删）", v)
		}
	}
	for _, v := range falsy {
		t.Setenv("EK_BOOL", v)
		got, err := Bool("EK_BOOL", true)
		if err != nil {
			t.Fatalf("Bool(%q) 报错: %v", v, err)
		}
		if got {
			t.Fatalf("Bool(%q) = true, want false（真值集已冻结，不得增删）", v)
		}
	}
}

// 真值集之外的任何字面量都必须判非法（不得静默当 false）。
func TestBool_OutsideTruthSetIsError(t *testing.T) {
	for _, v := range []string{"y", "n", "enabled", "2", "-1", "t", "f", "TRUEE"} {
		t.Setenv("EK_BOOL", v)
		if _, err := Bool("EK_BOOL", false); err == nil {
			t.Fatalf("Bool(%q) 未报错（真值集外的字面量必须判非法）", v)
		}
	}
}

func TestBool(t *testing.T) {
	// 未设 ⇒ 缺省
	os.Unsetenv("EK_BOOL_UNSET")
	got, err := Bool("EK_BOOL_UNSET", true)
	if err != nil || !got {
		t.Fatalf("未设时 Bool = (%v, %v), want (true, nil)", got, err)
	}
	got, err = Bool("EK_BOOL_UNSET", false)
	if err != nil || got {
		t.Fatalf("未设时 Bool = (%v, %v), want (false, nil)", got, err)
	}

	// 空串 ⇒ 同未设
	t.Setenv("EK_BOOL_EMPTY", "")
	got, err = Bool("EK_BOOL_EMPTY", true)
	if err != nil || !got {
		t.Fatalf("空串时 Bool = (%v, %v), want (true, nil)", got, err)
	}

	// 非法 ⇒ 报错
	t.Setenv("EK_BOOL_BAD", "maybe")
	if _, err := Bool("EK_BOOL_BAD", false); err == nil {
		t.Fatal("非法值时 Bool 未报错")
	}
}

func TestDuration(t *testing.T) {
	os.Unsetenv("EK_DUR_UNSET")
	got, err := Duration("EK_DUR_UNSET", 5*time.Second)
	if err != nil || got != 5*time.Second {
		t.Fatalf("未设时 Duration = (%v, %v), want (5s, nil)", got, err)
	}

	t.Setenv("EK_DUR_EMPTY", "")
	got, err = Duration("EK_DUR_EMPTY", 3*time.Second)
	if err != nil || got != 3*time.Second {
		t.Fatalf("空串时 Duration = (%v, %v), want (3s, nil)", got, err)
	}

	t.Setenv("EK_DUR_OK", "1500ms")
	got, err = Duration("EK_DUR_OK", 0)
	if err != nil || got != 1500*time.Millisecond {
		t.Fatalf("Duration = (%v, %v), want (1.5s, nil)", got, err)
	}

	t.Setenv("EK_DUR_BAD", "10 seconds")
	if _, err := Duration("EK_DUR_BAD", 0); err == nil {
		t.Fatal("非法时长时 Duration 未报错")
	}
}

func TestInt(t *testing.T) {
	os.Unsetenv("EK_INT_UNSET")
	got, err := Int("EK_INT_UNSET", 42)
	if err != nil || got != 42 {
		t.Fatalf("未设时 Int = (%v, %v), want (42, nil)", got, err)
	}

	t.Setenv("EK_INT_EMPTY", "")
	got, err = Int("EK_INT_EMPTY", 7)
	if err != nil || got != 7 {
		t.Fatalf("空串时 Int = (%v, %v), want (7, nil)", got, err)
	}

	t.Setenv("EK_INT_OK", "-17")
	got, err = Int("EK_INT_OK", 0)
	if err != nil || got != -17 {
		t.Fatalf("Int = (%v, %v), want (-17, nil)", got, err)
	}

	t.Setenv("EK_INT_BAD", "17.5")
	if _, err := Int("EK_INT_BAD", 0); err == nil {
		t.Fatal("非法整数时 Int 未报错")
	}
}

// 错误文案不得携值（值可能是机密）。
func TestTypedErrors_DoNotLeakValue(t *testing.T) {
	secret := "s3cr3t-value"
	t.Setenv("EK_LEAK", secret)
	_, err := Bool("EK_LEAK", false)
	if err == nil {
		t.Fatal("非法值未报错")
	}
	if contains(err.Error(), secret) {
		t.Fatalf("错误文案携带了值: %q", err.Error())
	}
}

func contains(s, sub string) bool {
	return len(sub) > 0 && len(s) >= len(sub) && indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// ===== #743 白名单严格档 =====

func TestResolveWhitelistFromStrict(t *testing.T) {
	environ := []string{"HOST_VAR=host-value", "OTHER=x"}

	cases := []struct {
		name    string
		entries []string
		want    []string
		wantErr bool
	}{
		{"具形 K=V 透传", []string{"A=1"}, []string{"A=1"}, false},
		{"具形 K=V 带空格的值合法", []string{"A=a=b"}, []string{"A=a=b"}, false},
		{"从宿主环境取值", []string{"HOST_VAR"}, []string{"HOST_VAR=host-value"}, false},
		{"宿主没有的名字静默跳过", []string{"MISSING"}, []string{}, false},
		{"空键判非法", []string{"=1"}, nil, true},
		{"带首尾空白的键判非法", []string{" A=1"}, nil, true},
		{"缺键判非法", []string{"A"}, []string{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveWhitelistFromStrict(environ, tc.entries)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("期望报错但得到 %v", got)
				}
				if !errors.Is(err, ErrInvalidEntry) {
					t.Fatalf("错误未包装 ErrInvalidEntry: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveWhitelistFromStrict 报错: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

// 非严格档行为不变（存量调用方兼容面）——严格档是**新增**能力，
// 不是把旧行为改掉。
func TestResolveWhitelist_LenientUnchanged(t *testing.T) {
	environ := []string{"HOST_VAR=host-value"}
	got := ResolveWhitelistFrom(environ, []string{"=1", "HOST_VAR"})
	want := []string{"=1", "HOST_VAR=host-value"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// 错误文案只报序号不携值。
func TestResolveWhitelistFromStrict_ErrorDoesNotLeakValue(t *testing.T) {
	// 空键条目非法（键缺失），错误只报序号——值不得出现在文案里。
	_, err := ResolveWhitelistFromStrict(nil, []string{"=super-secret-value"})
	if err == nil {
		t.Fatal("期望报错")
	}
	if contains(err.Error(), "super-secret-value") {
		t.Fatalf("错误文案携带了值: %q", err.Error())
	}
}

// 裸键条目也过键名形态校验（#778 P2-5 反向测试）：issue 复现里
// host 的畸形键（"=v"、" KEY=x"）经裸键条目（""、" KEY"）原样中转进
// 输出——空键/首尾空白键正是严格档要堵的后门，两条入口必须同判据。
func TestResolveWhitelistFromStrict_裸键形态校验(t *testing.T) {
	// issue 复现现场：宿主环境表带畸形键。
	environ := []string{"=v", " KEY=x", "HOST_VAR=host-value"}
	bad := [][]string{
		{"", " KEY"},     // issue 复现原样：两条裸键畸形条目
		{""},             // 空裸键（哪怕宿主没有这个名字也要拒）
		{" KEY"},         // 首尾空白裸键（前导）
		{"KEY "},         // 首尾空白裸键（尾随）
		{"=v"},           // K=V 空键
		{" KEY=x"},       // K=V 首尾空白键
		{"=v", " KEY=x"}, // issue 点名的 K=V 两条
	}
	for _, entries := range bad {
		got, err := ResolveWhitelistFromStrict(environ, entries)
		if err == nil {
			t.Fatalf("条目 %q 应被拒，得到 %v", entries, got)
		}
		if !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("条目 %q 错误未包装 ErrInvalidEntry: %v", entries, err)
		}
	}
}

// 合法输入回归：严格档只加堵畸形形态，合法路径输出与宽松档逐位一致
// （additive 承诺：不改任何既有合法行为）。
func TestResolveWhitelistFromStrict_合法输入与宽松档逐位一致(t *testing.T) {
	environ := []string{"HOST_VAR=host-value", "OTHER=x", "EMPTY="}
	entries := []string{"A=1", "K=a=b", "HOST_VAR", "MISSING", "OTHER", "EMPTY"}

	strict, err := ResolveWhitelistFromStrict(environ, entries)
	if err != nil {
		t.Fatalf("合法输入不应报错: %v", err)
	}
	lenient := ResolveWhitelistFrom(environ, entries)
	want := []string{"A=1", "K=a=b", "HOST_VAR=host-value", "OTHER=x", "EMPTY="}
	if len(strict) != len(want) {
		t.Fatalf("严格档 got %v, want %v", strict, want)
	}
	for i := range want {
		if strict[i] != want[i] {
			t.Fatalf("严格档 got %v, want %v", strict, want)
		}
	}
	if len(strict) != len(lenient) {
		t.Fatalf("严格/宽松不一致：strict=%v lenient=%v", strict, lenient)
	}
	for i := range strict {
		if strict[i] != lenient[i] {
			t.Fatalf("严格/宽松不一致：strict=%v lenient=%v", strict, lenient)
		}
	}
}
