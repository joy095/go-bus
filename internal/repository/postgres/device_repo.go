package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type DeviceRepo struct {
	pool *pgxpool.Pool
}

func NewDeviceRepo(pool *pgxpool.Pool) *DeviceRepo {
	return &DeviceRepo{pool: pool}
}

func (r *DeviceRepo) CreateWithTrust(ctx context.Context, d device.Device) (device.Device, device.Trust, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return device.Device{}, device.Trust{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var outDev device.Device
	err = tx.QueryRow(ctx, `
		INSERT INTO devices (attestation_provider, attested_at)
		VALUES ($1, $2)
		RETURNING id, attestation_provider, attested_at, created_at, last_seen_at, deleted_at
	`, string(d.AttestationProvider), d.AttestedAt).Scan(
		&outDev.ID, &outDev.AttestationProvider, &outDev.AttestedAt,
		&outDev.CreatedAt, &outDev.LastSeenAt, &outDev.DeletedAt,
	)
	if err != nil {
		return device.Device{}, device.Trust{}, fmt.Errorf("insert device: %w", mapPGError(err))
	}

	var outTrust device.Trust
	err = tx.QueryRow(ctx, `
		INSERT INTO device_trust (device_id)
		VALUES ($1)
		RETURNING device_id, trust_score, tier, consensus_days, consensus_reports,
		          last_consensus_date, valid_reports, invalid_reports, outlier_reports,
		          daily_reward_date, daily_reward_acc, updated_at
	`, outDev.ID).Scan(
		&outTrust.DeviceID, &outTrust.TrustScore, &outTrust.Tier,
		&outTrust.ConsensusDays, &outTrust.ConsensusReports, &outTrust.LastConsensusDate,
		&outTrust.ValidReports, &outTrust.InvalidReports, &outTrust.OutlierReports,
		&outTrust.DailyRewardDate, &outTrust.DailyRewardAcc, &outTrust.UpdatedAt,
	)
	if err != nil {
		return device.Device{}, device.Trust{}, fmt.Errorf("insert device_trust: %w", mapPGError(err))
	}

	if err := tx.Commit(ctx); err != nil {
		return device.Device{}, device.Trust{}, fmt.Errorf("commit device tx: %w", err)
	}
	return outDev, outTrust, nil
}

func (r *DeviceRepo) GetByID(ctx context.Context, id uuid.UUID) (device.Device, error) {
	var d device.Device
	err := r.pool.QueryRow(ctx, `
		SELECT id, attestation_provider, attested_at, created_at, last_seen_at, deleted_at
		FROM devices
		WHERE id = $1 AND deleted_at IS NULL
	`, id).Scan(
		&d.ID, &d.AttestationProvider, &d.AttestedAt, &d.CreatedAt, &d.LastSeenAt, &d.DeletedAt,
	)
	if err != nil {
		return device.Device{}, mapPGError(err)
	}
	return d, nil
}

func (r *DeviceRepo) GetTrust(ctx context.Context, deviceID uuid.UUID) (device.Trust, error) {
	var t device.Trust
	err := r.pool.QueryRow(ctx, `
		SELECT device_id, trust_score, tier, consensus_days, consensus_reports,
		       last_consensus_date, valid_reports, invalid_reports, outlier_reports,
		       daily_reward_date, daily_reward_acc, updated_at
		FROM device_trust
		WHERE device_id = $1
	`, deviceID).Scan(
		&t.DeviceID, &t.TrustScore, &t.Tier,
		&t.ConsensusDays, &t.ConsensusReports, &t.LastConsensusDate,
		&t.ValidReports, &t.InvalidReports, &t.OutlierReports,
		&t.DailyRewardDate, &t.DailyRewardAcc, &t.UpdatedAt,
	)
	if err != nil {
		return device.Trust{}, mapPGError(err)
	}
	return t, nil
}

func (r *DeviceRepo) UpdateTrust(ctx context.Context, t device.Trust) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE device_trust
		SET trust_score = $2,
		    tier = $3,
		    consensus_days = $4,
		    consensus_reports = $5,
		    last_consensus_date = $6,
		    valid_reports = $7,
		    invalid_reports = $8,
		    outlier_reports = $9,
		    daily_reward_date = $10,
		    daily_reward_acc = $11,
		    updated_at = NOW()
		WHERE device_id = $1
	`, t.DeviceID, t.TrustScore, string(t.Tier), t.ConsensusDays, t.ConsensusReports,
		t.LastConsensusDate, t.ValidReports, t.InvalidReports, t.OutlierReports,
		t.DailyRewardDate, t.DailyRewardAcc)
	return mapPGError(err)
}

func (r *DeviceRepo) TouchLastSeen(ctx context.Context, id uuid.UUID, at time.Time) error {
	_, err := r.pool.Exec(ctx, `UPDATE devices SET last_seen_at = $2 WHERE id = $1`, id, at)
	return mapPGError(err)
}

func (r *DeviceRepo) HardDeleteDeviceData(ctx context.Context, deviceID uuid.UUID) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin delete device tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `DELETE FROM refresh_tokens WHERE subject_type = 'device' AND subject_id = $1`, deviceID); err != nil {
		return mapPGError(err)
	}
	// Cascades to device_trust, votes, location_reports; sets NULL on flags.
	if _, err := tx.Exec(ctx, `DELETE FROM devices WHERE id = $1`, deviceID); err != nil {
		return mapPGError(err)
	}
	return tx.Commit(ctx)
}

func (r *DeviceRepo) CountByTier(ctx context.Context) (map[device.Tier]int64, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT dt.tier, COUNT(*)
		FROM device_trust dt
		JOIN devices d ON d.id = dt.device_id
		WHERE d.deleted_at IS NULL
		GROUP BY dt.tier
	`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	res := map[device.Tier]int64{
		device.TierNew:         0,
		device.TierEstablished: 0,
		device.TierTrusted:     0,
	}
	for rows.Next() {
		var tier string
		var cnt int64
		if err := rows.Scan(&tier, &cnt); err != nil {
			return nil, err
		}
		res[device.Tier(tier)] = cnt
	}
	return res, rows.Err()
}