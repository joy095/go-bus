package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/user"
)

type OAuthIdentity struct {
	Provider user.OAuthProvider
	Subject  string
}

// OAuthProviderVerifier allows plugging in Google, Apple, or future providers (e.g. phone OTP).
type OAuthProviderVerifier interface {
	Provider() user.OAuthProvider
	VerifyIDToken(ctx context.Context, idToken string) (OAuthIdentity, error)
}

type OAuthRegistry struct {
	providers map[user.OAuthProvider]OAuthProviderVerifier
}

func NewOAuthRegistry(verifiers ...OAuthProviderVerifier) *OAuthRegistry {
	m := make(map[user.OAuthProvider]OAuthProviderVerifier, len(verifiers))
	for _, v := range verifiers {
		if v != nil {
			m[v.Provider()] = v
		}
	}
	return &OAuthRegistry{providers: m}
}

func (r *OAuthRegistry) Verify(ctx context.Context, provider user.OAuthProvider, idToken string) (OAuthIdentity, error) {
	v, ok := r.providers[provider]
	if !ok {
		return OAuthIdentity{}, fmt.Errorf("%w: unsupported oauth provider", domain.ErrValidation)
	}
	return v.VerifyIDToken(ctx, idToken)
}

// GoogleVerifier validates Google ID tokens via Google's tokeninfo endpoint.
type GoogleVerifier struct {
	clientID   string
	httpClient *http.Client
}

func NewGoogleVerifier(clientID string) *GoogleVerifier {
	return &GoogleVerifier{
		clientID:   clientID,
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}
}

func (g *GoogleVerifier) Provider() user.OAuthProvider { return user.ProviderGoogle }

func (g *GoogleVerifier) VerifyIDToken(ctx context.Context, idToken string) (OAuthIdentity, error) {
	if g.clientID == "" || strings.TrimSpace(idToken) == "" {
		return OAuthIdentity{}, domain.ErrUnauthorized
	}
	endpoint := "https://oauth2.googleapis.com/tokeninfo?id_token=" + url.QueryEscape(idToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return OAuthIdentity{}, fmt.Errorf("google verify request: %w", err)
	}
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return OAuthIdentity{}, fmt.Errorf("google tokeninfo call: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return OAuthIdentity{}, domain.ErrUnauthorized
	}
	var payload struct {
		Aud string `json:"aud"`
		Sub string `json:"sub"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return OAuthIdentity{}, domain.ErrUnauthorized
	}
	if payload.Aud != g.clientID || payload.Sub == "" {
		return OAuthIdentity{}, domain.ErrUnauthorized
	}
	return OAuthIdentity{Provider: user.ProviderGoogle, Subject: payload.Sub}, nil
}

// AppleVerifier verifies Sign in with Apple identity tokens (stub hook ready for JWKS verification).
type AppleVerifier struct {
	clientID string
	verifyFn func(ctx context.Context, idToken, clientID string) (string, error)
}

func NewAppleVerifier(clientID string, verifyFn func(ctx context.Context, idToken, clientID string) (string, error)) *AppleVerifier {
	return &AppleVerifier{clientID: clientID, verifyFn: verifyFn}
}

func (a *AppleVerifier) Provider() user.OAuthProvider { return user.ProviderApple }

func (a *AppleVerifier) VerifyIDToken(ctx context.Context, idToken string) (OAuthIdentity, error) {
	if a.clientID == "" || strings.TrimSpace(idToken) == "" {
		return OAuthIdentity{}, domain.ErrUnauthorized
	}
	if a.verifyFn == nil {
		return OAuthIdentity{}, errors.Join(domain.ErrUnauthorized, errors.New("apple jwks verifier not configured"))
	}
	sub, err := a.verifyFn(ctx, idToken, a.clientID)
	if err != nil || sub == "" {
		return OAuthIdentity{}, domain.ErrUnauthorized
	}
	return OAuthIdentity{Provider: user.ProviderApple, Subject: sub}, nil
}