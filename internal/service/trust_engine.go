package service

import (
	"math"
	"time"

	"github.com/bus-tracker/api/internal/domain/device"
)

const (
	consensusRewardPerReport = 0.030
	maxDailyConsensusReward  = 0.120
	invalidReportPenalty     = 0.050
	outlierReportPenalty     = 0.080

	establishedScoreFloor = 0.400
	establishedMinDays    = 3
	establishedMinReports = 15

	trustedScoreFloor = 0.750
	trustedMinDays    = 7
	trustedMinReports = 50

	autoBanInvalidThreshold = 10
)

type TrustEngine struct{}

func NewTrustEngine() *TrustEngine {
	return &TrustEngine{}
}

// ApplyConsensusAgreement rewards a device when its valid report agrees with peer consensus.
// Daily reward capping and multi-day requirements prevent single-day volume farming.
func (e *TrustEngine) ApplyConsensusAgreement(t device.Trust, now time.Time) device.Trust {
	today := utcDate(now)

	if t.DailyRewardDate == nil || !sameUTCDate(*t.DailyRewardDate, today) {
		t.DailyRewardDate = &today
		t.DailyRewardAcc = 0
	}

	remaining := maxDailyConsensusReward - t.DailyRewardAcc
	if remaining > 0 {
		gain := math.Min(consensusRewardPerReport, remaining)
		t.TrustScore = clampScore(t.TrustScore + gain)
		t.DailyRewardAcc = round3(t.DailyRewardAcc + gain)
	}

	if t.LastConsensusDate == nil || !sameUTCDate(*t.LastConsensusDate, today) {
		t.ConsensusDays++
		t.LastConsensusDate = &today
	}
	t.ConsensusReports++
	t.ValidReports++
	t.Tier = e.computeTier(t)
	t.UpdatedAt = now.UTC()
	return t
}

// ApplyValidSolo increments valid report stats without granting consensus promotion credit.
func (e *TrustEngine) ApplyValidSolo(t device.Trust, now time.Time) device.Trust {
	t.ValidReports++
	t.UpdatedAt = now.UTC()
	return t
}

// ApplyInvalidPenalty reduces trust on a rejected report and signals whether auto-ban should trigger.
func (e *TrustEngine) ApplyInvalidPenalty(t device.Trust, now time.Time) (updated device.Trust, shouldAutoBan bool) {
	t.InvalidReports++
	t.TrustScore = clampScore(t.TrustScore - invalidReportPenalty)
	t.Tier = e.computeTier(t)
	t.UpdatedAt = now.UTC()
	shouldAutoBan = t.TrustScore <= 0.0001 && (t.InvalidReports+t.OutlierReports) >= autoBanInvalidThreshold
	return t, shouldAutoBan
}

// ApplyOutlierPenalty reduces trust when a report is rejected as a spatial outlier vs consensus.
func (e *TrustEngine) ApplyOutlierPenalty(t device.Trust, now time.Time) (updated device.Trust, shouldAutoBan bool) {
	t.OutlierReports++
	t.TrustScore = clampScore(t.TrustScore - outlierReportPenalty)
	t.Tier = e.computeTier(t)
	t.UpdatedAt = now.UTC()
	shouldAutoBan = t.TrustScore <= 0.0001 && (t.InvalidReports+t.OutlierReports) >= autoBanInvalidThreshold
	return t, shouldAutoBan
}

func (e *TrustEngine) computeTier(t device.Trust) device.Tier {
	if t.TrustScore >= trustedScoreFloor &&
		t.ConsensusDays >= trustedMinDays &&
		t.ConsensusReports >= trustedMinReports {
		return device.TierTrusted
	}
	if t.TrustScore >= establishedScoreFloor &&
		t.ConsensusDays >= establishedMinDays &&
		t.ConsensusReports >= establishedMinReports {
		return device.TierEstablished
	}
	return device.TierNew
}

func utcDate(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

func sameUTCDate(a, b time.Time) bool {
	return a.UTC().Year() == b.UTC().Year() && a.UTC().YearDay() == b.UTC().YearDay()
}

func clampScore(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return round3(v)
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}