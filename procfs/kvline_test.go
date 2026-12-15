package procfs

import "testing"

func TestParseKeyValueLines(t *testing.T) {
	raw := "some avg10=0.00 avg300=1.50 avg_total=12345\r\n\nfull avg10=2.00 avg300=3.00 avg_total=99\n"
	lines, err := ParseKeyValueLines(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %d", len(lines))
	}
	if lines[0].Label != "some" || lines[0].Fields["avg10"] != "0.00" || lines[0].Fields["avg_total"] != "12345" {
		t.Fatalf("line 0 mismatch: %+v", lines[0])
	}
	if lines[1].Label != "full" || lines[1].Fields["avg300"] != "3.00" {
		t.Fatalf("line 1 mismatch: %+v", lines[1])
	}
}

func TestParseKeyValueLinesErrors(t *testing.T) {
	cases := []string{
		"some\n",                 // 缺 k=v
		"some avg10\n",           // 无等号
		"some =1\n",              // 空键
		"some avg10=0 avg10=1\n", // 同行重复键
	}
	for _, raw := range cases {
		if _, err := ParseKeyValueLines(raw); err == nil {
			t.Fatalf("want error for %q", raw)
		}
	}
}
