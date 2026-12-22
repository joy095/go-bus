package service

import (
	"testing"
	"time"

	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/google/uuid"
)

func TestTrustPromotionRequiresMultipleDays(t *testing.T) {
	eng := NewTrustEngine()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tr := device.Trust{DeviceID: uuid.New(), TrustScore: 0.10, Tier: device.TierNew}

	// Sending 100 consensus reports on day 1 must NOT promote beyond new due to daily cap & day floor.
	for i := 0; i < 100; i++ {
		tr = eng.ApplyConsensusAgreement(tr, base.Add(time.Duration(i)*time.Minute))
	}
	if tr.Tier != device.TierNew {
		t.Fatalf("single-day volume should not promote device; got tier=%s score=%.3f", tr.Tier, tr.TrustScore)
	}
	if tr.TrustScore > 0.221 {
		t.Fatalf("daily reward cap exceeded: score=%.3f", tr.TrustScore)
	}

	// Spread across days 2 and 3 (5 reports/day) -> reaches >= 0.40, 3 days, >= 15 reports -> established.
	for d := 1; d <= 2; d++ {
		day := base.AddDate(0, 0, d)
		for i := 0; i < 5; i++ {
			tr = eng.ApplyConsensusAgreement(tr, day.Add(time.Duration(i)*time.Minute))
		}
	}
	if tr.Tier != device.TierEstablished {
		t.Fatalf("expected established tier after 3 days, got tier=%s score=%.3f days=%d", tr.Tier, tr.TrustScore, tr.ConsensusDays)
	}

	// Spread across days 4..7 -> reaches trusted.
	for d := 3; d <= 6; d++ {
		day := base.AddDate(0, 0, d)
		for i := 0; i < 5; i++ {
			tr = eng.ApplyConsensusAgreement(tr, day.Add(time.Duration(i)*time.Minute))
		}
	}
	if tr.Tier != device.TierTrusted {
		t.Fatalf("expected trusted tier after 7 days, got tier=%s score=%.3f days=%d", tr.Tier, tr.TrustScore, tr.ConsensusDays)
	}
}

func TestTrustDemotionAndAutoBan(t *testing.T) {
	eng := NewTrustEngine()
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	tr := device.Trust{
		DeviceID:         uuid.New(),
		TrustScore:       0.45,
		Tier:             device.TierEstablished,
		ConsensusDays:    5,
		ConsensusReports: 20,
	}

	// Two invalid reports drop score below 0.40 -> immediate demotion to new.
	tr, autoBan := eng.ApplyInvalidPenalty(tr, now)
	tr, autoBan = eng.ApplyInvalidPenalty(tr, now.Add(time.Minute))
	if tr.Tier != device.TierNew {
		t.Fatalf("expected demotion to new, got %s (score=%.3f)", tr.Tier, tr.TrustScore)
	}
	if autoBan {
		t.Fatal("should not auto-ban after only 2 invalid reports")
	}

	// Continued bad reports drive score to 0 and trigger auto-ban at 10 total bad reports.
	for i := 0; i < 8; i++ {
		tr, autoBan = eng.ApplyOutlierPenalty(tr, now.Add(time.Duration(i+2)*time.Minute))
	}
	if !autoBan {
		t.Fatalf("expected auto-ban trigger at 10 bad reports and score 0, got score=%.3f bad=%d",
			tr.TrustScore, tr.InvalidReports+tr.OutlierReports)
	}
}