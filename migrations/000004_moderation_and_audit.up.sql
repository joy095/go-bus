CREATE TABLE flags (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    reporter_device_id  UUID REFERENCES devices(id) ON DELETE SET NULL,
    target_type         TEXT NOT NULL CHECK (target_type IN ('route', 'stop', 'bus')),
    target_id           UUID NOT NULL,
    reason              TEXT NOT NULL CHECK (reason IN ('spam', 'duplicate', 'inaccurate', 'offensive', 'other')),
    details             VARCHAR(500) NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved', 'dismissed')),
    resolved_by_user_id UUID REFERENCES users(id),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at         TIMESTAMPTZ
);

CREATE UNIQUE INDEX uq_flags_open_device_target
    ON flags (reporter_device_id, target_type, target_id)
    WHERE status = 'open' AND reporter_device_id IS NOT NULL;
CREATE INDEX idx_flags_status_created ON flags (status, created_at DESC);

CREATE TABLE bans (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    target_type      TEXT NOT NULL CHECK (target_type IN ('device', 'user')),
    target_id        UUID NOT NULL,
    reason           VARCHAR(500) NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
    banned_by_user_id UUID REFERENCES users(id),
    expires_at       TIMESTAMPTZ,
    revoked_at       TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_bans_active_target
    ON bans (target_type, target_id)
    WHERE revoked_at IS NULL;

CREATE TABLE audit_log (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    actor_user_id UUID NOT NULL REFERENCES users(id),
    action        VARCHAR(64) NOT NULL,
    target_type   VARCHAR(32) NOT NULL,
    target_id     UUID NOT NULL,
    metadata      JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_audit_log_created ON audit_log (created_at DESC);
CREATE INDEX idx_audit_log_target ON audit_log (target_type, target_id);