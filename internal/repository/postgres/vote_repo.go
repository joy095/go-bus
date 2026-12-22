package postgres

import (
	"context"
	"fmt"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/vote"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type VoteRepo struct {
	pool *pgxpool.Pool
}

func NewVoteRepo(pool *pgxpool.Pool) *VoteRepo {
	return &VoteRepo{pool: pool}
}

// CastAndMaybeActivate writes a vote in a transaction, locks the target row,
// tallies trusted confirmations, and promotes pending items to active when the quorum is reached.
func (r *VoteRepo) CastAndMaybeActivate(
	ctx context.Context,
	v vote.Vote,
	requiredTrustedVoters int,
) (vote.Tally, bool, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return vote.Tally{}, false, err
	}
	defer tx.Rollback(ctx)

	table, err := targetTable(v.TargetType)
	if err != nil {
		return vote.Tally{}, false, err
	}

	// Lock target row to prevent race conditions during quorum promotion.
	var currentStatus string
	err = tx.QueryRow(ctx, fmt.Sprintf(`
		SELECT status FROM %s WHERE id = $1 AND deleted_at IS NULL FOR UPDATE
	`, table), v.TargetID).Scan(&currentStatus)
	if err != nil {
		return vote.Tally{}, false, mapPGError(err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO votes (device_id, target_type, target_id, vote, weight, device_tier)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, v.DeviceID, string(v.TargetType), v.TargetID, string(v.Choice), v.Weight, string(v.DeviceTier))
	if err != nil {
		return vote.Tally{}, false, mapPGError(err)
	}

	var tally vote.Tally
	err = tx.QueryRow(ctx, `
		SELECT
			COUNT(DISTINCT CASE WHEN vote = 'confirm' AND device_tier = 'trusted' THEN device_id END),
			COALESCE(SUM(CASE WHEN vote = 'confirm' THEN weight ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN vote = 'reject' THEN weight ELSE 0 END), 0)
		FROM votes
		WHERE target_type = $1 AND target_id = $2
	`, string(v.TargetType), v.TargetID).Scan(
		&tally.TrustedConfirmCount, &tally.ConfirmWeight, &tally.RejectWeight,
	)
	if err != nil {
		return vote.Tally{}, false, mapPGError(err)
	}

	activated := false
	netScore := tally.ConfirmWeight - tally.RejectWeight
	if currentStatus == string(domain.StatusPending) &&
		tally.TrustedConfirmCount >= requiredTrustedVoters &&
		netScore >= float64(requiredTrustedVoters)*0.8 {
		if _, err := tx.Exec(ctx, fmt.Sprintf(`
			UPDATE %s SET status = 'active', updated_at = NOW() WHERE id = $1
		`, table), v.TargetID); err != nil {
			return vote.Tally{}, false, mapPGError(err)
		}
		activated = true
	}

	if err := tx.Commit(ctx); err != nil {
		return vote.Tally{}, false, err
	}
	return tally, activated, nil
}

func targetTable(t vote.TargetType) (string, error) {
	switch t {
	case vote.TargetRoute:
		return "routes", nil
	case vote.TargetStop:
		return "stops", nil
	case vote.TargetBus:
		return "buses", nil
	default:
		return "", fmt.Errorf("%w: invalid target type", domain.ErrValidation)
	}
}