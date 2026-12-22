package service

import (
	"math"
	"sort"
	"time"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/google/uuid"
)

type ConsensusOutcome struct {
	ShouldPublish     bool
	Position          location.PublishedPosition
	InlierDeviceIDs   []uuid.UUID
	OutlierReportIDs  []uuid.UUID
	OutlierDeviceIDs  []uuid.UUID
	ConsensusReached  bool
}

type ConsensusEngine struct {
	cfg config.TrustConfig
}

func NewConsensusEngine(cfg config.TrustConfig) *ConsensusEngine {
	return &ConsensusEngine{cfg: cfg}
}

// Evaluate computes the Sybil-capped, outlier-filtered, trust-weighted spatial median for a bus.
func (e *ConsensusEngine) Evaluate(busID, routeID uuid.UUID, reports []location.WindowReport, now time.Time) ConsensusOutcome {
	if len(reports) == 0 {
		return ConsensusOutcome{}
	}

	// 1. Sybil IP cap: retain at most MaxDevicesPerIP (default 2) highest-trust devices per IP hash.
	capped := e.capPerIP(reports)
	if len(capped) == 0 {
		return ConsensusOutcome{}
	}

	// 2. Initial trust-weighted spatial median (Weiszfeld's algorithm).
	initLat, initLng := weightedSpatialMedian(capped)

	// 3. Cluster-based outlier rejection: separate inliers vs reports further than OutlierDistanceM.
	var inliers, outliers []location.WindowReport
	var inlierWeight, outlierWeight float64
	for _, r := range capped {
		w := reportWeight(r)
		if HaversineMeters(r.Lat, r.Lng, initLat, initLng) <= e.cfg.OutlierDistanceM {
			inliers = append(inliers, r)
			inlierWeight += w
		} else {
			outliers = append(outliers, r)
			outlierWeight += w
		}
	}

	// Only reject outliers if the remaining inlier cluster holds >= outlier total trust weight.
	if len(inliers) == 0 || outlierWeight > inlierWeight {
		inliers = capped
		outliers = nil
	}

	// 4. Final trust-weighted spatial median on inliers.
	finalLat, finalLng := weightedSpatialMedian(inliers)

	// Inspect tiers & shadow cluster agreement (within ShadowRadiusM of final median).
	hasEstablishedOrTrusted := false
	trustedCount := 0
	agreeingCount := 0
	var weightedFrac, weightedSpeed, weightSum float64
	inlierDevIDs := make([]uuid.UUID, 0, len(inliers))

	for _, r := range inliers {
		if r.DeviceTier == device.TierEstablished || r.DeviceTier == device.TierTrusted {
			hasEstablishedOrTrusted = true
		}
		if r.DeviceTier == device.TierTrusted {
			trustedCount++
		}
		if HaversineMeters(r.Lat, r.Lng, finalLat, finalLng) <= e.cfg.ShadowRadiusM {
			agreeingCount++
		}
		w := reportWeight(r)
		weightedFrac += r.RouteFraction * w
		weightedSpeed += r.ImpliedSpeedMPS * w
		weightSum += w
		inlierDevIDs = append(inlierDevIDs, r.DeviceID)
	}

	outlierReportIDs := make([]uuid.UUID, 0, len(outliers))
	outlierDeviceIDs := make([]uuid.UUID, 0, len(outliers))
	for _, o := range outliers {
		outlierReportIDs = append(outlierReportIDs, o.ID)
		outlierDeviceIDs = append(outlierDeviceIDs, o.DeviceID)
	}

	// 5. Publication rule:
	// - new-only devices require at least ShadowQuorum (default 3) distinct agreeing devices within ShadowRadiusM.
	// - established/trusted devices may publish alone (marked low_confidence if sole reporter).
	if !hasEstablishedOrTrusted && agreeingCount < e.cfg.ShadowQuorum {
		return ConsensusOutcome{
			ShouldPublish:    false,
			OutlierReportIDs: outlierReportIDs,
			OutlierDeviceIDs: outlierDeviceIDs,
		}
	}

	conf := location.ConfidenceNormal
	switch {
	case len(inliers) == 1:
		conf = location.ConfidenceLow
	case trustedCount >= 2:
		conf = location.ConfidenceHigh
	}

	pos := location.PublishedPosition{
		BusID:         busID,
		RouteID:       routeID,
		Lat:           finalLat,
		Lng:           finalLng,
		SpeedMPS:      weightedSpeed / weightSum,
		RouteFraction: weightedFrac / weightSum,
		Confidence:    conf,
		ReporterCount: len(inliers),
		UpdatedAt:     now.UTC(),
	}

	return ConsensusOutcome{
		ShouldPublish:    true,
		Position:         pos,
		InlierDeviceIDs:  inlierDevIDs,
		OutlierReportIDs: outlierReportIDs,
		OutlierDeviceIDs: outlierDeviceIDs,
		ConsensusReached: agreeingCount >= 2,
	}
}

