CREATE TABLE location_reports (
    id                UUID NOT NULL DEFAULT gen_random_uuid(),
    bus_id            UUID NOT NULL REFERENCES buses(id) ON DELETE CASCADE,
    device_id         UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    location          GEOGRAPHY(Point, 4326) NOT NULL,
    accuracy_m        REAL NOT NULL CHECK (accuracy_m >= 0),
    implied_speed_mps REAL NOT NULL DEFAULT 0 CHECK (implied_speed_mps >= 0),
    route_fraction    DOUBLE PRECISION NOT NULL DEFAULT 0
        CHECK (route_fraction >= 0 AND route_fraction <= 1),
    client_timestamp  TIMESTAMPTZ,
    received_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ip_hash           TEXT NOT NULL,
    valid             BOOLEAN NOT NULL,
    rejection_reason  TEXT NOT NULL DEFAULT '',
    is_outlier        BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (id, received_at)
) PARTITION BY RANGE (received_at);

CREATE INDEX idx_location_reports_bus_time
    ON location_reports (bus_id, received_at DESC);
CREATE INDEX idx_location_reports_device_time
    ON location_reports (device_id, received_at DESC);
CREATE INDEX idx_location_reports_rejected_stats
    ON location_reports (valid, rejection_reason, received_at DESC);

-- Helper to ensure a daily UTC partition exists for a given date.
CREATE OR REPLACE FUNCTION ensure_location_reports_partition(target_date DATE)
RETURNS VOID LANGUAGE plpgsql AS $$
DECLARE
    part_name TEXT := format('location_reports_%s', to_char(target_date, 'YYYY_MM_DD'));
    start_ts  TIMESTAMPTZ := (target_date::TIMESTAMP AT TIME ZONE 'UTC');
    end_ts    TIMESTAMPTZ := ((target_date + 1)::TIMESTAMP AT TIME ZONE 'UTC');
BEGIN
    EXECUTE format(
        'CREATE TABLE IF NOT EXISTS %I PARTITION OF location_reports FOR VALUES FROM (%L) TO (%L)',
        part_name, start_ts, end_ts
    );
END;
$$;

-- Pre-create partitions for today and the next 3 days.
SELECT ensure_location_reports_partition((CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::DATE + i)
FROM generate_series(0, 3) AS s(i);