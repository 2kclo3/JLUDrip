package session

import (
	"context"
	"time"

	"github.com/2kclo3/JLUDrip/internal/retry"
)

func waitForRetry(ctx context.Context, backoff *retry.Backoff) (time.Duration, error) {
	delay := backoff.Next()
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return delay, ctx.Err()
	case <-timer.C:
		return delay, nil
	}
}
