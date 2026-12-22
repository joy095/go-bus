-- Scope unique indexes to active rows only so pending or rejected submissions
-- cannot squat on stop sequence numbers or bus labels.
DROP INDEX IF EXISTS uq_stops_route_seq_active;
CREATE UNIQUE INDEX uq_stops_route_seq_active
    ON stops (route_id, sequence_order)
    WHERE deleted_at IS NULL AND status = 'active';

DROP INDEX IF EXISTS uq_buses_route_label_active;
CREATE UNIQUE INDEX uq_buses_route_label_active
    ON buses (route_id, normalized_label)
    WHERE deleted_at IS NULL AND status = 'active';
