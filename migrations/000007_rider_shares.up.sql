CREATE TABLE rider_shares (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    route_id UUID NOT NULL REFERENCES routes(id) ON DELETE CASCADE,
    bus_id UUID REFERENCES buses(id) ON DELETE SET NULL,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at TIMESTAMPTZ,
    CHECK (ended_at IS NULL OR ended_at >= created_at)
);
CREATE INDEX idx_rider_shares_active_route ON rider_shares(route_id, created_at DESC) WHERE ended_at IS NULL;
CREATE INDEX idx_rider_shares_device_active ON rider_shares(device_id) WHERE ended_at IS NULL;
CREATE TABLE rider_share_points (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    share_id UUID NOT NULL REFERENCES rider_shares(id) ON DELETE CASCADE,
    location GEOGRAPHY(Point,4326) NOT NULL,
    accuracy_m REAL NOT NULL CHECK (accuracy_m >= 0 AND accuracy_m <= 200),
    captured_at TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_rider_share_points_share_time ON rider_share_points(share_id,captured_at DESC);
