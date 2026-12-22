package route

import (
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/stop"
	"github.com/google/uuid"
)

type Coord struct {
	Lng float64
	Lat float64
}

type Route struct {
	ID               uuid.UUID
	Code             string
	Name             string
	NormalizedName   string
	Status           domain.Status
	Path             []Coord
	LengthM          float64
	Stops            []stop.Stop
	CreatedByUserID  uuid.UUID
	ApprovedByUserID *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DeletedAt        *time.Time
}

// Destination returns the final active stop by highest sequence_order.
func (r Route) Destination() *stop.Stop {
	var dest *stop.Stop
	for i := range r.Stops {
		s := &r.Stops[i]
		if s.Status != domain.StatusActive {
			continue
		}
		if dest == nil || s.SequenceOrder > dest.SequenceOrder {
			dest = s
		}
	}
	return dest
}