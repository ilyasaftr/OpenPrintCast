package engine

import (
	"testing"
	"time"
)

func TestNextRetryDelay(t *testing.T) {
	// Consecutive quick failures (the port is still held during
	// handover): 500ms, doubling to the 10s cap and staying there.
	want := []time.Duration{
		500 * time.Millisecond,
		time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		10 * time.Second,
		10 * time.Second,
	}
	delay := time.Duration(0)
	for i, w := range want {
		delay = nextRetryDelay(delay, 0)
		if delay != w {
			t.Fatalf("retry %d: delay = %v, want %v", i+1, delay, w)
		}
	}

	// An attempt that served healthily resets the backoff, so a
	// later crash retries quickly instead of inheriting the cap.
	if got := nextRetryDelay(serverRetryMaxDelay, serverHealthyRun); got != serverRetryInitialDelay {
		t.Fatalf("after a healthy run: delay = %v, want %v", got, serverRetryInitialDelay)
	}
	if got := nextRetryDelay(serverRetryMaxDelay, time.Hour); got != serverRetryInitialDelay {
		t.Fatalf("after a long run: delay = %v, want %v", got, serverRetryInitialDelay)
	}
	// Just under the healthy threshold the backoff still grows.
	if got := nextRetryDelay(4*time.Second, serverHealthyRun-time.Second); got != 8*time.Second {
		t.Fatalf("under the healthy threshold: delay = %v, want 8s", got)
	}
}
