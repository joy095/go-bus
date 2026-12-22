package stop

import (
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/google/uuid"
)

type Stop struct {
	ID              uuid.UUID
	RouteID         uuid.UUID
	Name            string
	NormalizedName  string
	Lat             float64
	Lng             float64
	SequenceOrder   int
	Status          domain.Status
	CreatedByUserID uuid.UUID
	CreatedAt       time.Time
	UpdatedAt       time.Time
	DeletedAt       *time.Time
}