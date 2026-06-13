package retry

import (
	"fmt"
	"math"
	"math/rand"
	"sync"
	"time"
)

type Random interface {
	Float64() float64
}

type Backoff struct {
	initial    time.Duration
	maximum    time.Duration
	multiplier float64
	jitter     float64
	random     Random

	mu      sync.Mutex
	attempt int
}

func NewBackoff(initial, maximum time.Duration, multiplier, jitter float64, random Random) (*Backoff, error) {
	if initial <= 0 {
		return nil, fmt.Errorf("initial delay must be positive")
	}
	if maximum < initial {
		return nil, fmt.Errorf("maximum delay must not be less than initial delay")
	}
	if math.IsNaN(multiplier) || math.IsInf(multiplier, 0) || multiplier < 1 {
		return nil, fmt.Errorf("multiplier must be at least 1")
	}
	if math.IsNaN(jitter) || math.IsInf(jitter, 0) || jitter < 0 || jitter > 1 {
		return nil, fmt.Errorf("jitter must be in range 0..1")
	}
	if random == nil {
		random = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	return &Backoff{
		initial: initial, maximum: maximum, multiplier: multiplier, jitter: jitter, random: random,
	}, nil
}

func (b *Backoff) Next() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	base := float64(b.initial) * math.Pow(b.multiplier, float64(b.attempt))
	if base > float64(b.maximum) || math.IsInf(base, 0) {
		base = float64(b.maximum)
	}
	b.attempt++
	factor := 1 + (b.random.Float64()*2-1)*b.jitter
	delay := time.Duration(base * factor)
	if delay < b.initial {
		return b.initial
	}
	if delay > b.maximum {
		return b.maximum
	}
	return delay
}

func (b *Backoff) Reset() {
	b.mu.Lock()
	b.attempt = 0
	b.mu.Unlock()
}
