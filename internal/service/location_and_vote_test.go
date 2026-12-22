package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/bus"
	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/domain/vote"
	"github.com/bus-tracker/api/internal/platform/pubsub"
	"github.com/bus-tracker/api/internal/repository/postgres"
	"github.com/google/uuid"
)

type fakeLocStores struct {
	bus         bus.Bus
	proj        postgres.RouteProjection
	recent      []location.Report
	window      []location.WindowReport
	trust       device.Trust
	banned      bool
	otherIPDevs int
	inserted    []location.Report
}

func (f *fakeLocStores) GetBusByID(_ context.Context, _ uuid.UUID) (bus.Bus, error) { return f.bus, nil }
func (f *fakeLocStores) ProjectOntoRoute(_ context.Context, _ uuid.UUID, _, _, _ float64) (postgres.RouteProjection, error) {
	return f.proj, nil
}
func (f *fakeLocStores) InsertReport(_ context.Context, r location.Report) (location.Report, error) {
	r.ID = uuid.New()
	f.inserted = append(f.inserted, r)
	return r, nil
}
func (f *fakeLocStores) MarkOutliers(_ context.Context, _ []uuid.UUID, _ time.Time) error { return nil }
func (f *fakeLocStores) GetRecentValidByDeviceOnBus(_ context.Context, _, _ uuid.UUID, _ time.Time, _ int) ([]location.Report, error) {
	return f.recent, nil
}
func (f *fakeLocStores) GetWindowValidReports(_ context.Context, _ uuid.UUID, _ time.Time) ([]location.WindowReport, error) {
	return f.window, nil
}
func (f *fakeLocStores) CountDistinctDevicesOnBusForIP(_ context.Context, _ uuid.UUID, _ string, _ uuid.UUID, _ time.Time) (int, error) {
	return f.otherIPDevs, nil
}
func (f *fakeLocStores) GetTrust(_ context.Context, _ uuid.UUID) (device.Trust, error) { return f.trust, nil }
func (f *fakeLocStores) UpdateTrust(_ context.Context, t device.Trust) error           { f.trust = t; return nil }
func (f *fakeLocStores) TouchLastSeen(_ context.Context, _ uuid.UUID, _ time.Time) error { return nil }
func (f *fakeLocStores) IsBanned(_ context.Context, _ string, _ uuid.UUID) (bool, error) {
	return f.banned, nil
}
func (f *fakeLocStores) CreateBan(_ context.Context, b user.Ban, _ *user.AuditLog) (user.Ban, error) {
	f.banned = true
	return b, nil
}

