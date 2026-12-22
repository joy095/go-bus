package ratelimit

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/redis/go-redis/v9"
)

// Atomic Lua token bucket script.
var tokenBucketScript = redis.NewScript(`
local key = KEYS[1]
local capacity = tonumber(ARGV[1])
local refill_rate = tonumber(ARGV[2])
local now_ms = tonumber(ARGV[3])
local ttl_ms = tonumber(ARGV[4])

local data = redis.call("HMGET", key, "tokens", "ts")
local tokens = tonumber(data[1])
local last_ts = tonumber(data[2])

if tokens == nil or last_ts == nil then
    tokens = capacity
    last_ts = now_ms
else
    local elapsed = math.max(0, (now_ms - last_ts) / 1000.0)
    tokens = math.min(capacity, tokens + elapsed * refill_rate)
    last_ts = now_ms
end

local allowed = 0
local retry_ms = 0
if tokens >= 1.0 then
    tokens = tokens - 1.0
    allowed = 1
else
    retry_ms = math.ceil(((1.0 - tokens) / refill_rate) * 1000.0)
end

redis.call("HSET", key, "tokens", tokens, "ts", last_ts)
redis.call("PEXPIRE", key, ttl_ms)
return {allowed, math.floor(tokens), retry_ms}
`)

type RedisLimiter struct {
	client *redis.Client
}

func NewRedisLimiter(client *redis.Client) *RedisLimiter {
	return &RedisLimiter{client: client}
}

func (r *RedisLimiter) Allow(ctx context.Context, key string, policy Policy) (Decision, error) {
	fullKey := fmt.Sprintf("rl:%s:%s", policy.Name, key)
	res, err := tokenBucketScript.Run(ctx, r.client, []string{fullKey},
		policy.Capacity,
		policy.RefillRate,
		time.Now().UnixMilli(),
		policy.TTL.Milliseconds(),
	).Int64Slice()
	if err != nil {
		return Decision{}, fmt.Errorf("redis rate limit: %w", err)
	}
	retry := time.Duration(math.Ceil(float64(res[2])/1000.0)) * time.Second
	if res[0] == 0 && retry < time.Second {
		retry = time.Second
	}
	return Decision{
		Allowed:    res[0] == 1,
		Remaining:  int(res[1]),
		RetryAfter: retry,
	}, nil
}