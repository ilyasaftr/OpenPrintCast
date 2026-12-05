//go:build !windows

package winfw

import (
	"context"
	"time"
)

// netshRunner has no netsh to run off Windows.
type netshRunner struct{}

func (netshRunner) Run(...string) (string, error) { return "", ErrUnsupported }

func isElevated() bool { return false }

// IsInProgramFiles is false outside Windows.
func IsInProgramFiles(string) bool { return false }

func runElevated(context.Context, string) (uint32, error) { return 0, ErrUnsupported }

// RunElevatedWithTimeout is unsupported outside Windows.
func RunElevatedWithTimeout(context.Context, string, time.Duration) (uint32, error) {
	return 0, ErrUnsupported
}
