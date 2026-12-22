package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/bus"
	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/platform/metrics"
	"github.com/bus-tracker/api/internal/platform/pubsub"
	"github.com/bus-tracker/api/internal/repository/postgres"
	"github.com/google/uuid"
)

type LocationBusStore interface {
	GetBusByID(ctx context.Context, id uuid.UUID) (bus.Bus, error)
}

type LocationReportStore interface {
	ProjectOntoRoute(ctx context.Context, routeID uuid.UUID, lat, lng, maxDistM float64) (postgres.RouteProjection, error)
	InsertReport(ctx context.Context, rep location.Report) (location.Report, error)
	MarkOutliers(ctx context.Context, ids []uuid.UUID, since time.Time) error
	GetRecentValidByDeviceOnBus(ctx context.Context, deviceID, busID uuid.UUID, since time.Time, limit int) ([]location.Report, error)
	GetWindowValidReports(ctx context.Context, busID uuid.UUID, since time.Time) ([]location.WindowReport, error)
	CountDistinctDevicesOnBusForIP(ctx context.Context, busID uuid.UUID, ipHash string, excludeDeviceID uuid.UUID, since time.Time) (int, error)
}

type LocationDeviceStore interface {
	GetTrust(ctx context.Context, deviceID uuid.UUID) (device.Trust, error)
	UpdateTrust(ctx context.Context, t device.Trust) error
	TouchLastSeen(ctx context.Context, id uuid.UUID, at time.Time) error
}

type LocationBanStore interface {
	IsBanned(ctx context.Context, targetType string, targetID uuid.UUID) (bool, error)
	CreateBan(ctx context.Context, b user.Ban, audit *user.AuditLog) (user.Ban, error)
}

type ReportInput struct {
	BusID           uuid.UUID
	DeviceID        uuid.UUID
	Lat             float64
	Lng             float64
	AccuracyM       float64
	ClientTimestamp *time.Time
	IPHash          string
}

type ReportResult struct {
	Accepted         bool
	PublicationState location.PublicationState
	RejectionReason  location.RejectionReason
	ReceivedAt       time.Time
}

type LocationService struct {
	cfg       config.TrustConfig
	buses     LocationBusStore
	reports   LocationReportStore
	devices   LocationDeviceStore
	bans      LocationBanStore
	liveStore pubsub.LivePositionStore
	pub       pubsub.PubSub
	trust     *TrustEngine
	consensus *ConsensusEngine
	metrics   *metrics.Registry
	nowFn     func() time.Time
}

func NewLocationService(
	cfg config.TrustConfig,
	buses LocationBusStore,
	reports LocationReportStore,
	devices LocationDeviceStore,
	bans LocationBanStore,
	liveStore pubsub.LivePositionStore,
	pub pubsub.PubSub,
	m *metrics.Registry,
	nowFn func() time.Time,
) *LocationService {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &LocationService{
		cfg:       cfg,
		buses:     buses,
		reports:   reports,
		devices:   devices,
		bans:      bans,
		liveStore: liveStore,
		pub:       pub,
		trust:     NewTrustEngine(),
		consensus: NewConsensusEngine(cfg),
		metrics:   m,
		nowFn:     nowFn,
	}
}

