package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/bus"
	"github.com/bus-tracker/api/internal/domain/route"
	"github.com/bus-tracker/api/internal/domain/stop"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type CatalogRepo struct {
	pool *pgxpool.Pool
}

func NewCatalogRepo(pool *pgxpool.Pool) *CatalogRepo {
	return &CatalogRepo{pool: pool}
}

func coordsToLineStringWKT(coords []route.Coord) string {
	parts := make([]string, len(coords))
	for i, c := range coords {
		parts[i] = fmt.Sprintf("%.7f %.7f", c.Lng, c.Lat)
	}
	return "LINESTRING(" + strings.Join(parts, ",") + ")"
}

func (r *CatalogRepo) HasDuplicateRouteNearby(ctx context.Context, normalizedName string, start, end route.Coord, radiusM float64) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM routes rt
			JOIN route_paths rp ON rp.route_id = rt.id
			WHERE rt.deleted_at IS NULL
			  AND rt.status IN ('pending', 'active')
			  AND rt.normalized_name = $1
			  AND ST_DWithin(ST_StartPoint(rp.path::geometry)::geography, ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography, $6)
			  AND ST_DWithin(ST_EndPoint(rp.path::geometry)::geography, ST_SetSRID(ST_MakePoint($4, $5), 4326)::geography, $6)
		)
	`, normalizedName, start.Lng, start.Lat, end.Lng, end.Lat, radiusM).Scan(&exists)
	return exists, mapPGError(err)
}

func (r *CatalogRepo) CreateRoute(ctx context.Context, rt route.Route) (route.Route, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return route.Route{}, err
	}
	defer tx.Rollback(ctx)

	wkt := coordsToLineStringWKT(rt.Path)
	err = tx.QueryRow(ctx, `
		INSERT INTO routes (code, name, normalized_name, status, created_by_user_id)
		VALUES ($1, $2, $3, 'pending', $4)
		RETURNING id, status, created_at, updated_at
	`, rt.Code, rt.Name, rt.NormalizedName, rt.CreatedByUserID).Scan(
		&rt.ID, &rt.Status, &rt.CreatedAt, &rt.UpdatedAt,
	)
	if err != nil {
		return route.Route{}, mapPGError(err)
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO route_paths (route_id, path, length_m)
		VALUES ($1, ST_GeogFromText($2), ST_Length(ST_GeogFromText($2)))
		RETURNING length_m
	`, rt.ID, wkt).Scan(&rt.LengthM)
	if err != nil {
		return route.Route{}, mapPGError(err)
	}

	if err := tx.Commit(ctx); err != nil {
		return route.Route{}, err
	}
	return rt, nil
}

func (r *CatalogRepo) GetRouteByID(ctx context.Context, id uuid.UUID, activeStopsOnly bool) (route.Route, error) {
	var rt route.Route
	var geoJSON string
	err := r.pool.QueryRow(ctx, `
		SELECT rt.id, rt.code, rt.name, rt.normalized_name, rt.status,
		       rt.created_by_user_id, rt.approved_by_user_id, rt.created_at, rt.updated_at,
		       rp.length_m, ST_AsGeoJSON(rp.path::geometry)
		FROM routes rt
		JOIN route_paths rp ON rp.route_id = rt.id
		WHERE rt.id = $1 AND rt.deleted_at IS NULL
	`, id).Scan(
		&rt.ID, &rt.Code, &rt.Name, &rt.NormalizedName, &rt.Status,
		&rt.CreatedByUserID, &rt.ApprovedByUserID, &rt.CreatedAt, &rt.UpdatedAt,
		&rt.LengthM, &geoJSON,
	)
	if err != nil {
		return route.Route{}, mapPGError(err)
	}

	var parsed struct {
		Coordinates [][]float64 `json:"coordinates"`
	}
	if err := json.Unmarshal([]byte(geoJSON), &parsed); err != nil {
		return route.Route{}, fmt.Errorf("parse route geojson: %w", err)
	}
	rt.Path = make([]route.Coord, 0, len(parsed.Coordinates))
	for _, pt := range parsed.Coordinates {
		if len(pt) >= 2 {
			rt.Path = append(rt.Path, route.Coord{Lng: pt[0], Lat: pt[1]})
		}
	}

	stops, err := r.ListStopsByRoute(ctx, id, activeStopsOnly)
	if err != nil {
		return route.Route{}, err
	}
	rt.Stops = stops
	return rt, nil
}

