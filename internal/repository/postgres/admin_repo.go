package postgres

import (
	"context"
	"errors"
	"encoding/json"
	"fmt"
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/domain/vote"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AdminRepo struct {
	pool *pgxpool.Pool
}

func NewAdminRepo(pool *pgxpool.Pool) *AdminRepo {
	return &AdminRepo{pool: pool}
}

func (r *AdminRepo) IsBanned(ctx context.Context, targetType string, targetID uuid.UUID) (bool, error) {
	var banned bool
	if targetType == "user" {
		// auth_users.banned/banned_until decide for email accounts. Accounts
		// without a row (old OAuth users) fall through to the bans table.
		err := r.pool.QueryRow(ctx, `
			SELECT banned = 1 AND (banned_until = 0 OR banned_until > EXTRACT(EPOCH FROM NOW()))
			FROM auth_users WHERE user_id = $1
		`, targetID).Scan(&banned)
		if !errors.Is(err, pgx.ErrNoRows) {
			return banned, mapPGError(err)
		}
	}
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM bans
			WHERE target_type = $1
			  AND target_id = $2
			  AND revoked_at IS NULL
			  AND (expires_at IS NULL OR expires_at > NOW())
		)
	`, targetType, targetID).Scan(&banned)
	return banned, mapPGError(err)
}

func (r *AdminRepo) CreateBan(ctx context.Context, b user.Ban, audit *user.AuditLog) (user.Ban, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return user.Ban{}, err
	}
	defer tx.Rollback(ctx)

	err = tx.QueryRow(ctx, `
		INSERT INTO bans (target_type, target_id, reason, banned_by_user_id, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, created_at
	`, b.TargetType, b.TargetID, b.Reason, b.BannedByUserID, b.ExpiresAt).Scan(&b.ID, &b.CreatedAt)
	if err != nil {
		return user.Ban{}, mapPGError(err)
	}

	if b.TargetType == "user" {
		var until int64 // 0 = permanent
		if b.ExpiresAt != nil {
			until = b.ExpiresAt.Unix()
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET banned = 1, banned_until = $2, updated_at = NOW()
			WHERE user_id = $1`, b.TargetID, until); err != nil {
			return user.Ban{}, mapPGError(err)
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = NOW()
		WHERE subject_type = $1 AND subject_id = $2 AND revoked_at IS NULL
	`, b.TargetType, b.TargetID); err != nil {
		return user.Ban{}, mapPGError(err)
	}

	if audit != nil {
		if err := insertAuditTx(ctx, tx, *audit); err != nil {
			return user.Ban{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return user.Ban{}, err
	}
	return b, nil
}

func (r *AdminRepo) RevokeBan(ctx context.Context, targetType string, targetID uuid.UUID, audit user.AuditLog) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		UPDATE bans SET revoked_at = NOW()
		WHERE target_type = $1 AND target_id = $2 AND revoked_at IS NULL
	`, targetType, targetID); err != nil {
		return mapPGError(err)
	}
	if targetType == "user" {
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET banned = 0, banned_until = 0, updated_at = NOW()
			WHERE user_id = $1`, targetID); err != nil {
			return mapPGError(err)
		}
	}
	if err := insertAuditTx(ctx, tx, audit); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *AdminRepo) SetCatalogStatus(
	ctx context.Context,
	targetType vote.TargetType,
	targetID uuid.UUID,
	status domain.Status,
	approverID uuid.UUID,
	audit user.AuditLog,
) error {
	table, err := targetTable(targetType)
	if err != nil {
		return err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var tagRows int64
	if targetType == vote.TargetRoute && status == domain.StatusActive {
		tag, err := tx.Exec(ctx, `
			UPDATE routes SET status = $2, approved_by_user_id = $3, updated_at = NOW()
			WHERE id = $1 AND deleted_at IS NULL
		`, targetID, string(status), approverID)
		if err != nil {
			return mapPGError(err)
		}
		tagRows = tag.RowsAffected()
	} else {
		tag, err := tx.Exec(ctx, fmt.Sprintf(`
			UPDATE %s SET status = $2, updated_at = NOW()
			WHERE id = $1 AND deleted_at IS NULL
		`, table), targetID, string(status))
		if err != nil {
			return mapPGError(err)
		}
		tagRows = tag.RowsAffected()
	}
	if tagRows == 0 {
		return domain.ErrNotFound
	}
	if err := insertAuditTx(ctx, tx, audit); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *AdminRepo) SoftDeleteCatalogItem(
	ctx context.Context,
	targetType vote.TargetType,
	targetID uuid.UUID,
	audit user.AuditLog,
) error {
	table, err := targetTable(targetType)
	if err != nil {
		return err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, fmt.Sprintf(`
		UPDATE %s SET deleted_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, table), targetID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	if err := insertAuditTx(ctx, tx, audit); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *AdminRepo) SetBusQuarantine(ctx context.Context, busID uuid.UUID, quarantined bool, reason string, audit user.AuditLog) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		UPDATE buses
		SET quarantined = $2, quarantine_reason = $3, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, busID, quarantined, reason)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	if err := insertAuditTx(ctx, tx, audit); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *AdminRepo) CreateFlag(ctx context.Context, f user.Flag) (user.Flag, error) {
	err := r.pool.QueryRow(ctx, `
		INSERT INTO flags (reporter_device_id, target_type, target_id, reason, details)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, status, created_at
	`, f.ReporterDeviceID, f.TargetType, f.TargetID, f.Reason, f.Details).Scan(
		&f.ID, &f.Status, &f.CreatedAt,
	)
	return f, mapPGError(err)
}

