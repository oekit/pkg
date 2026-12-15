//go:build !linux

package procfs

import (
	"errors"
	"testing"
)

func TestReadUnsupportedOnNonLinux(t *testing.T) {
	if _, err := ReadPressure("cpu"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("ReadPressure want ErrUnsupported, got %v", err)
	}
	if _, err := ReadProcStat(1); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("ReadProcStat want ErrUnsupported, got %v", err)
	}
	if _, err := ReadProcStatus(1); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("ReadProcStatus want ErrUnsupported, got %v", err)
	}
}
