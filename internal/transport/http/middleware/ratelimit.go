package middleware

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/bus-tracker/api/internal/platform/metrics"
	"github.com/bus-tracker/api/internal/platform/ratelimit"
	"github.com/bus-tracker/api/internal/transport/http/dto"
	"github.com/gin-gonic/gin"
)

type KeyScope string

const (
	ScopeIP     KeyScope = "ip"
	ScopeDevice KeyScope = "device"
	ScopeUser   KeyScope = "user"
	ScopeSubject KeyScope = "subject"
)

type RateLimitRule struct {
	Scope  KeyScope
	Policy ratelimit.Policy
}

func RateLimit(limiter ratelimit.Limiter, m *metrics.Registry, rules ...RateLimitRule) gin.HandlerFunc {
	return func(c *gin.Context) {
		if limiter == nil {
			c.Next()
			return
		}
		for _, rule := range rules {
			key, ok := extractLimitKey(c, rule.Scope)
			if !ok {
				continue
			}
			dec, err := limiter.Allow(c.Request.Context(), key, rule.Policy)
			if err != nil {
				// Fail closed for write-protection safety if the rate limiter returns an error.
				dto.WriteError(c, http.StatusServiceUnavailable, "RATE_LIMITER_UNAVAILABLE", "Service temporarily unavailable.")
				return
			}
			if !dec.Allowed {
				if m != nil {
					m.RateLimitHits.WithLabelValues(rule.Policy.Name, string(rule.Scope)).Inc()
				}
				retrySec := int(dec.RetryAfter.Seconds())
				if retrySec < 1 {
					retrySec = 1
				}
				c.Header("Retry-After", strconv.Itoa(retrySec))
				dto.WriteError(c, http.StatusTooManyRequests, "RATE_LIMITED", "Too many requests. Please retry later.")
				return
			}
		}
		c.Next()
	}
}

func extractLimitKey(c *gin.Context, scope KeyScope) (string, bool) {
	switch scope {
	case ScopeIP:
		return "ip:" + c.ClientIP(), true
	case ScopeDevice:
		p, ok := GetPrincipal(c)
		if !ok || p.SubjectType != "device" {
			return "", false
		}
		return "dev:" + p.SubjectID.String(), true
	case ScopeUser:
		p, ok := GetPrincipal(c)
		if !ok || p.SubjectType != "user" {
			return "", false
		}
		return "usr:" + p.SubjectID.String(), true
	case ScopeSubject:
		p, ok := GetPrincipal(c)
		if !ok {
			return "ip:" + c.ClientIP(), true
		}
		return fmt.Sprintf("%s:%s", p.SubjectType, p.SubjectID.String()), true
	default:
		return "", false
	}
}