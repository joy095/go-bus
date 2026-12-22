package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type RouteProjection struct {
	WithinCorridor bool
	RouteFraction  float64
	RouteLengthM   float64
	NearStop       bool
}

type LocationRepo struct {
	pool *pgxpool.Pool
}

func NewLocationRepo(pool *pgxpool.Pool) *LocationRepo {
	return &LocationRepo{pool: pool}
}

// ProjectOntoRoute checks PostGIS ST_DWithin (geography, meters), computes route fraction via
// ST_LineLocatePoint, and checks if the point is within 40 m of an active route stop (for dwell allowance).
func (r *LocationRepo) ProjectOntoRoute(
	ctx context.Context,
	routeID uuid.UUID,
	lat, lng, maxDistM float64,
) (RouteProjection, error) {
	var p RouteProjection
	err := r.pool.QueryRow(ctx, `
		SELECT
			ST_DWithin(rp.path, ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography, $4),
			ST_LineLocatePoint(rp.path::geometry, ST_SetSRID(ST_MakePoint($2, $3), 4326)),
			rp.length_m,
			EXISTS(
				SELECT 1 FROM stops s
				WHERE s.route_id = rp.route_id
				  AND s.deleted_at IS NULL
				  AND s.status = 'active'
				  AND ST_DWithin(s.location, ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography, 40.0)
			)
		FROM route_paths rp
		WHERE rp.route_id = $1
	`, routeID, lng, lat, maxDistM).Scan(
		&p.WithinCorridor, &p.RouteFraction, &p.RouteLengthM, &p.NearStop,
	)
	return p, mapPGError(err)
}

func (r *LocationRepo) InsertReport(ctx context.Context, rep location.Report) (location.Report, error) {
	err := r.pool.QueryRow(ctx, `
		INSERT INTO location_reports (
			bus_id, device_id, location, accuracy_m, implied_speed_mps,
			route_fraction, client_timestamp, received_at, ip_hash,
			valid, rejection_reason, is_outlier
		)
		VALUES (
			$1, $2, ST_SetSRID(ST_MakePoint($3, $4), 4326)::geography, $5, $6,
			$7, $8, $9, $10, $11, $12, $13
		)
		RETURNING id
	`, rep.BusID, rep.DeviceID, rep.Lng, rep.Lat, rep.AccuracyM, rep.ImpliedSpeedMPS,
		rep.RouteFraction, rep.ClientTimestamp, rep.ReceivedAt, rep.IPHash,
		rep.Valid, string(rep.RejectionReason), rep.IsOutlier,
	).Scan(&rep.ID)
	return rep, mapPGError(err)
}

func (r *LocationRepo) MarkOutliers(ctx context.Context, ids []uuid.UUID, since time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE location_reports
		SET is_outlier = TRUE
		WHERE id = ANY($1) AND received_at >= $2
	`, ids, since)
	return mapPGError(err)
}

func (r *LocationRepo) GetRecentValidByDeviceOnBus(
	ctx context.Context,
	deviceID, busID uuid.UUID,
	since time.Time,
	limit int,
) ([]location.Report, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, bus_id, device_id,
		       ST_Y(location::geometry), ST_X(location::geometry),
		       accuracy_m, implied_speed_mps, route_fraction,
		       client_timestamp, received_at, ip_hash, valid, rejection_reason, is_outlier
		FROM location_reports
		WHERE device_id = $1 AND bus_id = $2 AND valid = TRUE AND received_at >= $3
		ORDER BY received_at DESC
		LIMIT $4
	`, deviceID, busID, since, limit)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []location.Report
	for rows.Next() {
		var rep location.Report
		var reason string
		if err := rows.Scan(
			&rep.ID, &rep.BusID, &rep.DeviceID, &rep.Lat, &rep.Lng,
			&rep.AccuracyM, &rep.ImpliedSpeedMPS, &rep.RouteFraction,
			&rep.ClientTimestamp, &rep.ReceivedAt, &rep.IPHash,
			&rep.Valid, &reason, &rep.IsOutlier,
		); err != nil {
			return nil, err
		}
		rep.RejectionReason = location.RejectionReason(reason)
		out = append(out, rep)
	}
	return out, rows.Err()
}