func TestLocationValidationRules(t *testing.T) {
	now := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
	busID, routeID, devID := uuid.New(), uuid.New(), uuid.New()

	makeSvc := func(st *fakeLocStores) *LocationService {
		return NewLocationService(
			defaultTrustCfg(), st, st, st, st,
			pubsub.NewMemoryLivePositionStore(), pubsub.NewMemoryPubSub(), nil,
			func() time.Time { return now },
		)
	}

	t.Run("rejects accuracy > 50m", func(t *testing.T) {
		st := &fakeLocStores{
			bus:   bus.Bus{ID: busID, RouteID: routeID, Status: domain.StatusActive},
			proj:  postgres.RouteProjection{WithinCorridor: true, RouteFraction: 0.2, RouteLengthM: 5000},
			trust: device.Trust{DeviceID: devID, TrustScore: 0.2, Tier: device.TierNew},
		}
		res, err := makeSvc(st).SubmitReport(context.Background(), ReportInput{
			BusID: busID, DeviceID: devID, Lat: 12.97, Lng: 77.59, AccuracyM: 75, IPHash: "ip1",
		})
		if err == nil || res.RejectionReason != location.RejectLowAccuracy {
			t.Fatalf("expected LOW_ACCURACY rejection, got res=%+v err=%v", res, err)
		}
		if st.trust.TrustScore >= 0.2 {
			t.Fatalf("expected trust penalty on invalid report, score=%.3f", st.trust.TrustScore)
		}
	})

	t.Run("rejects off-route", func(t *testing.T) {
		st := &fakeLocStores{
			bus:   bus.Bus{ID: busID, RouteID: routeID, Status: domain.StatusActive},
			proj:  postgres.RouteProjection{WithinCorridor: false, RouteFraction: 0.2, RouteLengthM: 5000},
			trust: device.Trust{DeviceID: devID, TrustScore: 0.2, Tier: device.TierNew},
		}
		res, err := makeSvc(st).SubmitReport(context.Background(), ReportInput{
			BusID: busID, DeviceID: devID, Lat: 12.97, Lng: 77.59, AccuracyM: 10, IPHash: "ip1",
		})
		if err == nil || res.RejectionReason != location.RejectOffRoute {
			t.Fatalf("expected OFF_ROUTE rejection, got res=%+v err=%v", res, err)
		}
	})

	t.Run("rejects implied speed > 120 km/h", func(t *testing.T) {
		st := &fakeLocStores{
			bus:   bus.Bus{ID: busID, RouteID: routeID, Status: domain.StatusActive},
			proj:  postgres.RouteProjection{WithinCorridor: true, RouteFraction: 0.5, RouteLengthM: 10000},
			trust: device.Trust{DeviceID: devID, TrustScore: 0.5, Tier: device.TierEstablished},
			recent: []location.Report{
				{Lat: 12.9700, Lng: 77.5900, RouteFraction: 0.3, ReceivedAt: now.Add(-10 * time.Second)},
			},
		}
		// ~1.1 km in 10 seconds -> ~400 km/h
		res, err := makeSvc(st).SubmitReport(context.Background(), ReportInput{
			BusID: busID, DeviceID: devID, Lat: 12.9800, Lng: 77.5900, AccuracyM: 10, IPHash: "ip1",
		})
		if err == nil || res.RejectionReason != location.RejectExcessiveSpeed {
			t.Fatalf("expected EXCESSIVE_SPEED rejection, got res=%+v err=%v", res, err)
		}
	})

	t.Run("rejects stationary device over 90s away from stop", func(t *testing.T) {
		st := &fakeLocStores{
			bus:   bus.Bus{ID: busID, RouteID: routeID, Status: domain.StatusActive},
			proj:  postgres.RouteProjection{WithinCorridor: true, RouteFraction: 0.3001, RouteLengthM: 5000, NearStop: false},
			trust: device.Trust{DeviceID: devID, TrustScore: 0.5, Tier: device.TierEstablished},
			recent: []location.Report{
				{Lat: 12.9700, Lng: 77.5900, RouteFraction: 0.3000, ReceivedAt: now.Add(-40 * time.Second)},
				{Lat: 12.9700, Lng: 77.5900, RouteFraction: 0.3000, ReceivedAt: now.Add(-100 * time.Second)},
			},
		}
		res, err := makeSvc(st).SubmitReport(context.Background(), ReportInput{
			BusID: busID, DeviceID: devID, Lat: 12.9700, Lng: 77.5900, AccuracyM: 10, IPHash: "ip1",
		})
		if err == nil || res.RejectionReason != location.RejectImplausibleMovement {
			t.Fatalf("expected IMPLAUSIBLE_MOVEMENT rejection for stationary device, got res=%+v err=%v", res, err)
		}
	})

	t.Run("uses authoritative server timestamp and ignores quarantined bus", func(t *testing.T) {
		st := &fakeLocStores{
			bus:   bus.Bus{ID: busID, RouteID: routeID, Status: domain.StatusActive, Quarantined: true},
			trust: device.Trust{DeviceID: devID, TrustScore: 0.8, Tier: device.TierTrusted},
		}
		oldClientTS := now.Add(-2 * time.Hour)
		res, err := makeSvc(st).SubmitReport(context.Background(), ReportInput{
			BusID: busID, DeviceID: devID, Lat: 12.97, Lng: 77.59, AccuracyM: 5, ClientTimestamp: &oldClientTS, IPHash: "ip1",
		})
		if err != nil || res.PublicationState != location.StateQuarantined || !res.ReceivedAt.Equal(now) {
			t.Fatalf("expected quarantined state with server receive time, got res=%+v err=%v", res, err)
		}
	})

	t.Run("enforces max 3 reporting devices per bus per IP", func(t *testing.T) {
		st := &fakeLocStores{
			bus:         bus.Bus{ID: busID, RouteID: routeID, Status: domain.StatusActive},
			otherIPDevs: 3,
			trust:       device.Trust{DeviceID: devID, TrustScore: 0.2, Tier: device.TierNew},
		}
		_, err := makeSvc(st).SubmitReport(context.Background(), ReportInput{
			BusID: busID, DeviceID: devID, Lat: 12.97, Lng: 77.59, AccuracyM: 5, IPHash: "ip1",
		})
		if !errors.Is(err, domain.ErrRateLimited) {
			t.Fatalf("expected ErrRateLimited when 3 other devices on same IP already report, got %v", err)
		}
	})
}