func (r *AdminRepo) ListFlags(ctx context.Context, status string, limit int) ([]user.Flag, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, reporter_device_id, target_type, target_id, reason, details,
		       status, resolved_by_user_id, created_at, resolved_at
		FROM flags
		WHERE status = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, status, limit)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []user.Flag
	for rows.Next() {
		var f user.Flag
		if err := rows.Scan(
			&f.ID, &f.ReporterDeviceID, &f.TargetType, &f.TargetID,
			&f.Reason, &f.Details, &f.Status, &f.ResolvedByUserID,
			&f.CreatedAt, &f.ResolvedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (r *AdminRepo) ResolveFlag(ctx context.Context, flagID uuid.UUID, status string, actorID uuid.UUID, audit user.AuditLog) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		UPDATE flags
		SET status = $2, resolved_by_user_id = $3, resolved_at = NOW()
		WHERE id = $1
	`, flagID, status, actorID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	if err := insertAuditTx(ctx, tx, audit); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *AdminRepo) GetRejectedReportStats(ctx context.Context, since time.Time) ([]location.RejectedReportStat, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT rejection_reason, COUNT(*)
		FROM location_reports
		WHERE valid = FALSE AND received_at >= $1
		GROUP BY rejection_reason
		ORDER BY COUNT(*) DESC
	`, since)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []location.RejectedReportStat
	for rows.Next() {
		var s location.RejectedReportStat
		if err := rows.Scan(&s.Reason, &s.Count); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *AdminRepo) ListAuditLogs(ctx context.Context, limit int) ([]user.AuditLog, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, actor_user_id, action, target_type, target_id, metadata, created_at
		FROM audit_log
		ORDER BY created_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()

	var out []user.AuditLog
	for rows.Next() {
		var l user.AuditLog
		var raw []byte
		if err := rows.Scan(&l.ID, &l.ActorUserID, &l.Action, &l.TargetType, &l.TargetID, &raw, &l.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &l.Metadata)
		out = append(out, l)
	}
	return out, rows.Err()
}

func insertAuditTx(ctx context.Context, tx pgx.Tx, a user.AuditLog) error {
	meta := a.Metadata
	if meta == nil {
		meta = map[string]any{}
	}
	b, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_log (actor_user_id, action, target_type, target_id, metadata)
		VALUES ($1, $2, $3, $4, $5)
	`, a.ActorUserID, a.Action, a.TargetType, a.TargetID, b)
	return mapPGError(err)
}