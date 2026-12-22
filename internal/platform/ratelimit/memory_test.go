package ratelimit

import (
	"context"
	"testing"
	"time"
)

func TestMemoryLimiterTokenBucket(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	lim := NewMemoryLimiter(func() time.Time { return now })
	pol := PerDuration("test_vote", 2, 10*time.Second) // capacity 2, refill 0.2/s (1 per 5s)

	ctx := context.Background()

	dec, err := lim.Allow(ctx, "dev:1", pol)
	if err != nil || !dec.Allowed || dec.Remaining != 1 {
		t.Fatalf("1st request should succeed with remaining=1, got %+v err=%v", dec, err)
	}
	dec, err = lim.Allow(ctx, "dev:1", pol)
	if err != nil || !dec.Allowed || dec.Remaining != 0 {
		t.Fatalf("2nd request should succeed with remaining=0, got %+v err=%v", dec, err)
	}
	dec, err = lim.Allow(ctx, "dev:1", pol)
	if err != nil || dec.Allowed || dec.RetryAfter < 5*time.Second {
		t.Fatalf("3rd request should be denied with RetryAfter>=5s, got %+v err=%v", dec, err)
	}

	// Advance clock by 5 seconds -> 1 token refilled.
	now = now.Add(5 * time.Second)
	dec, err = lim.Allow(ctx, "dev:1", pol)
	if err != nil || !dec.Allowed {
		t.Fatalf("request after refill should succeed, got %+v err=%v", dec, err)
	}
}