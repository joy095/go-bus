package ratelimit

import (
	"context"
	"time"
)

// Policy defines a token bucket: Capacity tokens refilling at RatePerSecond.
type Policy struct {
	Name       string
	Capacity   float64
	RefillRate float64 // tokens per second
	TTL        time.Duration
}

type Decision struct {
	Allowed    bool
	Remaining  int
	RetryAfter time.Duration
}

type Limiter interface {
	Allow(ctx context.Context, key string, policy Policy) (Decision, error)
}

func PerDuration(name string, count int, window time.Duration) Policy {
	return Policy{
		Name:       name,
		Capacity:   float64(count),
		RefillRate: float64(count) / window.Seconds(),
		TTL:        window * 2,
	}
}