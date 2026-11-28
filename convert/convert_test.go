package convert

import (
	"testing"
)

func TestStr2Int64(t *testing.T) {
	tests := []struct {
		s   string
		def int64
		out int64
	}{
		{"123", 0, 123},
		{"-1", 0, -1},
		{"abc", 42, 42},
		{"", 99, 99},
	}
	for _, tt := range tests {
		got := Str2Int64(tt.s, tt.def)
		if got != tt.out {
			t.Errorf("Str2Int64(%q, %d) = %d, want %d", tt.s, tt.def, got, tt.out)
		}
	}
}

func TestStr2Float64(t *testing.T) {
	tests := []struct {
		s   string
		def float64
		out float64
	}{
		{"3.14", 0, 3.14},
		{"abc", 1.0, 1.0},
	}
	for _, tt := range tests {
		got := Str2Float64(tt.s, tt.def)
		if got != tt.out {
			t.Errorf("Str2Float64(%q, %f) = %f, want %f", tt.s, tt.def, got, tt.out)
		}
	}
}

func TestStr2Bool(t *testing.T) {
	if !Str2Bool("true", false) {
		t.Error("expected true")
	}
	if Str2Bool("abc", false) {
		t.Error("expected false (default)")
	}
	if !Str2Bool("abc", true) {
		t.Error("expected true (default)")
	}
}

func TestBool2Str(t *testing.T) {
	if Bool2Str(true) != "true" {
		t.Error("expected 'true'")
	}
	if Bool2Str(false) != "false" {
		t.Error("expected 'false'")
	}
}

func TestInt64ToStr(t *testing.T) {
	if Int64ToStr(123) != "123" {
		t.Error("expected '123'")
	}
}

func TestConvertStruct(t *testing.T) {
	type Src struct {
		Name string
		Age  int
	}
	type Dst struct {
		Name string
		Age  int
		City string
	}

	src := Src{Name: "test", Age: 18}
	var dst Dst
	dst.City = "beijing"

	if err := ConvertStruct(src, &dst); err != nil {
		t.Fatal(err)
	}
	if dst.Name != "test" || dst.Age != 18 {
		t.Errorf("expected {test 18 beijing}, got %+v", dst)
	}
	if dst.City != "beijing" {
		t.Error("expected city preserved")
	}
}
