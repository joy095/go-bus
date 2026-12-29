package config

import (
	"strings"
	"testing"
)

func setValidBaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "development")
	t.Setenv("HTTP_ADDR", ":8080")
	t.Setenv("DATABASE_URL", "postgres://bus:bus@localhost:5432/bustracker?sslmode=disable")
	t.Setenv("JWT_SIGNING_KEY", strings.Repeat("a", 32))
	t.Setenv("IP_HASH_SECRET", strings.Repeat("b", 32))
}

func TestLoadValidDefaults(t *testing.T) {
	setValidBaseEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected valid config, got error: %v", err)
	}
	if cfg.Auth.RequireAttestation {
		t.Fatalf("expected REQUIRE_ATTESTATION default false in development")
	}
	if cfg.Votes.ApprovalTrustedVoters != 5 {
		t.Fatalf("expected default ApprovalTrustedVoters=5, got %d", cfg.Votes.ApprovalTrustedVoters)
	}
}

func TestLoadFailsFastOnInvalidConfig(t *testing.T) {
	setValidBaseEnv(t)
	t.Setenv("JWT_SIGNING_KEY", "too-short")

	if _, err := Load(); err == nil {
		t.Fatal("expected error for short JWT_SIGNING_KEY")
	}

	setValidBaseEnv(t)
	t.Setenv("TRUSTED_PROXIES", "not-an-ip")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid TRUSTED_PROXIES")
	}

	setValidBaseEnv(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("WS_ORIGIN_PATTERNS", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when WS_ORIGIN_PATTERNS missing in production")
	}
}

func TestProductionDefaultsRequireAttestation(t *testing.T) {
	setValidBaseEnv(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("WS_ORIGIN_PATTERNS", "app.bustracker.example")
	t.Setenv("AUTH_ROOT_URL", "https://api.bustracker.example")
	t.Setenv("SMTP_HOST", "smtp.example.com")
	t.Setenv("SMTP_USERNAME", "mailer")
	t.Setenv("SMTP_PASSWORD", "secret")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.Auth.RequireAttestation {
		t.Fatal("expected REQUIRE_ATTESTATION=true by default in production")
	}
}