func (e *ConsensusEngine) capPerIP(reports []location.WindowReport) []location.WindowReport {
	byIP := make(map[string][]location.WindowReport)
	for _, r := range reports {
		byIP[r.IPHash] = append(byIP[r.IPHash], r)
	}
	out := make([]location.WindowReport, 0, len(reports))
	for _, group := range byIP {
		sort.Slice(group, func(i, j int) bool {
			if group[i].TrustScore != group[j].TrustScore {
				return group[i].TrustScore > group[j].TrustScore
			}
			return group[i].ReceivedAt.After(group[j].ReceivedAt)
		})
		limit := e.cfg.MaxDevicesPerIP
		if len(group) < limit {
			limit = len(group)
		}
		out = append(out, group[:limit]...)
	}
	return out
}

func reportWeight(r location.WindowReport) float64 {
	if r.TrustScore < 0.05 {
		return 0.05
	}
	return r.TrustScore
}

// weightedSpatialMedian computes the geometric median using Weiszfeld's iterative method
// in a local equirectangular tangent plane centered at the weighted centroid.
func weightedSpatialMedian(reports []location.WindowReport) (float64, float64) {
	if len(reports) == 1 {
		return reports[0].Lat, reports[0].Lng
	}
	var lat0, lng0, totalW float64
	for _, r := range reports {
		w := reportWeight(r)
		lat0 += r.Lat * w
		lng0 += r.Lng * w
		totalW += w
	}
	lat0 /= totalW
	lng0 /= totalW

	cosLat := math.Cos(lat0 * math.Pi / 180.0)
	if math.Abs(cosLat) < 1e-6 {
		cosLat = 1e-6
	}

	const metersPerDegLat = 111320.0
	type pt struct {
		x, y, w float64
	}
	pts := make([]pt, len(reports))
	for i, r := range reports {
		pts[i] = pt{
			x: (r.Lng - lng0) * metersPerDegLat * cosLat,
			y: (r.Lat - lat0) * metersPerDegLat,
			w: reportWeight(r),
		}
	}

	mx, my := 0.0, 0.0
	for iter := 0; iter < 30; iter++ {
		var numX, numY, denom float64
		coincident := false
		for _, p := range pts {
			dx := mx - p.x
			dy := my - p.y
			dist := math.Hypot(dx, dy)
			if dist < 1e-4 {
				// Point coincides with current estimate; handle smoothly with epsilon.
				dist = 1e-4
				coincident = true
			}
			inv := p.w / dist
			numX += p.x * inv
			numY += p.y * inv
			denom += inv
		}
		if denom == 0 {
			break
		}
		nx, ny := numX/denom, numY/denom
		shift := math.Hypot(nx-mx, ny-my)
		mx, my = nx, ny
		if shift < 0.05 || (coincident && shift < 0.5) {
			break
		}
	}

	outLat := lat0 + my/metersPerDegLat
	outLng := lng0 + mx/(metersPerDegLat*cosLat)
	return outLat, outLng
}

// HaversineMeters returns geodesic distance in meters between two WGS84 coordinates.
func HaversineMeters(lat1, lng1, lat2, lng2 float64) float64 {
	const earthR = 6371000.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLng := (lng2 - lng1) * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180.0)*math.Cos(lat2*math.Pi/180.0)*
			math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * earthR * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}