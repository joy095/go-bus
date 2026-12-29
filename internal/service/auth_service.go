package service

import (
	"context"
	"fmt"
	"time"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/platform/attest"
	"github.com/bus-tracker/api/internal/platform/auth"
	"github.com/google/uuid"
)

type AuthDeviceStore interface {
	CreateWithTrust(ctx context.Context, d device.Device) (device.Device, device.Trust, error)
	GetByID(ctx context.Context, id uuid.UUID) (device.Device, error)
	HardDeleteDeviceData(ctx context.Context, deviceID uuid.UUID) error
}

type AuthUserStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (user.User, error)
	SoftDeleteUser(ctx context.Context, userID uuid.UUID) error
	StoreRefreshToken(ctx context.Context, rt user.RefreshToken) (user.RefreshToken, error)
	RotateRefreshToken(ctx context.Context, oldHash, newHash string, newExpiry time.Time) (user.RefreshToken, error)
	RevokeRefreshFamily(ctx context.Context, tokenHash string) error
	RevokeAllRefreshTokens(ctx context.Context, subjectType string, subjectID uuid.UUID) error
}

type AuthBanStore interface {
	IsBanned(ctx context.Context, targetType string, targetID uuid.UUID) (bool, error)
}

type TokenPair struct {
	SubjectID    uuid.UUID
	SubjectType  string
	Role         user.Role
	Tier         device.Tier
	Attested     bool
	AccessToken  string
	ExpiresInSec int
	RefreshToken string
}

type AuthService struct {
	cfg     config.AuthConfig
	devices AuthDeviceStore
	users   AuthUserStore
	bans    AuthBanStore
	jwt     *auth.JWTManager
	attest  attest.Verifier
	nowFn   func() time.Time
}

func NewAuthService(
	cfg config.AuthConfig,
	devices AuthDeviceStore,
	users AuthUserStore,
	bans AuthBanStore,
	jwtMgr *auth.JWTManager,
	attestVerifier attest.Verifier,
	nowFn func() time.Time,
) *AuthService {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &AuthService{
		cfg:     cfg,
		devices: devices,
		users:   users,
		bans:    bans,
		jwt:     jwtMgr,
		attest:  attestVerifier,
		nowFn:   nowFn,
	}
}

func (s *AuthService) RegisterDevice(ctx context.Context, provider device.AttestationProvider, attestationToken string) (TokenPair, error) {
	now := s.nowFn()
	res, err := s.attest.Verify(ctx, provider, attestationToken)
	if err != nil {
		return TokenPair{}, err
	}

	var attestedAt *time.Time
	if res.Verified {
		attestedAt = &now
	}

	dev, trust, err := s.devices.CreateWithTrust(ctx, device.Device{
		AttestationProvider: res.Provider,
		AttestedAt:          attestedAt,
	})
	if err != nil {
		return TokenPair{}, fmt.Errorf("create device: %w", err)
	}

	return s.issueTokenPair(ctx, "device", dev.ID, user.RoleAnonymousDevice, trust.Tier, dev.IsAttested(), uuid.New(), now)
}

// LoginUser issues tokens for a user whose password or email code has already
// been checked.
func (s *AuthService) LoginUser(ctx context.Context, userID uuid.UUID) (TokenPair, error) {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return TokenPair{}, err
	}
	banned, err := s.bans.IsBanned(ctx, "user", u.ID)
	if err != nil {
		return TokenPair{}, err
	}
	if banned {
		return TokenPair{}, domain.ErrBanned
	}
	return s.issueTokenPair(ctx, "user", u.ID, u.Role, "", true, uuid.New(), s.nowFn())
}

// Logout revokes the refresh token family. The access token lapses on its own.
func (s *AuthService) Logout(ctx context.Context, rawRefreshToken string) error {
	return s.users.RevokeRefreshFamily(ctx, auth.HashToken(rawRefreshToken))
}

// RevokeUserSessions ends every login of a user, e.g. after a password reset.
func (s *AuthService) RevokeUserSessions(ctx context.Context, userID uuid.UUID) error {
	return s.users.RevokeAllRefreshTokens(ctx, "user", userID)
}

func (s *AuthService) Refresh(ctx context.Context, rawRefreshToken string) (TokenPair, error) {
	now := s.nowFn()
	oldHash := auth.HashToken(rawRefreshToken)
	newRaw, err := auth.GenerateOpaqueToken(32)
	if err != nil {
		return TokenPair{}, err
	}
	newHash := auth.HashToken(newRaw)

	rotated, err := s.users.RotateRefreshToken(ctx, oldHash, newHash, now.Add(s.cfg.RefreshTokenTTL))
	if err != nil {
		return TokenPair{}, err
	}

	banned, err := s.bans.IsBanned(ctx, rotated.SubjectType, rotated.SubjectID)
	if err != nil {
		return TokenPair{}, err
	}
	if banned {
		return TokenPair{}, domain.ErrBanned
	}

	var role user.Role
	var attested bool
	if rotated.SubjectType == "device" {
		d, err := s.devices.GetByID(ctx, rotated.SubjectID)
		if err != nil {
			return TokenPair{}, err
		}
		role = user.RoleAnonymousDevice
		attested = d.IsAttested()
	} else {
		u, err := s.users.GetByID(ctx, rotated.SubjectID)
		if err != nil {
			return TokenPair{}, err
		}
		role = u.Role
		attested = true
	}

	access, err := s.jwt.Issue(rotated.SubjectType, rotated.SubjectID, role, attested, now)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		SubjectID:    rotated.SubjectID,
		SubjectType:  rotated.SubjectType,
		Role:         role,
		Attested:     attested,
		AccessToken:  access,
		ExpiresInSec: int(s.jwt.AccessTTL().Seconds()),
		RefreshToken: newRaw,
	}, nil
}

func (s *AuthService) DeleteMe(ctx context.Context, subjectType string, subjectID uuid.UUID) error {
	if subjectType == "device" {
		return s.devices.HardDeleteDeviceData(ctx, subjectID)
	}
	// Deleting frees the email, so a banned user must not be able to delete and
	// register again.
	banned, err := s.bans.IsBanned(ctx, "user", subjectID)
	if err != nil {
		return err
	}
	if banned {
		return domain.ErrBanned
	}
	return s.users.SoftDeleteUser(ctx, subjectID)
}

func (s *AuthService) issueTokenPair(
	ctx context.Context,
	subjectType string,
	subjectID uuid.UUID,
	role user.Role,
	tier device.Tier,
	attested bool,
	familyID uuid.UUID,
	now time.Time,
) (TokenPair, error) {
	access, err := s.jwt.Issue(subjectType, subjectID, role, attested, now)
	if err != nil {
		return TokenPair{}, err
	}
	rawRefresh, err := auth.GenerateOpaqueToken(32)
	if err != nil {
		return TokenPair{}, err
	}
	_, err = s.users.StoreRefreshToken(ctx, user.RefreshToken{
		TokenHash:   auth.HashToken(rawRefresh),
		FamilyID:    familyID,
		SubjectType: subjectType,
		SubjectID:   subjectID,
		ExpiresAt:   now.Add(s.cfg.RefreshTokenTTL),
	})
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		SubjectID:    subjectID,
		SubjectType:  subjectType,
		Role:         role,
		Tier:         tier,
		Attested:     attested,
		AccessToken:  access,
		ExpiresInSec: int(s.jwt.AccessTTL().Seconds()),
		RefreshToken: rawRefresh,
	}, nil
}