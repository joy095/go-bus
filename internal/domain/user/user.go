package user

import (
	"time"

	"github.com/google/uuid"
)

type Role string

const (
	RoleAnonymousDevice Role = "anonymous_device"
	RoleVerifiedUser    Role = "verified_user"
	RoleModerator       Role = "moderator"
	RoleAdmin           Role = "admin"
)

func (r Role) IsModeratorOrAdmin() bool {
	return r == RoleModerator || r == RoleAdmin
}

type OAuthProvider string

const (
	ProviderGoogle OAuthProvider = "google"
	ProviderApple  OAuthProvider = "apple"
	ProviderEmail  OAuthProvider = "email"
)

type User struct {
	ID            uuid.UUID
	OAuthProvider OAuthProvider
	OAuthSubject  string
	Role          Role
	CreatedAt     time.Time
	DeletedAt     *time.Time
}

type RefreshToken struct {
	ID           uuid.UUID
	TokenHash    string
	FamilyID     uuid.UUID
	SubjectType  string // "device" | "user"
	SubjectID    uuid.UUID
	ExpiresAt    time.Time
	RevokedAt    *time.Time
	ReplacedByID *uuid.UUID
	CreatedAt    time.Time
}

type Flag struct {
	ID               uuid.UUID
	ReporterDeviceID *uuid.UUID
	TargetType       string
	TargetID         uuid.UUID
	Reason           string
	Details          string
	Status           string
	ResolvedByUserID *uuid.UUID
	CreatedAt        time.Time
	ResolvedAt       *time.Time
}

type Ban struct {
	ID             uuid.UUID
	TargetType     string // "device" | "user"
	TargetID       uuid.UUID
	Reason         string
	BannedByUserID *uuid.UUID
	ExpiresAt      *time.Time
	RevokedAt      *time.Time
	CreatedAt      time.Time
}

type AuditLog struct {
	ID          uuid.UUID
	ActorUserID uuid.UUID
	Action      string
	TargetType  string
	TargetID    uuid.UUID
	Metadata    map[string]any
	CreatedAt   time.Time
}