package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aarondl/authboss/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AuthUser is the Authboss view of a row in auth_users.
type AuthUser struct {
	UserID          uuid.UUID // users.id, the JWT subject
	Email           string
	Password        string
	Confirmed       bool
	ConfirmSelector string
	ConfirmVerifier string
	RecoverSelector string
	RecoverVerifier string
	RecoverExpiry   time.Time
	AttemptCount    int
	LastAttempt     time.Time
	LockedUntil     time.Time

	// Read-only here: Save never writes them, so Authboss cannot undo a ban.
	Banned      int
	BannedUntil int64 // Unix seconds, 0 = permanent

	SignupOTP string // never stored; carries the code into the sign-up email
}

// IsBanned reports whether the ban is active at now. An expired ban counts as
// not banned, so no cleanup job is needed.
func (u *AuthUser) IsBanned(now time.Time) bool {
	return u.Banned == 1 && (u.BannedUntil == 0 || u.BannedUntil > now.Unix())
}

func (u *AuthUser) GetPID() string               { return u.Email }
func (u *AuthUser) PutPID(v string)              { u.Email = v }
func (u *AuthUser) GetPassword() string          { return u.Password }
func (u *AuthUser) PutPassword(v string)         { u.Password = v }
func (u *AuthUser) GetEmail() string             { return u.Email }
func (u *AuthUser) PutEmail(v string)            { u.Email = v }
func (u *AuthUser) GetConfirmed() bool           { return u.Confirmed }
func (u *AuthUser) PutConfirmed(v bool)          { u.Confirmed = v }
func (u *AuthUser) GetConfirmSelector() string   { return u.ConfirmSelector }
func (u *AuthUser) PutConfirmSelector(v string)  { u.ConfirmSelector = v }
func (u *AuthUser) GetConfirmVerifier() string   { return u.ConfirmVerifier }
func (u *AuthUser) PutConfirmVerifier(v string)  { u.ConfirmVerifier = v }
func (u *AuthUser) GetRecoverSelector() string   { return u.RecoverSelector }
func (u *AuthUser) PutRecoverSelector(v string)  { u.RecoverSelector = v }
func (u *AuthUser) GetRecoverVerifier() string   { return u.RecoverVerifier }
func (u *AuthUser) PutRecoverVerifier(v string)  { u.RecoverVerifier = v }
func (u *AuthUser) GetRecoverExpiry() time.Time  { return u.RecoverExpiry }
func (u *AuthUser) PutRecoverExpiry(v time.Time) { u.RecoverExpiry = v }
func (u *AuthUser) GetAttemptCount() int         { return u.AttemptCount }
func (u *AuthUser) PutAttemptCount(v int)        { u.AttemptCount = v }
func (u *AuthUser) GetLastAttempt() time.Time    { return u.LastAttempt }
func (u *AuthUser) PutLastAttempt(v time.Time)   { u.LastAttempt = v }
func (u *AuthUser) GetLocked() time.Time         { return u.LockedUntil }
func (u *AuthUser) PutLocked(v time.Time)        { u.LockedUntil = v }

var (
	_ authboss.AuthableUser    = (*AuthUser)(nil)
	_ authboss.ConfirmableUser = (*AuthUser)(nil)
	_ authboss.RecoverableUser = (*AuthUser)(nil)
	_ authboss.LockableUser    = (*AuthUser)(nil)
)

type AuthbossStore struct{ pool *pgxpool.Pool }

func NewAuthbossStore(pool *pgxpool.Pool) *AuthbossStore { return &AuthbossStore{pool: pool} }

var (
	_ authboss.CreatingServerStorer   = (*AuthbossStore)(nil)
	_ authboss.ConfirmingServerStorer = (*AuthbossStore)(nil)
	_ authboss.RecoveringServerStorer = (*AuthbossStore)(nil)
)