func (s *LocationService) SubmitReport(ctx context.Context, in ReportInput) (ReportResult, error) {
	now := s.nowFn()

	banned, err := s.bans.IsBanned(ctx, "device", in.DeviceID)
	if err != nil {
		return ReportResult{}, fmt.Errorf("check device ban: %w", err)
	}
	if banned {
		return ReportResult{}, domain.ErrBanned
	}

	b, err := s.buses.GetBusByID(ctx, in.BusID)
	if err != nil {
		return ReportResult{}, err
	}
	if b.Status != domain.StatusActive {
		s.recordMetric("rejected", string(location.RejectBusInactive))
		return ReportResult{Accepted: false, RejectionReason: location.RejectBusInactive, ReceivedAt: now},
			fmt.Errorf("%w: bus is not active", domain.ErrValidation)
	}
	if b.Quarantined {
		s.recordMetric("quarantined", string(location.RejectQuarantined))
		return ReportResult{
			Accepted:         true,
			PublicationState: location.StateQuarantined,
			ReceivedAt:       now,
		}, nil
	}

	// Sybil rate cap: max 3 distinct devices per IP reporting on the same bus within window.
	otherDevs, err := s.reports.CountDistinctDevicesOnBusForIP(ctx, in.BusID, in.IPHash, in.DeviceID, now.Add(-5*time.Minute))
	if err != nil {
		return ReportResult{}, fmt.Errorf("count ip bus devices: %w", err)
	}
	if otherDevs >= s.cfg.MaxReportingPerBusIP {
		s.recordMetric("rejected", string(location.RejectIPBusCap))
		return ReportResult{Accepted: false, RejectionReason: location.RejectIPBusCap, ReceivedAt: now}, domain.ErrRateLimited
	}

	trustRec, err := s.devices.GetTrust(ctx, in.DeviceID)
	if err != nil {
		return ReportResult{}, fmt.Errorf("get device trust: %w", err)
	}

	// Basic coordinate sanity + Check (b): accuracy <= MaxAccuracyM.
	if math.IsNaN(in.Lat) || math.IsNaN(in.Lng) || in.Lat < -90 || in.Lat > 90 || in.Lng < -180 || in.Lng > 180 {
		return s.rejectReport(ctx, in, trustRec, now, 0, 0, location.RejectOffRoute)
	}
	if in.AccuracyM < 0 || in.AccuracyM > s.cfg.MaxAccuracyM {
		return s.rejectReport(ctx, in, trustRec, now, 0, 0, location.RejectLowAccuracy)
	}

	// Check (a): within MaxRouteDistanceM of route polyline (PostGIS ST_DWithin on geography).
	proj, err := s.reports.ProjectOntoRoute(ctx, b.RouteID, in.Lat, in.Lng, s.cfg.MaxRouteDistanceM)
	if err != nil {
		return ReportResult{}, fmt.Errorf("project onto route: %w", err)
	}
	if !proj.WithinCorridor {
		return s.rejectReport(ctx, in, trustRec, now, 0, proj.RouteFraction, location.RejectOffRoute)
	}

	// Checks (c) & (d): implied speed <= 120 km/h and bus-consistent forward movement.
	recent, err := s.reports.GetRecentValidByDeviceOnBus(ctx, in.DeviceID, in.BusID, now.Add(-10*time.Minute), 6)
	if err != nil {
		return ReportResult{}, fmt.Errorf("get recent device reports: %w", err)
	}

	impliedSpeedMPS, rejectReason := s.validateKinematics(in.Lat, in.Lng, proj, recent, now)
	if rejectReason != location.RejectNone {
		return s.rejectReport(ctx, in, trustRec, now, impliedSpeedMPS, proj.RouteFraction, rejectReason)
	}

	// Persist valid report using authoritative server receive time (e).
	rep := location.Report{
		BusID:           in.BusID,
		DeviceID:        in.DeviceID,
		Lat:             in.Lat,
		Lng:             in.Lng,
		AccuracyM:       in.AccuracyM,
		ImpliedSpeedMPS: impliedSpeedMPS,
		RouteFraction:   proj.RouteFraction,
		ClientTimestamp: in.ClientTimestamp,
		ReceivedAt:      now,
		IPHash:          in.IPHash,
		Valid:           true,
	}
	if _, err := s.reports.InsertReport(ctx, rep); err != nil {
		return ReportResult{}, fmt.Errorf("insert valid report: %w", err)
	}
	_ = s.devices.TouchLastSeen(ctx, in.DeviceID, now)
	s.recordMetric("valid", "accepted")

	// Evaluate consensus window (last 30s).
	windowSince := now.Add(-s.cfg.ConsensusWindow)
	windowReports, err := s.reports.GetWindowValidReports(ctx, in.BusID, windowSince)
	if err != nil {
		return ReportResult{}, fmt.Errorf("load window reports: %w", err)
	}

	outcome := s.consensus.Evaluate(in.BusID, b.RouteID, windowReports, now)

	// Penalize detected outliers.
	if len(outcome.OutlierReportIDs) > 0 {
		_ = s.reports.MarkOutliers(ctx, outcome.OutlierReportIDs, windowSince)
		for _, devID := range outcome.OutlierDeviceIDs {
			s.recordMetric("outlier", "cluster_outlier")
			if dt, err := s.devices.GetTrust(ctx, devID); err == nil {
				updated, autoBan := s.trust.ApplyOutlierPenalty(dt, now)
				_ = s.devices.UpdateTrust(ctx, updated)
				if autoBan {
					s.applyAutoBan(ctx, devID, now, "repeated spatial outlier location reports")
				}
			}
		}
	}

	// Update trust for current reporter if it was an inlier.
	isInlier := false
	for _, id := range outcome.InlierDeviceIDs {
		if id == in.DeviceID {
			isInlier = true
			break
		}
	}
	if isInlier {
		var updated device.Trust
		if outcome.ConsensusReached {
			updated = s.trust.ApplyConsensusAgreement(trustRec, now)
		} else {
			updated = s.trust.ApplyValidSolo(trustRec, now)
		}
		_ = s.devices.UpdateTrust(ctx, updated)
	}

	if !outcome.ShouldPublish {
		return ReportResult{
			Accepted:         true,
			PublicationState: location.StateProvisional,
			ReceivedAt:       now,
		}, nil
	}

	if err := s.liveStore.Set(ctx, outcome.Position, 5*time.Minute); err != nil {
		return ReportResult{}, fmt.Errorf("cache live position: %w", err)
	}
	s.broadcastPosition(ctx, outcome.Position)

	return ReportResult{
		Accepted:         true,
		PublicationState: location.StatePublished,
		ReceivedAt:       now,
	}, nil
}

