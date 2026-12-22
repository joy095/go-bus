DROP INDEX IF EXISTS uq_stops_route_seq_active;
CREATE UNIQUE INDEX uq_stops_route_seq_active
    ON stops (route_id, sequence_order)
    WHERE deleted_at IS NULL;

DROP INDEX IF EXISTS uq_buses_route_label_active;
CREATE UNIQUE INDEX uq_buses_route_label_active
    ON buses (route_id, normalized_label)
    WHERE deleted_at IS NULL;
