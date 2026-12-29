-- Email/password + OTP accounts. Replaces Google/Apple OAuth sign-in.
ALTER TABLE users DROP CONSTRAINT users_oauth_provider_check;
ALTER TABLE users ADD CONSTRAINT users_oauth_provider_check
    CHECK (oauth_provider IN ('google', 'apple', 'email'));

CREATE TABLE auth_users (
    email            TEXT PRIMARY KEY CHECK (email = lower(email)),
    user_id          UUID NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    password         TEXT NOT NULL,
    confirmed        BOOLEAN NOT NULL DEFAULT FALSE,
    confirm_selector TEXT UNIQUE,
    confirm_verifier TEXT,
    recover_selector TEXT UNIQUE,
    recover_verifier TEXT,
    recover_expiry   TIMESTAMPTZ,
    attempt_count    INTEGER NOT NULL DEFAULT 0,
    last_attempt     TIMESTAMPTZ,
    locked_until     TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Ban state. banned_until is Unix time in SECONDS.
--   banned=0, any          -> not banned
--   banned=1, 0            -> permanent ban
--   banned=1, future time  -> temporary ban
--   banned=1, past time    -> expired, so allowed (no cleanup job needed)
ALTER TABLE auth_users ADD COLUMN banned INTEGER NOT NULL DEFAULT 0 CHECK (banned IN (0,1));
ALTER TABLE auth_users ADD COLUMN banned_until INTEGER NOT NULL DEFAULT 0;

-- One pending code per account. Only a bcrypt hash is stored.
CREATE TABLE auth_email_otps (
    email        TEXT PRIMARY KEY REFERENCES auth_users(email) ON DELETE CASCADE,
    code_hash    TEXT NOT NULL,
    expires_at   TIMESTAMPTZ NOT NULL,
    attempts     INTEGER NOT NULL DEFAULT 0,
    sent_at      TIMESTAMPTZ NOT NULL,
    window_start TIMESTAMPTZ NOT NULL,
    send_count   INTEGER NOT NULL DEFAULT 1
);
