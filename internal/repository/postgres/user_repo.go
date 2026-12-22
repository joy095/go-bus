package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type UserRepo struct {
	pool *pgxpool.Pool
}

func NewUserRepo(pool *pgxpool.Pool) *UserRepo {
	return &UserRepo{pool: pool}
}

func (r *UserRepo) UpsertOAuthUser(ctx context.Context, provider user.OAuthProvider, subject string) (user.User, error) {
	var u user.User
	err := r.pool.QueryRow(ctx, `
		INSERT INTO users (oauth_provider, oauth_subject)
		VALUES ($1, $2)
		ON CONFLICT (oauth_provider, oauth_subject) WHERE deleted_at IS NULL
		DO UPDATE SET oauth_subject = EXCLUDED.oauth_subject
		RETURNING id, oauth_provider, oauth_subject, role, created_at, deleted_at
	`, string(provider), subject).Scan(
		&u.ID, &u.OAuthProvider, &u.OAuthSubject, &u.Role, &u.CreatedAt, &u.DeletedAt,
	)
	if err != nil {
		return user.User{}, fmt.Errorf("upsert oauth user: %w", mapPGError(err))
	}
	return u, nil
}

func (r *UserRepo) GetByID(ctx context.Context, id uuid.UUID) (user.User, error) {
	var u user.User
	err := r.pool.QueryRow(ctx, `
		SELECT id, oauth_provider, oauth_subject, role, created_at, deleted_at
		FROM users
		WHERE id = $1 AND deleted_at IS NULL
	`, id).Scan(&u.ID, &u.OAuthProvider, &u.OAuthSubject, &u.Role, &u.CreatedAt, &u.DeletedAt)
	if err != nil {
		return user.User{}, mapPGError(err)
	}
	return u, nil
}

func (r *UserRepo) SoftDeleteUser(ctx context.Context, userID uuid.UUID) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `DELETE FROM refresh_tokens WHERE subject_type = 'user' AND subject_id = $1`, userID); err != nil {
		return mapPGError(err)
	}
	// Anonymize oauth_subject upon soft delete so the user can re-register cleanly and PII is erased.
	if _, err := tx.Exec(ctx, `
		UPDATE users
		SET deleted_at = NOW(), oauth_subject = 'deleted:' || id::text
		WHERE id = $1 AND deleted_at IS NULL
	`, userID); err != nil {
		return mapPGError(err)
	}
	return tx.Commit(ctx)
}

func (r *UserRepo) StoreRefreshToken(ctx context.Context, rt user.RefreshToken) (user.RefreshToken, error) {
	err := r.pool.QueryRow(ctx, `
		INSERT INTO refresh_tokens (token_hash, family_id, subject_type, subject_id, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, created_at
	`, rt.TokenHash, rt.FamilyID, rt.SubjectType, rt.SubjectID, rt.ExpiresAt).Scan(&rt.ID, &rt.CreatedAt)
	if err != nil {
		return user.RefreshToken{}, mapPGError(err)
	}
	return rt, nil
}

// RotateRefreshToken atomically verifies and rotates a refresh token.
// If a previously revoked/replaced token is presented, the entire token family is revoked.
func (r *UserRepo) RotateRefreshToken(ctx context.Context, oldHash, newHash string, newExpiry time.Time) (user.RefreshToken, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return user.RefreshToken{}, err
	}
	defer tx.Rollback(ctx)

	var existing user.RefreshToken
	err = tx.QueryRow(ctx, `
		SELECT id, token_hash, family_id, subject_type, subject_id, expires_at, revoked_at, replaced_by_id, created_at
		FROM refresh_tokens
		WHERE token_hash = $1
		FOR UPDATE
	`, oldHash).Scan(
		&existing.ID, &existing.TokenHash, &existing.FamilyID, &existing.SubjectType,
		&existing.SubjectID, &existing.ExpiresAt, &existing.RevokedAt, &existing.ReplacedByID, &existing.CreatedAt,
	)
	if err != nil {
		return user.RefreshToken{}, mapPGError(err)
	}

	if existing.RevokedAt != nil || existing.ReplacedByID != nil {
		// Refresh token reuse detected -> revoke entire family.
		if _, err := tx.Exec(ctx, `
			UPDATE refresh_tokens SET revoked_at = NOW()
			WHERE family_id = $1 AND revoked_at IS NULL
		`, existing.FamilyID); err != nil {
			return user.RefreshToken{}, mapPGError(err)
		}
		if err := tx.Commit(ctx); err != nil {
			return user.RefreshToken{}, err
		}
		return user.RefreshToken{}, domain.ErrTokenReuse
	}

	if time.Now().UTC().After(existing.ExpiresAt) {
		return user.RefreshToken{}, domain.ErrUnauthorized
	}

	var next user.RefreshToken
	err = tx.QueryRow(ctx, `
		INSERT INTO refresh_tokens (token_hash, family_id, subject_type, subject_id, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, token_hash, family_id, subject_type, subject_id, expires_at, created_at
	`, newHash, existing.FamilyID, existing.SubjectType, existing.SubjectID, newExpiry).Scan(
		&next.ID, &next.TokenHash, &next.FamilyID, &next.SubjectType,
		&next.SubjectID, &next.ExpiresAt, &next.CreatedAt,
	)
	if err != nil {
		return user.RefreshToken{}, mapPGError(err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = NOW(), replaced_by_id = $2
		WHERE id = $1
	`, existing.ID, next.ID); err != nil {
		return user.RefreshToken{}, mapPGError(err)
	}

	if err := tx.Commit(ctx); err != nil {
		return user.RefreshToken{}, err
	}
	return next, nil
}

func (r *UserRepo) RevokeAllRefreshTokens(ctx context.Context, subjectType string, subjectID uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = NOW()
		WHERE subject_type = $1 AND subject_id = $2 AND revoked_at IS NULL
	`, subjectType, subjectID)
	return mapPGError(err)
}