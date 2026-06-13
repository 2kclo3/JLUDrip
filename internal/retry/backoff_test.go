package retry

import (
	"context"
	"testing"
	"time"

	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
)

type fixedRandom float64

func (f fixedRandom) Float64() float64 { return float64(f) }

func TestBackoffBoundsAndReset(t *testing.T) {
	backoff, err := NewBackoff(10*time.Millisecond, 40*time.Millisecond, 2, 0.5, fixedRandom(0))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		delay := backoff.Next()
		if delay < 10*time.Millisecond || delay > 40*time.Millisecond {
			t.Fatalf("delay out of bounds: %s", delay)
		}
	}
	backoff.Reset()
	if delay := backoff.Next(); delay != 10*time.Millisecond {
		t.Fatalf("delay after reset = %s", delay)
	}
}

func TestClassify(t *testing.T) {
	if got := Classify(context.Canceled); got != ClassCanceled {
		t.Fatalf("canceled class = %s", got)
	}
	if got := Classify(&drcomd.LoginRejectedError{Category: drcomd.RejectionCredential}); got != ClassCredential {
		t.Fatalf("credential class = %s", got)
	}
	if got := Classify(&drcomd.ProtocolError{Kind: drcomd.ErrorShortPacket}); got != ClassProtocol {
		t.Fatalf("protocol class = %s", got)
	}
}
