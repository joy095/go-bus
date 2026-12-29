package attest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/platform/auth"
)

type Result struct {
	Verified bool
	Provider device.AttestationProvider
}

type Payload struct {
	Provider  device.AttestationProvider
	Token     string
	Challenge string
	KeyID     string
}

type ChallengeStore interface {
	Issue(ctx context.Context, ttl time.Duration) (string, error)
	Consume(ctx context.Context, raw string) error
}

type memChallenge struct {
	expiresAt time.Time
}

type MemoryChallengeStore struct {
	mu      sync.Mutex
	entries map[string]memChallenge
}

func NewMemoryChallengeStore() *MemoryChallengeStore {
	return &MemoryChallengeStore{entries: make(map[string]memChallenge)}
}

func (s *MemoryChallengeStore) Issue(_ context.Context, ttl time.Duration) (string, error) {
	raw, err := auth.GenerateOpaqueToken(32)
	if err != nil {
		return "", err
	}
	hash := auth.HashToken(raw)
	now := time.Now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) > 10000 {
		for k, v := range s.entries {
			if now.After(v.expiresAt) {
				delete(s.entries, k)
			}
		}
	}
	s.entries[hash] = memChallenge{expiresAt: now.Add(ttl)}
	return raw, nil
}

func (s *MemoryChallengeStore) Consume(_ context.Context, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return domain.ErrUnauthorized
	}
	hash := auth.HashToken(trimmed)

	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[hash]
	if !ok {
		return domain.ErrUnauthorized
	}
	delete(s.entries, hash)
	if time.Now().UTC().After(entry.expiresAt) {
		return domain.ErrUnauthorized
	}
	return nil
}

type Verifier interface {
	Verify(ctx context.Context, provider device.AttestationProvider, token string) (Result, error)
}

type PayloadVerifier interface {
	Verifier
	VerifyPayload(ctx context.Context, p Payload) (Result, error)
}

type ProviderHook func(ctx context.Context, token string) (bool, error)
type PayloadProviderHook func(ctx context.Context, p Payload) (bool, error)

type CompositeVerifier struct {
	requireAttestation bool
	hooks              map[device.AttestationProvider]ProviderHook
	payloadHooks       map[device.AttestationProvider]PayloadProviderHook
	challenges         ChallengeStore
}

func NewCompositeVerifier(requireAttestation bool, playHook, appAttestHook ProviderHook) *CompositeVerifier {
	hooks := map[device.AttestationProvider]ProviderHook{}
	if playHook != nil {
		hooks[device.AttestPlayIntegrity] = playHook
	}
	if appAttestHook != nil {
		hooks[device.AttestAppAttest] = appAttestHook
	}
	return &CompositeVerifier{
		requireAttestation: requireAttestation,
		hooks:              hooks,
		payloadHooks:       map[device.AttestationProvider]PayloadProviderHook{},
	}
}

func (v *CompositeVerifier) WithChallengeStore(store ChallengeStore) *CompositeVerifier {
	v.challenges = store
	return v
}

func (v *CompositeVerifier) WithPayloadHook(provider device.AttestationProvider, hook PayloadProviderHook) *CompositeVerifier {
	if hook != nil {
		v.payloadHooks[provider] = hook
	}
	return v
}

func (v *CompositeVerifier) Verify(ctx context.Context, provider device.AttestationProvider, token string) (Result, error) {
	return v.VerifyPayload(ctx, Payload{Provider: provider, Token: token})
}

func (v *CompositeVerifier) VerifyPayload(ctx context.Context, p Payload) (Result, error) {
	provider := p.Provider
	if provider == "" || provider == device.AttestNone {
		if v.requireAttestation {
			return Result{Verified: false, Provider: device.AttestNone}, domain.ErrAttestationRequired
		}
		return Result{Verified: false, Provider: device.AttestNone}, nil
	}
	if strings.TrimSpace(p.Token) == "" {
		return Result{Verified: false, Provider: provider}, fmt.Errorf("%w: missing attestation token", domain.ErrAttestationRequired)
	}
	if provider == device.AttestAppAttest && v.requireAttestation && strings.TrimSpace(p.KeyID) == "" {
		return Result{Verified: false, Provider: provider}, fmt.Errorf("%w: missing app attest key_id", domain.ErrAttestationRequired)
	}
	if v.challenges != nil && strings.TrimSpace(p.Challenge) != "" {
		if err := v.challenges.Consume(ctx, p.Challenge); err != nil {
			return Result{Verified: false, Provider: provider}, fmt.Errorf("%w: invalid or expired attestation challenge", domain.ErrAttestationRequired)
		}
	} else if v.challenges != nil && v.requireAttestation {
		return Result{Verified: false, Provider: provider}, fmt.Errorf("%w: attestation challenge required", domain.ErrAttestationRequired)
	}

	if phook, ok := v.payloadHooks[provider]; ok {
		valid, err := phook(ctx, p)
		if err != nil {
			return Result{Verified: false, Provider: provider}, fmt.Errorf("verify attestation (%s): %w", provider, err)
		}
		if !valid {
			return Result{Verified: false, Provider: provider}, domain.ErrAttestationRequired
		}
		return Result{Verified: true, Provider: provider}, nil
	}

	hook, ok := v.hooks[provider]
	if !ok {
		if v.requireAttestation {
			return Result{Verified: false, Provider: provider}, fmt.Errorf("%w: provider verifier not configured", domain.ErrAttestationRequired)
		}
		// In non-production dev mode, accept non-empty token when hook isn't wired.
		return Result{Verified: true, Provider: provider}, nil
	}
	valid, err := hook(ctx, p.Token)
	if err != nil {
		return Result{Verified: false, Provider: provider}, fmt.Errorf("verify attestation (%s): %w", provider, err)
	}
	if !valid {
		return Result{Verified: false, Provider: provider}, domain.ErrAttestationRequired
	}
	return Result{Verified: true, Provider: provider}, nil
}