package bus

import (
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/google/uuid"
)

type Bus struct {
	ID               uuid.UUID
	RouteID          uuid.UUID
	Label            string
	NormalizedLabel  string
	Status           domain.Status
	Quarantined      bool
	QuarantineReason string
	CreatedByUserID  uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DeletedAt        *time.Time
}