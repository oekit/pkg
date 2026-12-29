package nilcheck

import "testing"

func TestIsNilInterface(t *testing.T) {
	type s struct{}
	var nilPtr *s
	var nilSlice []int
	var nilMap map[string]int
	var nilFunc func()
	var nilChan chan int
	var nilIface any
	tests := []struct {
		name string
		v    any
		want bool
	}{
		{"无类型 nil", nil, true},
		{"nil 接口值", nilIface, true},
		{"typed-nil 指针", nilPtr, true},
		{"typed-nil slice", nilSlice, true},
		{"typed-nil map", nilMap, true},
		{"typed-nil func", nilFunc, true},
		{"typed-nil chan", nilChan, true},
		{"非 nil 指针", &s{}, false},
		{"非 nil slice", []int{}, false},
		{"非 nil map", map[string]int{}, false},
		{"值类型", s{}, false},
		{"字符串", "", false},
		{"整数", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsNilInterface(tt.v); got != tt.want {
				t.Errorf("IsNilInterface(%#v) = %v, want %v", tt.v, got, tt.want)
			}
		})
	}
}
