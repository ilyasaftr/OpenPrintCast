package engine

import (
	"context"
	"log/slog"
	"time"

	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
)

// Retry backoff after the IPP server exits (for example a busy port
// 631 still held by the tray's standalone fallback during handover
// to the service). The first retry is quick so the service takes the
// port almost as soon as the fallback releases it, instead of
// sitting out a flat 10 s while the tray reports the port as taken;
// consecutive failures double the pause up to the old 10 s cap, so a
// port held by some other program is not hammered.
const (
	serverRetryInitialDelay = 500 * time.Millisecond
	serverRetryMaxDelay     = 10 * time.Second
	// serverHealthyRun is how long an attempt must have served
	// before its exit resets the backoff: a crash after healthy
	// running is a new incident, not the next step of a bind fight.
	serverHealthyRun = 30 * time.Second
)

// nextRetryDelay is the pause before the next attempt, given the
// previous pause (zero before the first retry) and how long the
// attempt that just exited ran.
func nextRetryDelay(prev, ranFor time.Duration) time.Duration {
	if ranFor >= serverHealthyRun || prev < serverRetryInitialDelay {
		return serverRetryInitialDelay
	}
	if next := prev * 2; next < serverRetryMaxDelay {
		return next
	}
	return serverRetryMaxDelay
}

// RunServerForever serves IPP + mDNS until ctx is cancelled, retrying with
// backoff instead of exiting the goroutine when RunForever returns an
// error. It returns only after ctx is done.
func RunServerForever(ctx context.Context, shared *bridgenet.SharedState, port int) {
	var delay time.Duration
	for {
		started := time.Now()
		err := bridgenet.RunForever(ctx, shared, port)
		if ctx.Err() != nil {
			return
		}
		delay = nextRetryDelay(delay, time.Since(started))
		if err != nil {
			slog.Default().With("component", "ipp").Error("ipp server exited; retrying", "err", err, "retry_in", delay)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
