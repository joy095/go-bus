package ratelimit

import (
	"context"
	"math"
	"sync"
	"time"
)

type bucket struct {
	tokens     float64
	lastRefill time.Time
	expiresAt  time.Time
}

type MemoryLimiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	nowFn   func() time.Time
}

func NewMemoryLimiter(nowFn func() time.Time) *MemoryLimiter {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &MemoryLimiter{
		buckets: make(map[string]*bucket),
		nowFn:   nowFn,
	}
}

func (m *MemoryLimiter) Allow(_ context.Context, key string, policy Policy) (Decision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.nowFn()
	fullKey := policy.Name + ":" + key
	b, exists := m.buckets[fullKey]
	if !exists || now.After(b.expiresAt) {
		b = &bucket{
			tokens:     policy.Capacity,
			lastRefill: now,
		}
		m.buckets[fullKey] = b
	}

	elapsed := now.Sub(b.lastRefill).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(policy.Capacity, b.tokens+elapsed*policy.RefillRate)
		b.lastRefill = now
	}
	b.expiresAt = now.Add(policy.TTL)

	// Opportunistic pruning if map grows large.
	if len(m.buckets) > 10000 {
		for k, v := range m.buckets {
			if now.After(v.expiresAt) {
				delete(m.buckets, k)
			}
		}
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return Decision{
			Allowed:   true,
			Remaining: int(math.Floor(b.tokens)),
		}, nil
	}

	needed := 1.0 - b.tokens
	waitSec := needed / policy.RefillRate
	retry := time.Duration(math.Ceil(waitSec)) * time.Second
	if retry < time.Second {
		retry = time.Second
	}
	return Decision{
		Allowed:    false,
		Remaining:  0,
		RetryAfter: retry,
	}, nil
}