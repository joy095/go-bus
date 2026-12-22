package middleware

import (
	"net/http"
	"strings"

	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/platform/auth"
	"github.com/bus-tracker/api/internal/transport/http/dto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const PrincipalKey = "auth_principal"

type Principal struct {
	SubjectType string // "device" | "user"
	SubjectID   uuid.UUID
	Role        user.Role
	Attested    bool
}

func GetPrincipal(c *gin.Context) (Principal, bool) {
	v, ok := c.Get(PrincipalKey)
	if !ok {
		return Principal{}, false
	}
	p, ok := v.(Principal)
	return p, ok
}

// OptionalAuth parses a Bearer JWT if present; ignores absence, rejects malformed/invalid tokens.
func OptionalAuth(jwtMgr *auth.JWTManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		hdr := c.GetHeader("Authorization")
		if hdr == "" {
			c.Next()
			return
		}
		p, ok := parseBearer(jwtMgr, hdr)
		if !ok {
			dto.WriteError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Invalid or expired access token.")
			return
		}
		c.Set(PrincipalKey, p)
		c.Next()
	}
}

// RequireRoles enforces authentication and denies by default unless the principal has an allowed role.
func RequireRoles(jwtMgr *auth.JWTManager, allowed ...user.Role) gin.HandlerFunc {
	roleSet := make(map[user.Role]struct{}, len(allowed))
	for _, r := range allowed {
		roleSet[r] = struct{}{}
	}
	return func(c *gin.Context) {
		p, ok := GetPrincipal(c)
		if !ok {
			var parsed bool
			p, parsed = parseBearer(jwtMgr, c.GetHeader("Authorization"))
			if !parsed {
				dto.WriteError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
				return
			}
			c.Set(PrincipalKey, p)
		}
		if _, permitted := roleSet[p.Role]; !permitted {
			dto.WriteError(c, http.StatusForbidden, "FORBIDDEN", "Insufficient permissions.")
			return
		}
		c.Next()
	}
}

// RequireAttestedDevice rejects unattested anonymous devices for write actions when REQUIRE_ATTESTATION=true.
func RequireAttestedDevice(requireAttestation bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !requireAttestation {
			c.Next()
			return
		}
		p, ok := GetPrincipal(c)
		if !ok {
			dto.WriteError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
			return
		}
		if p.SubjectType == "device" && !p.Attested {
			dto.WriteError(c, http.StatusForbidden, "ATTESTATION_REQUIRED", "Attested device required for write operations.")
			return
		}
		c.Next()
	}
}

func parseBearer(jwtMgr *auth.JWTManager, header string) (Principal, bool) {
	if !strings.HasPrefix(header, "Bearer ") {
		return Principal{}, false
	}
	raw := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	if raw == "" {
		return Principal{}, false
	}
	claims, err := jwtMgr.Verify(raw)
	if err != nil {
		return Principal{}, false
	}
	id, err := uuid.Parse(claims.Subject)
	if err != nil {
		return Principal{}, false
	}
	return Principal{
		SubjectType: claims.SubjectType,
		SubjectID:   id,
		Role:        claims.Role,
		Attested:    claims.Attested,
	}, true
}