func (s *LocationService) GetLatestPosition(ctx context.Context, busID uuid.UUID) (location.PublishedPosition, error) {
	return s.liveStore.Get(ctx, busID)
}

func (s *LocationService) validateKinematics(
	lat, lng float64,
	proj postgres.RouteProjection,
	recent []location.Report,
	now time.Time,
) (float64, location.RejectionReason) {
	if len(recent) == 0 {
		return 0, location.RejectNone
	}

	prev := recent[0]
	dt := now.Sub(prev.ReceivedAt).Seconds()
	if dt <= 0 {
		return 0, location.RejectImplausibleMovement
	}

	distM := HaversineMeters(prev.Lat, prev.Lng, lat, lng)
	speedMPS := distM / dt
	maxSpeedMPS := s.cfg.MaxSpeedKMH / 3.6
	if speedMPS > maxSpeedMPS {
		return speedMPS, location.RejectExcessiveSpeed
	}

	// Check forward progress along route (allow 50 m GPS jitter backward).
	deltaAlongM := (proj.RouteFraction - prev.RouteFraction) * proj.RouteLengthM
	if deltaAlongM < -50.0 {
		return speedMPS, location.RejectImplausibleMovement
	}

	// Reject stationary devices over >= 90s (180s grace when near a known stop).
	if len(recent) >= 2 {
		oldest := recent[len(recent)-1]
		spanSec := now.Sub(oldest.ReceivedAt).Seconds()
		dwellLimit := 90.0
		if proj.NearStop {
			dwellLimit = 180.0
		}
		netProgressM := (proj.RouteFraction - oldest.RouteFraction) * proj.RouteLengthM
		if spanSec >= dwellLimit && netProgressM < 15.0 {
			return speedMPS, location.RejectImplausibleMovement
		}
	}

	// Reject rapid back-and-forth oscillation (jumping around).
	if len(recent) >= 2 {
		d1 := (recent[0].RouteFraction - recent[1].RouteFraction) * proj.RouteLengthM
		d2 := deltaAlongM
		if math.Abs(d1) > 40 && math.Abs(d2) > 40 && (d1*d2 < 0) {
			return speedMPS, location.RejectImplausibleMovement
		}
	}

	return speedMPS, location.RejectNone
}

func (s *LocationService) rejectReport(
	ctx context.Context,
	in ReportInput,
	trustRec device.Trust,
	now time.Time,
	impliedSpeedMPS, routeFraction float64,
	reason location.RejectionReason,
) (ReportResult, error) {
	rep := location.Report{
		BusID:           in.BusID,
		DeviceID:        in.DeviceID,
		Lat:             in.Lat,
		Lng:             in.Lng,
		AccuracyM:       in.AccuracyM,
		ImpliedSpeedMPS: impliedSpeedMPS,
		RouteFraction:   routeFraction,
		ClientTimestamp: in.ClientTimestamp,
		ReceivedAt:      now,
		IPHash:          in.IPHash,
		Valid:           false,
		RejectionReason: reason,
	}
	_, _ = s.reports.InsertReport(ctx, rep)

	updated, autoBan := s.trust.ApplyInvalidPenalty(trustRec, now)
	_ = s.devices.UpdateTrust(ctx, updated)
	if autoBan {
		s.applyAutoBan(ctx, in.DeviceID, now, "repeated invalid location reports")
	}
	s.recordMetric("rejected", string(reason))

	return ReportResult{
		Accepted:        false,
		RejectionReason: reason,
		ReceivedAt:      now,
	}, fmt.Errorf("%w: %s", domain.ErrValidation, reason)
}

func (s *LocationService) applyAutoBan(ctx context.Context, deviceID uuid.UUID, now time.Time, reason string) {
	exp := now.Add(24 * time.Hour)
	_, _ = s.bans.CreateBan(ctx, user.Ban{
		TargetType: "device",
		TargetID:   deviceID,
		Reason:     reason,
		ExpiresAt:  &exp,
	}, nil)
}

func (s *LocationService) broadcastPosition(ctx context.Context, pos location.PublishedPosition) {
	if s.pub == nil {
		return
	}
	envelope := struct {
		Type string `json:"type"`
		location.PublishedPosition
	}{
		Type:              "bus_position",
		PublishedPosition: pos,
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return
	}
	_ = s.pub.Publish(ctx, "bus:"+pos.BusID.String(), payload)
	_ = s.pub.Publish(ctx, "route:"+pos.RouteID.String(), payload)
}

func (s *LocationService) recordMetric(outcome, reason string) {
	if s.metrics != nil {
		s.metrics.LocationReports.WithLabelValues(outcome, reason).Inc()
	}
}

// Helper to distinguish validation rejection from unexpected errors in handlers.
func IsValidationError(err error) bool {
	return errors.Is(err, domain.ErrValidation)
}