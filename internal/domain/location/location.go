package location

import (
	"time"

	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/google/uuid"
)

type Confidence string

const (
	ConfidenceLow    Confidence = "low_confidence"
	ConfidenceNormal Confidence = "normal"
	ConfidenceHigh   Confidence = "high"
)

type PublicationState string

const (
	StatePublished   PublicationState = "published"
	StateProvisional PublicationState = "provisional"
	StateQuarantined PublicationState = "quarantined"
)

type RejectionReason string

const (
	RejectNone                RejectionReason = ""
	RejectOffRoute            RejectionReason = "OFF_ROUTE"
	RejectLowAccuracy         RejectionReason = "LOW_ACCURACY"
	RejectExcessiveSpeed      RejectionReason = "EXCESSIVE_SPEED"
	RejectImplausibleMovement RejectionReason = "IMPLAUSIBLE_MOVEMENT"
	RejectQuarantined         RejectionReason = "BUS_QUARANTINED"
	RejectBusInactive         RejectionReason = "BUS_INACTIVE"
	RejectIPBusCap            RejectionReason = "IP_BUS_DEVICE_CAP"
)

type Report struct {
	ID              uuid.UUID
	BusID           uuid.UUID
	DeviceID        uuid.UUID
	Lat             float64
	Lng             float64
	AccuracyM       float64
	ImpliedSpeedMPS float64
	RouteFraction   float64
	ClientTimestamp *time.Time
	ReceivedAt      time.Time
	IPHash          string
	Valid           bool
	RejectionReason RejectionReason
	IsOutlier       bool
}

type WindowReport struct {
	Report
	TrustScore float64
	DeviceTier device.Tier
}

// PublishedPosition strictly excludes contributor identity (device_id / user_id).
type PublishedPosition struct {
	BusID         uuid.UUID  `json:"bus_id"`
	RouteID       uuid.UUID  `json:"route_id"`
	Lat           float64    `json:"lat"`
	Lng           float64    `json:"lng"`
	SpeedMPS      float64    `json:"speed_mps"`
	RouteFraction float64    `json:"route_fraction"`
	Confidence    Confidence `json:"confidence"`
	ReporterCount int        `json:"reporter_count"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type RejectedReportStat struct {
	Reason string `json:"reason"`
	Count  int64  `json:"count"`
}