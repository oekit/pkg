package contextx

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAlive(t *testing.T) {
	if err := Alive(context.Background()); err != nil {
		t.Fatalf("活 ctx 应返回 nil: %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Alive(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消 ctx 应透传 Canceled: %v", err)
	}
	timedOut, cancel2 := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel2()
	time.Sleep(2 * time.Millisecond)
	if err := Alive(timedOut); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时 ctx 应透传 DeadlineExceeded: %v", err)
	}
}
