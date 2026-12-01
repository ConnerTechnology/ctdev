package cmd

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWaitUntilReturnsOnceDone(t *testing.T) {
	tick := make(chan time.Time)
	checks := 0
	result := make(chan error, 1)
	go func() {
		result <- waitUntil(context.Background(), tick, func() bool { checks++; return checks == 3 })
	}()
	tick <- time.Time{}
	tick <- time.Time{}
	if err := <-result; err != nil {
		t.Fatalf("waitUntil = %v, want nil", err)
	}
	if checks != 3 {
		t.Fatalf("checked %d times, want 3", checks)
	}
}

func TestWaitUntilStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := waitUntil(ctx, make(chan time.Time), func() bool { return false })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("waitUntil = %v, want context.Canceled", err)
	}
}
