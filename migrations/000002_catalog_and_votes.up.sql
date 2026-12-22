CREATE TABLE routes (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code                VARCHAR(32) NOT NULL CHECK (char_length(code) BETWEEN 1 AND 32),
    name                VARCHAR(120) NOT NULL CHECK (char_length(name) BETWEEN 2 AND 120),
    normalized_name     VARCHAR(120) NOT NULL,
    status              TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'active', 'rejected')),
    created_by_user_id  UUID NOT NULL REFERENCES users(id),
    approved_by_user_id UUID REFERENCES users(id),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at          TIMESTAMPTZ
);

CREATE INDEX idx_routes_status_active ON routes (status) WHERE deleted_at IS NULL;
CREATE INDEX idx_routes_normalized_name ON routes (normalized_name) WHERE deleted_at IS NULL;

CREATE TABLE route_paths (
    route_id   UUID PRIMARY KEY REFERENCES routes(id) ON DELETE CASCADE,
    path       GEOGRAPHY(LineString, 4326) NOT NULL,
    length_m   DOUBLE PRECISION NOT NULL CHECK (length_m > 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_route_paths_gist ON route_paths USING GIST (path);

CREATE TABLE stops (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    route_id           UUID NOT NULL REFERENCES routes(id) ON DELETE CASCADE,
    name               VARCHAR(120) NOT NULL CHECK (char_length(name) BETWEEN 2 AND 120),
    normalized_name    VARCHAR(120) NOT NULL,
    location           GEOGRAPHY(Point, 4326) NOT NULL,
    sequence_order     INTEGER NOT NULL CHECK (sequence_order >= 0),
    status             TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'active', 'rejected')),
    created_by_user_id UUID NOT NULL REFERENCES users(id),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ
);

CREATE UNIQUE INDEX uq_stops_route_seq_active
    ON stops (route_id, sequence_order)
    WHERE deleted_at IS NULL;
CREATE INDEX idx_stops_location_gist ON stops USING GIST (location);
CREATE INDEX idx_stops_route_status ON stops (route_id, status) WHERE deleted_at IS NULL;

CREATE TABLE buses (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    route_id           UUID NOT NULL REFERENCES routes(id) ON DELETE CASCADE,
    label              VARCHAR(64) NOT NULL CHECK (char_length(label) BETWEEN 1 AND 64),
    normalized_label   VARCHAR(64) NOT NULL,
    status             TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'active', 'rejected')),
    quarantined        BOOLEAN NOT NULL DEFAULT FALSE,
    quarantine_reason  VARCHAR(500) NOT NULL DEFAULT '',
    created_by_user_id UUID NOT NULL REFERENCES users(id),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ
);

CREATE UNIQUE INDEX uq_buses_route_label_active
    ON buses (route_id, normalized_label)
    WHERE deleted_at IS NULL;
CREATE INDEX idx_buses_route_status ON buses (route_id, status) WHERE deleted_at IS NULL;

CREATE TABLE votes (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    device_id   UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    target_type TEXT NOT NULL CHECK (target_type IN ('route', 'stop', 'bus')),
    target_id   UUID NOT NULL,
    vote        TEXT NOT NULL CHECK (vote IN ('confirm', 'reject')),
    weight      NUMERIC(4,2) NOT NULL CHECK (weight > 0 AND weight <= 1.00),
    device_tier TEXT NOT NULL CHECK (device_tier IN ('new', 'established', 'trusted')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_votes_device_target UNIQUE (device_id, target_type, target_id)
);

CREATE INDEX idx_votes_target ON votes (target_type, target_id);