// GetWindowValidReports returns the latest valid report per distinct device on busID within since.
func (r *LocationRepo) GetWindowValidReports(
	ctx context.Context,
	busID uuid.UUID,
	since time.Time,
) ([]location.WindowReport, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT DISTINCT ON (lr.device_id)
			lr.id, lr.bus_id, lr.device_id,
			ST_Y(lr.location::geometry), ST_X(lr.location::geometry),
			lr.accuracy_m, lr.implied_speed_mps, lr.route_fraction,
			lr.client_timestamp, lr.received_at, lr.ip_hash,
			dt.trust_score, dt.tier
		FROM location_reports lr
		JOIN device_trust dt ON dt.device_id = lr.device_id
		WHERE lr.bus_id = $1
		  AND lr.valid = TRUE
		  AND lr.received_at >= $2
		  AND NOT EXISTS (
		      SELECT 1 FROM bans b
		      WHERE b.target_type = 'device'
		        AND b.target_id = lr.device_id
		        AND b.revoked_at IS NULL
		        AND (b.expires_at IS NULL OR b.expires_at > NOW())
		  )
		ORDER BY lr.device_id, lr.received_at DESC
	`, busID, since)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []location.WindowReport
	for rows.Next() {
		var wr location.WindowReport
		var tier string
		if err := rows.Scan(
			&wr.ID, &wr.BusID, &wr.DeviceID, &wr.Lat, &wr.Lng,
			&wr.AccuracyM, &wr.ImpliedSpeedMPS, &wr.RouteFraction,
			&wr.ClientTimestamp, &wr.ReceivedAt, &wr.IPHash,
			&wr.TrustScore, &tier,
		); err != nil {
			return nil, err
		}
		wr.Valid = true
		wr.DeviceTier = device.Tier(tier)
		out = append(out, wr)
	}
	return out, rows.Err()
}

func (r *LocationRepo) CountDistinctDevicesOnBusForIP(
	ctx context.Context,
	busID uuid.UUID,
	ipHash string,
	excludeDeviceID uuid.UUID,
	since time.Time,
) (int, error) {
	var cnt int
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT device_id)
		FROM location_reports
		WHERE bus_id = $1
		  AND ip_hash = $2
		  AND device_id <> $3
		  AND received_at >= $4
	`, busID, ipHash, excludeDeviceID, since).Scan(&cnt)
	return cnt, mapPGError(err)
}

func (r *LocationRepo) EnsurePartitions(ctx context.Context, daysAhead int) error {
	for i := 0; i <= daysAhead; i++ {
		day := time.Now().UTC().AddDate(0, 0, i).Format("2006-01-02")
		if _, err := r.pool.Exec(ctx, `SELECT ensure_location_reports_partition($1::date)`, day); err != nil {
			return fmt.Errorf("ensure partition %s: %w", day, err)
		}
	}
	return nil
}

func (r *LocationRepo) PurgePartitionsOlderThan(ctx context.Context, retentionDays int) (int, error) {
	cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays).Format("2006_01_02")
	rows, err := r.pool.Query(ctx, `
		SELECT c.relname
		FROM pg_inherits i
		JOIN pg_class c ON c.oid = i.inhrelid
		JOIN pg_class p ON p.oid = i.inhparent
		WHERE p.relname = 'location_reports'
		  AND c.relname ~ '^location_reports_[0-9]{4}_[0-9]{2}_[0-9]{2}$'
	`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var toDrop []string
	prefix := "location_reports_"
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return 0, err
		}
		if len(name) == len(prefix)+10 && name[len(prefix):] < cutoff {
			toDrop = append(toDrop, name)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	dropped := 0
	for _, name := range toDrop {
		// Table name is strictly validated by regex above (^location_reports_YYYY_MM_DD$).
		if _, err := r.pool.Exec(ctx, fmt.Sprintf(`DROP TABLE IF EXISTS %s`, name)); err != nil {
			return dropped, fmt.Errorf("drop partition %s: %w", name, err)
		}
		dropped++
	}
	return dropped, nil
}