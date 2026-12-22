CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE devices (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    attestation_provider TEXT NOT NULL DEFAULT 'none'
        CHECK (attestation_provider IN ('none', 'play_integrity', 'app_attest')),
    attested_at          TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at           TIMESTAMPTZ
);

CREATE TABLE device_trust (
    device_id           UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    trust_score         NUMERIC(4,3) NOT NULL DEFAULT 0.100
        CHECK (trust_score >= 0.000 AND trust_score <= 1.000),
    tier                TEXT NOT NULL DEFAULT 'new'
        CHECK (tier IN ('new', 'established', 'trusted')),
    consensus_days      INTEGER NOT NULL DEFAULT 0 CHECK (consensus_days >= 0),
    consensus_reports   INTEGER NOT NULL DEFAULT 0 CHECK (consensus_reports >= 0),
    last_consensus_date DATE,
    valid_reports       INTEGER NOT NULL DEFAULT 0 CHECK (valid_reports >= 0),
    invalid_reports     INTEGER NOT NULL DEFAULT 0 CHECK (invalid_reports >= 0),
    outlier_reports     INTEGER NOT NULL DEFAULT 0 CHECK (outlier_reports >= 0),
    daily_reward_date   DATE,
    daily_reward_acc    NUMERIC(4,3) NOT NULL DEFAULT 0.000
        CHECK (daily_reward_acc >= 0.000 AND daily_reward_acc <= 1.000),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_device_trust_tier ON device_trust (tier);

CREATE TABLE users (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    oauth_provider TEXT NOT NULL CHECK (oauth_provider IN ('google', 'apple')),
    oauth_subject  TEXT NOT NULL CHECK (char_length(oauth_subject) BETWEEN 1 AND 255),
    role           TEXT NOT NULL DEFAULT 'verified_user'
        CHECK (role IN ('verified_user', 'moderator', 'admin')),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at     TIMESTAMPTZ
);

CREATE UNIQUE INDEX uq_users_oauth_active
    ON users (oauth_provider, oauth_subject)
    WHERE deleted_at IS NULL;

CREATE TABLE refresh_tokens (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash     TEXT NOT NULL UNIQUE,
    family_id      UUID NOT NULL,
    subject_type   TEXT NOT NULL CHECK (subject_type IN ('device', 'user')),
    subject_id     UUID NOT NULL,
    expires_at     TIMESTAMPTZ NOT NULL,
    revoked_at     TIMESTAMPTZ,
    replaced_by_id UUID REFERENCES refresh_tokens(id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_refresh_tokens_family ON refresh_tokens (family_id);
CREATE INDEX idx_refresh_tokens_subject ON refresh_tokens (subject_type, subject_id);