func (r *CatalogRepo) ListRoutes(ctx context.Context, status domain.Status, limit, offset int) ([]route.Route, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT rt.id, rt.code, rt.name, rt.normalized_name, rt.status,
		       rt.created_by_user_id, rt.approved_by_user_id, rt.created_at, rt.updated_at,
		       rp.length_m
		FROM routes rt
		JOIN route_paths rp ON rp.route_id = rt.id
		WHERE rt.deleted_at IS NULL AND rt.status = $1
		ORDER BY rt.code ASC, rt.created_at DESC
		LIMIT $2 OFFSET $3
	`, string(status), limit, offset)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []route.Route
	for rows.Next() {
		var rt route.Route
		if err := rows.Scan(
			&rt.ID, &rt.Code, &rt.Name, &rt.NormalizedName, &rt.Status,
			&rt.CreatedByUserID, &rt.ApprovedByUserID, &rt.CreatedAt, &rt.UpdatedAt, &rt.LengthM,
		); err != nil {
			return nil, err
		}
		out = append(out, rt)
	}
	return out, rows.Err()
}

// 1) internal/repository/postgres/catalog_repo.go
// - In UpdateRoute: wrap in a transaction and update route_paths when len(rt.Path) >= 2.
// - Add ListStopsByRouteStatus(ctx, routeID, status) and GetBusesByIDs(ctx, ids):

func (r *CatalogRepo) UpdateRoute(ctx context.Context, rt route.Route) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		UPDATE routes
		SET code = $2, name = $3, normalized_name = $4, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, rt.ID, rt.Code, rt.Name, rt.NormalizedName); err != nil {
		return mapPGError(err)
	}

	if len(rt.Path) >= 2 {
		wkt := coordsToLineStringWKT(rt.Path)
		if _, err := tx.Exec(ctx, `
			UPDATE route_paths
			SET path = ST_GeogFromText($2), length_m = ST_Length(ST_GeogFromText($2))
			WHERE route_id = $1
		`, rt.ID, wkt); err != nil {
			return mapPGError(err)
		}
	}
	return tx.Commit(ctx)
}

func (r *CatalogRepo) ListStopsByRouteStatus(ctx context.Context, routeID uuid.UUID, status domain.Status) ([]stop.Stop, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, route_id, name, normalized_name,
		       ST_Y(location::geometry), ST_X(location::geometry),
		       sequence_order, status, created_by_user_id, created_at, updated_at
		FROM stops
		WHERE route_id = $1 AND deleted_at IS NULL AND status = $2
		ORDER BY sequence_order ASC, created_at DESC
	`, routeID, string(status))
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []stop.Stop
	for rows.Next() {
		var s stop.Stop
		if err := rows.Scan(
			&s.ID, &s.RouteID, &s.Name, &s.NormalizedName,
			&s.Lat, &s.Lng, &s.SequenceOrder, &s.Status,
			&s.CreatedByUserID, &s.CreatedAt, &s.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *CatalogRepo) GetBusesByIDs(ctx context.Context, ids []uuid.UUID) ([]bus.Bus, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, route_id, label, normalized_label, status, quarantined,
		       quarantine_reason, created_by_user_id, created_at, updated_at
		FROM buses
		WHERE id = ANY($1) AND deleted_at IS NULL AND status = 'active'
	`, ids)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []bus.Bus
	for rows.Next() {
		var b bus.Bus
		if err := rows.Scan(
			&b.ID, &b.RouteID, &b.Label, &b.NormalizedLabel, &b.Status,
			&b.Quarantined, &b.QuarantineReason, &b.CreatedByUserID, &b.CreatedAt, &b.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *CatalogRepo) IsPointNearRoute(ctx context.Context, routeID uuid.UUID, lat, lng, radiusM float64) (bool, error) {
	var near bool
	err := r.pool.QueryRow(ctx, `
		SELECT ST_DWithin(rp.path, ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography, $4)
		FROM route_paths rp
		WHERE rp.route_id = $1
	`, routeID, lng, lat, radiusM).Scan(&near)
	return near, mapPGError(err)
}

func (r *CatalogRepo) HasDuplicateStopNearby(ctx context.Context, routeID uuid.UUID, normalizedName string, lat, lng, radiusM float64) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM stops
			WHERE route_id = $1
			  AND deleted_at IS NULL
			  AND status IN ('pending', 'active')
			  AND normalized_name = $2
			  AND ST_DWithin(location, ST_SetSRID(ST_MakePoint($3, $4), 4326)::geography, $5)
		)
	`, routeID, normalizedName, lng, lat, radiusM).Scan(&exists)
	return exists, mapPGError(err)
}

func (r *CatalogRepo) CreateStop(ctx context.Context, s stop.Stop) (stop.Stop, error) {
	err := r.pool.QueryRow(ctx, `
		INSERT INTO stops (route_id, name, normalized_name, location, sequence_order, status, created_by_user_id)
		VALUES ($1, $2, $3, ST_SetSRID(ST_MakePoint($4, $5), 4326)::geography, $6, 'pending', $7)
		RETURNING id, status, created_at, updated_at
	`, s.RouteID, s.Name, s.NormalizedName, s.Lng, s.Lat, s.SequenceOrder, s.CreatedByUserID).Scan(
		&s.ID, &s.Status, &s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		return stop.Stop{}, mapPGError(err)
	}
	return s, nil
}

