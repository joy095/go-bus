package vote

import (
	"time"

	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/google/uuid"
)

type TargetType string

const (
	TargetRoute TargetType = "route"
	TargetStop  TargetType = "stop"
	TargetBus   TargetType = "bus"
)

type Choice string

const (
	ChoiceConfirm Choice = "confirm"
	ChoiceReject  Choice = "reject"
)

type Vote struct {
	ID         uuid.UUID
	DeviceID   uuid.UUID
	TargetType TargetType
	TargetID   uuid.UUID
	Choice     Choice
	Weight     float64
	DeviceTier device.Tier
	CreatedAt  time.Time
}

type Tally struct {
	TrustedConfirmCount int
	ConfirmWeight       float64
	RejectWeight        float64
}