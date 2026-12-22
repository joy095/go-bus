package attest

import (
	"context"
	"fmt"
	"strings"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/device"
)

type Result struct {
	Verified bool
	Provider device.AttestationProvider
}

// Verifier is the attestation hook for Google Play Integrity and Apple App Attest.
type Verifier interface {
	Verify(ctx context.Context, provider device.AttestationProvider, token string) (Result, error)
}

type ProviderHook func(ctx context.Context, token string) (bool, error)

type CompositeVerifier struct {
	requireAttestation bool
	hooks              map[device.AttestationProvider]ProviderHook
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
	}
}

func (v *CompositeVerifier) Verify(ctx context.Context, provider device.AttestationProvider, token string) (Result, error) {
	if provider == "" || provider == device.AttestNone {
		if v.requireAttestation {
			return Result{Verified: false, Provider: device.AttestNone}, domain.ErrAttestationRequired
		}
		return Result{Verified: false, Provider: device.AttestNone}, nil
	}
	if strings.TrimSpace(token) == "" {
		return Result{Verified: false, Provider: provider}, fmt.Errorf("%w: missing attestation token", domain.ErrAttestationRequired)
	}
	hook, ok := v.hooks[provider]
	if !ok {
		if v.requireAttestation {
			return Result{Verified: false, Provider: provider}, fmt.Errorf("%w: provider verifier not configured", domain.ErrAttestationRequired)
		}
		// In non-production dev mode, accept non-empty token when hook isn't wired.
		return Result{Verified: true, Provider: provider}, nil
	}
	valid, err := hook(ctx, token)
	if err != nil {
		return Result{Verified: false, Provider: provider}, fmt.Errorf("verify attestation (%s): %w", provider, err)
	}
	if !valid {
		return Result{Verified: false, Provider: provider}, domain.ErrAttestationRequired
	}
	return Result{Verified: true, Provider: provider}, nil
}