func (r *CatalogRepo) GetStopByID(ctx context.Context, id uuid.UUID) (stop.Stop, error) {
	var s stop.Stop
	err := r.pool.QueryRow(ctx, `
		SELECT id, route_id, name, normalized_name,
		       ST_Y(location::geometry), ST_X(location::geometry),
		       sequence_order, status, created_by_user_id, created_at, updated_at
		FROM stops
		WHERE id = $1 AND deleted_at IS NULL
	`, id).Scan(
		&s.ID, &s.RouteID, &s.Name, &s.NormalizedName,
		&s.Lat, &s.Lng, &s.SequenceOrder, &s.Status,
		&s.CreatedByUserID, &s.CreatedAt, &s.UpdatedAt,
	)
	return s, mapPGError(err)
}

func (r *CatalogRepo) ListStopsByRoute(ctx context.Context, routeID uuid.UUID, activeOnly bool) ([]stop.Stop, error) {
	query := `
		SELECT id, route_id, name, normalized_name,
		       ST_Y(location::geometry), ST_X(location::geometry),
		       sequence_order, status, created_by_user_id, created_at, updated_at
		FROM stops
		WHERE route_id = $1 AND deleted_at IS NULL
	`
	if activeOnly {
		query += ` AND status = 'active'`
	}
	query += ` ORDER BY sequence_order ASC`

	rows, err := r.pool.Query(ctx, query, routeID)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []stop.Stop
	for rows.Next() {
		var s stop.Stop
		if err := rows.Scan(
			&s.ID, &s.RouteID, &s.Name, &s.NormalizedName,
			&s.Lat, &s.Lng, &s.SequenceOrder, &s.Status,
			&s.CreatedByUserID, &s.CreatedAt, &s.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *CatalogRepo) UpdateStop(ctx context.Context, s stop.Stop) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE stops
		SET name = $2, normalized_name = $3, sequence_order = $4,
		    location = ST_SetSRID(ST_MakePoint($5, $6), 4326)::geography,
		    updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, s.ID, s.Name, s.NormalizedName, s.SequenceOrder, s.Lng, s.Lat)
	return mapPGError(err)
}

func (r *CatalogRepo) CreateBus(ctx context.Context, b bus.Bus) (bus.Bus, error) {
	err := r.pool.QueryRow(ctx, `
		INSERT INTO buses (route_id, label, normalized_label, status, created_by_user_id)
		VALUES ($1, $2, $3, 'pending', $4)
		RETURNING id, status, quarantined, quarantine_reason, created_at, updated_at
	`, b.RouteID, b.Label, b.NormalizedLabel, b.CreatedByUserID).Scan(
		&b.ID, &b.Status, &b.Quarantined, &b.QuarantineReason, &b.CreatedAt, &b.UpdatedAt,
	)
	return b, mapPGError(err)
}

func (r *CatalogRepo) GetBusByID(ctx context.Context, id uuid.UUID) (bus.Bus, error) {
	var b bus.Bus
	err := r.pool.QueryRow(ctx, `
		SELECT id, route_id, label, normalized_label, status, quarantined,
		       quarantine_reason, created_by_user_id, created_at, updated_at
		FROM buses
		WHERE id = $1 AND deleted_at IS NULL
	`, id).Scan(
		&b.ID, &b.RouteID, &b.Label, &b.NormalizedLabel, &b.Status,
		&b.Quarantined, &b.QuarantineReason, &b.CreatedByUserID, &b.CreatedAt, &b.UpdatedAt,
	)
	return b, mapPGError(err)
}

func (r *CatalogRepo) ListBusesByRoute(ctx context.Context, routeID uuid.UUID, status domain.Status) ([]bus.Bus, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, route_id, label, normalized_label, status, quarantined,
		       quarantine_reason, created_by_user_id, created_at, updated_at
		FROM buses
		WHERE route_id = $1 AND deleted_at IS NULL AND status = $2
		ORDER BY label ASC
	`, routeID, string(status))
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []bus.Bus
	for rows.Next() {
		var b bus.Bus
		if err := rows.Scan(
			&b.ID, &b.RouteID, &b.Label, &b.NormalizedLabel, &b.Status,
			&b.Quarantined, &b.QuarantineReason, &b.CreatedByUserID, &b.CreatedAt, &b.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *CatalogRepo) UpdateBus(ctx context.Context, b bus.Bus) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE buses
		SET label = $2, normalized_label = $3, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, b.ID, b.Label, b.NormalizedLabel)
	return mapPGError(err)
}