const authUserSelect = `SELECT user_id, email, password, confirmed,
	COALESCE(confirm_selector,''), COALESCE(confirm_verifier,''),
	COALESCE(recover_selector,''), COALESCE(recover_verifier,''),
	recover_expiry, attempt_count, last_attempt, locked_until, banned, banned_until
	FROM auth_users `

func (s *AuthbossStore) New(context.Context) authboss.User { return &AuthUser{} }

// Create inserts the users row (identity and role) and its credentials together.
func (s *AuthbossStore) Create(ctx context.Context, value authboss.User) error {
	u, err := asAuthUser(value)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	id := uuid.New()
	if _, err := tx.Exec(ctx, `INSERT INTO users (id, oauth_provider, oauth_subject) VALUES ($1, 'email', $2)`,
		id, id.String()); err != nil {
		return fmt.Errorf("insert user: %w", err)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO auth_users
		(email, user_id, password, confirmed, confirm_selector, confirm_verifier)
		VALUES ($1, $2, $3, $4, NULLIF($5,''), NULLIF($6,'')) ON CONFLICT (email) DO NOTHING`,
		u.Email, id, u.Password, u.Confirmed, u.ConfirmSelector, u.ConfirmVerifier)
	if err != nil {
		return fmt.Errorf("insert auth user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return authboss.ErrUserFound // rollback also drops the users row
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	u.UserID = id
	return nil
}

func (s *AuthbossStore) Load(ctx context.Context, pid string) (authboss.User, error) {
	u, err := s.load(ctx, `WHERE email = $1`, normalizeEmail(pid))
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *AuthbossStore) Save(ctx context.Context, value authboss.User) error {
	u, err := asAuthUser(value)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE auth_users SET
		password=$2, confirmed=$3, confirm_selector=NULLIF($4,''), confirm_verifier=NULLIF($5,''),
		recover_selector=NULLIF($6,''), recover_verifier=NULLIF($7,''),
		recover_expiry=$8, attempt_count=$9, last_attempt=$10, locked_until=$11, updated_at=NOW()
		WHERE email = $1`,
		u.Email, u.Password, u.Confirmed, u.ConfirmSelector, u.ConfirmVerifier,
		u.RecoverSelector, u.RecoverVerifier, nullTime(u.RecoverExpiry),
		u.AttemptCount, nullTime(u.LastAttempt), nullTime(u.LockedUntil))
	if err != nil {
		return fmt.Errorf("update auth user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return authboss.ErrUserNotFound
	}
	return nil
}

func (s *AuthbossStore) LoadByConfirmSelector(ctx context.Context, selector string) (authboss.ConfirmableUser, error) {
	u, err := s.load(ctx, `WHERE confirm_selector = $1`, selector)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *AuthbossStore) LoadByRecoverSelector(ctx context.Context, selector string) (authboss.RecoverableUser, error) {
	u, err := s.load(ctx, `WHERE recover_selector = $1`, selector)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *AuthbossStore) load(ctx context.Context, where string, arg any) (*AuthUser, error) {
	var u AuthUser
	var recoverExpiry, lastAttempt, lockedUntil *time.Time
	err := s.pool.QueryRow(ctx, authUserSelect+where, arg).Scan(
		&u.UserID, &u.Email, &u.Password, &u.Confirmed,
		&u.ConfirmSelector, &u.ConfirmVerifier, &u.RecoverSelector, &u.RecoverVerifier,
		&recoverExpiry, &u.AttemptCount, &lastAttempt, &lockedUntil, &u.Banned, &u.BannedUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, authboss.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load auth user: %w", err)
	}
	u.RecoverExpiry, u.LastAttempt, u.LockedUntil = timeOrZero(recoverExpiry), timeOrZero(lastAttempt), timeOrZero(lockedUntil)
	return &u, nil
}

func asAuthUser(value authboss.User) (*AuthUser, error) {
	u, ok := value.(*AuthUser)
	if !ok || u == nil {
		return nil, fmt.Errorf("unexpected Authboss user type %T", value)
	}
	u.Email = normalizeEmail(u.Email)
	return u, nil
}

func normalizeEmail(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func timeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}
