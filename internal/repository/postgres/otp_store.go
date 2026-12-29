package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const (
	OTPTTL          = 10 * time.Minute
	OTPCooldown     = time.Minute
	OTPMaxAttempts  = 5
	OTPMaxPerWindow = 5
	OTPWindow       = time.Hour
)

var (
	ErrOTPThrottled = errors.New("otp: too many codes requested")
	ErrOTPInvalid   = errors.New("otp: invalid or expired code")
)

type OTPStore struct {
	pool *pgxpool.Pool
	Now  func() time.Time
}

func NewOTPStore(pool *pgxpool.Pool) *OTPStore { return &OTPStore{pool: pool, Now: time.Now} }

// Issue creates a new six-digit code for an existing account, replacing any
// earlier one.
func (s *OTPStore) Issue(ctx context.Context, email string) (string, error) {
	email = normalizeEmail(email)
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("generate otp: %w", err)
	}
	code := fmt.Sprintf("%06d", n.Int64())
	hash, err := bcrypt.GenerateFromPassword([]byte(code), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash otp: %w", err)
	}

	now := s.Now().UTC()
	// A single statement, so concurrent requests cannot both pass the limits.
	tag, err := s.pool.Exec(ctx, `INSERT INTO auth_email_otps AS o
		(email,code_hash,expires_at,attempts,sent_at,window_start,send_count)
		VALUES($1,$2,$3,0,$4,$4,1)
		ON CONFLICT(email) DO UPDATE SET
			code_hash=$2, expires_at=$3, attempts=0, sent_at=$4,
			window_start=CASE WHEN o.window_start <= $5 THEN $4 ELSE o.window_start END,
			send_count=CASE WHEN o.window_start <= $5 THEN 1 ELSE o.send_count+1 END
		WHERE o.sent_at <= $6 AND (o.window_start <= $5 OR o.send_count < $7)`,
		email, string(hash), now.Add(OTPTTL), now,
		now.Add(-OTPWindow), now.Add(-OTPCooldown), OTPMaxPerWindow)
	if err != nil {
		return "", fmt.Errorf("store otp: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return "", ErrOTPThrottled
	}
	return code, nil
}

// Verify checks a code and consumes it on success. Every call counts as an
// attempt, and a code stops working after OTPMaxAttempts.
func (s *OTPStore) Verify(ctx context.Context, email, code string) error {
	email = normalizeEmail(email)
	var hash string
	err := s.pool.QueryRow(ctx, `UPDATE auth_email_otps SET attempts=attempts+1
		WHERE email=$1 AND attempts < $2 AND expires_at > $3 RETURNING code_hash`,
		email, OTPMaxAttempts, s.Now().UTC()).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOTPInvalid
	}
	if err != nil {
		return fmt.Errorf("load otp: %w", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(code)) != nil {
		return ErrOTPInvalid
	}
	// Expire rather than delete, so the hourly send count survives.
	tag, err := s.pool.Exec(ctx, `UPDATE auth_email_otps SET expires_at='epoch'
		WHERE email=$1 AND code_hash=$2 AND expires_at > 'epoch'`, email, hash)
	if err != nil {
		return fmt.Errorf("consume otp: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrOTPInvalid
	}
	return nil
}
