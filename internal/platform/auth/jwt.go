package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type Claims struct {
	SubjectType string    `json:"st"` // "device" | "user"
	Role        user.Role `json:"role"`
	Attested    bool      `json:"att"`
	jwt.RegisteredClaims
}

type JWTManager struct {
	signingKey []byte
	issuer     string
	accessTTL  time.Duration
}

func NewJWTManager(signingKey, issuer string, accessTTL time.Duration) *JWTManager {
	return &JWTManager{
		signingKey: []byte(signingKey),
		issuer:     issuer,
		accessTTL:  accessTTL,
	}
}

func (m *JWTManager) AccessTTL() time.Duration {
	return m.accessTTL
}

func (m *JWTManager) Issue(subjectType string, subjectID uuid.UUID, role user.Role, attested bool, now time.Time) (string, error) {
	claims := Claims{
		SubjectType: subjectType,
		Role:        role,
		Attested:    attested,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    m.issuer,
			Subject:   subjectID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(m.accessTTL)),
			ID:        uuid.NewString(),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(m.signingKey)
	if err != nil {
		return "", fmt.Errorf("sign jwt: %w", err)
	}
	return signed, nil
}

func (m *JWTManager) Verify(raw string) (*Claims, error) {
	tok, err := jwt.ParseWithClaims(raw, &Claims{}, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return m.signingKey, nil
	}, jwt.WithIssuer(m.issuer))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrUnauthorized, err)
	}
	claims, ok := tok.Claims.(*Claims)
	if !ok || !tok.Valid {
		return nil, errors.Join(domain.ErrUnauthorized, errors.New("invalid claims"))
	}
	if _, err := uuid.Parse(claims.Subject); err != nil {
		return nil, domain.ErrUnauthorized
	}
	return claims, nil
}