type fakeVoteStore struct {
	votes map[string]vote.Vote
}

func (f *fakeVoteStore) CastAndMaybeActivate(_ context.Context, v vote.Vote, reqTrusted int) (vote.Tally, bool, error) {
	key := v.DeviceID.String() + ":" + string(v.TargetType) + ":" + v.TargetID.String()
	if _, dup := f.votes[key]; dup {
		return vote.Tally{}, false, domain.ErrConflict
	}
	f.votes[key] = v
	var tally vote.Tally
	for _, existing := range f.votes {
		if existing.TargetID != v.TargetID {
			continue
		}
		if existing.Choice == vote.ChoiceConfirm {
			tally.ConfirmWeight += existing.Weight
			if existing.DeviceTier == device.TierTrusted {
				tally.TrustedConfirmCount++
			}
		} else {
			tally.RejectWeight += existing.Weight
		}
	}
	activated := tally.TrustedConfirmCount >= reqTrusted && (tally.ConfirmWeight-tally.RejectWeight) >= float64(reqTrusted)*0.8
	return tally, activated, nil
}

type staticTierStore struct {
	tiers map[uuid.UUID]device.Tier
}

func (s staticTierStore) GetTrust(_ context.Context, id uuid.UUID) (device.Trust, error) {
	return device.Trust{DeviceID: id, Tier: s.tiers[id]}, nil
}
func (s staticTierStore) IsBanned(_ context.Context, _ string, _ uuid.UUID) (bool, error) { return false, nil }

func TestVoteWeightAndActivationThreshold(t *testing.T) {
	targetID := uuid.New()
	tiers := make(map[uuid.UUID]device.Tier)
	store := &fakeVoteStore{votes: make(map[string]vote.Vote)}
	svc := NewVoteService(store, staticTierStore{tiers: tiers}, staticTierStore{tiers: tiers}, 5)

	// 10 new devices confirm -> low weight (0.1 each), 0 trusted confirms -> must NOT activate.
	for i := 0; i < 10; i++ {
		id := uuid.New()
		tiers[id] = device.TierNew
		res, err := svc.CastVote(context.Background(), id, vote.TargetStop, targetID, vote.ChoiceConfirm)
		if err != nil || res.Activated {
			t.Fatalf("new devices should not activate stop: res=%+v err=%v", res, err)
		}
	}

	// 5 distinct trusted devices confirm -> activates on the 5th.
	for i := 0; i < 5; i++ {
		id := uuid.New()
		tiers[id] = device.TierTrusted
		res, err := svc.CastVote(context.Background(), id, vote.TargetStop, targetID, vote.ChoiceConfirm)
		if err != nil {
			t.Fatalf("trusted vote %d failed: %v", i, err)
		}
		if i < 4 && res.Activated {
			t.Fatalf("activated too early on vote %d", i+1)
		}
		if i == 4 && !res.Activated {
			t.Fatal("expected activation on 5th distinct trusted confirm")
		}
	}
}