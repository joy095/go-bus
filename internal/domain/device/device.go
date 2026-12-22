package device

import (
	"time"

	"github.com/google/uuid"
)

type Tier string

const (
	TierNew         Tier = "new"
	TierEstablished Tier = "established"
	TierTrusted     Tier = "trusted"
)

type AttestationProvider string

const (
	AttestNone          AttestationProvider = "none"
	AttestPlayIntegrity AttestationProvider = "play_integrity"
	AttestAppAttest     AttestationProvider = "app_attest"
)

type Device struct {
	ID                  uuid.UUID
	AttestationProvider AttestationProvider
	AttestedAt          *time.Time
	CreatedAt           time.Time
	LastSeenAt          time.Time
	DeletedAt           *time.Time
}

func (d Device) IsAttested() bool {
	return d.AttestedAt != nil && d.AttestationProvider != AttestNone
}

type Trust struct {
	DeviceID          uuid.UUID
	TrustScore        float64
	Tier              Tier
	ConsensusDays     int
	ConsensusReports  int
	LastConsensusDate *time.Time
	ValidReports      int
	InvalidReports    int
	OutlierReports    int
	DailyRewardDate   *time.Time
	DailyRewardAcc    float64
	UpdatedAt         time.Time
}

func (t Tier) VoteWeight() float64 {
	switch t {
	case TierTrusted:
		return 1.00
	case TierEstablished:
		return 0.50
	default:
		return 0.10
	}
}