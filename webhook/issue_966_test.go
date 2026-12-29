package webhook

import "testing"

// #966 回归钉：Registry.Register 的 fail-fast 守卫必须拦 typed-nil Validator
// （无类型 nil 与 typed-nil 两种都拦），否则放行后首个 Validate 懒 panic。
func TestRegistryRegister_TypedNilValidatorPanics(t *testing.T) {
	cases := []struct {
		name string
		v    Validator
	}{
		{"无类型 nil", nil},
		{"typed-nil *HMACValidator", (*HMACValidator)(nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("Register(%s) 未 panic（构造期 fail-fast 守卫漏判）", tc.name)
				}
			}()
			NewRegistry().Register("gh", tc.v)
		})
	}
}

// 正对照：真实 HMACValidator 可正常注册并取回。
func TestRegistryRegister_RealValidator(t *testing.T) {
	rg := NewRegistry()
	v := NewHMACValidator([]byte("secret"), 5, "X-Signature")
	rg.Register("gh", v)
	if got, ok := rg.Validator("gh"); !ok || got != v {
		t.Fatalf("真实 Validator 应可注册并取回, ok=%v", ok)
	}
}
