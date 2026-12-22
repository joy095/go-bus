package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/google/uuid"
)

func defaultTrustCfg() config.TrustConfig {
	return config.TrustConfig{
		MaxRouteDistanceM:    50,
		MaxAccuracyM:         50,
		MaxSpeedKMH:          120,
		ShadowQuorum:         3,
		ShadowRadiusM:        100,
		ConsensusWindow:      30 * time.Second,
		MaxDevicesPerIP:      2,
		MaxReportingPerBusIP: 3,
		OutlierDistanceM:     150,
	}
}

func TestConsensusNewDevicesShadowQuorumAndSoloEstablished(t *testing.T) {
	eng := NewConsensusEngine(defaultTrustCfg())
	busID, routeID := uuid.New(), uuid.New()
	now := time.Now().UTC()

	// 2 new devices from distinct IPs -> below M=3 shadow quorum -> must NOT publish.
	twoNew := []location.WindowReport{
		{Report: location.Report{ID: uuid.New(), BusID: busID, DeviceID: uuid.New(), Lat: 12.9716, Lng: 77.5946, IPHash: "ip1", ReceivedAt: now}, TrustScore: 0.10, DeviceTier: device.TierNew},
		{Report: location.Report{ID: uuid.New(), BusID: busID, DeviceID: uuid.New(), Lat: 12.9717, Lng: 77.5946, IPHash: "ip2", ReceivedAt: now}, TrustScore: 0.10, DeviceTier: device.TierNew},
	}
	out := eng.Evaluate(busID, routeID, twoNew, now)
	if out.ShouldPublish {
		t.Fatal("2 new devices must remain provisional (shadow)")
	}

	// 3rd new device from a distinct IP within 100m -> publishes.
	threeNew := append(twoNew, location.WindowReport{
		Report:     location.Report{ID: uuid.New(), BusID: busID, DeviceID: uuid.New(), Lat: 12.97165, Lng: 77.59465, IPHash: "ip3", ReceivedAt: now},
		TrustScore: 0.10, DeviceTier: device.TierNew,
	})
	out = eng.Evaluate(busID, routeID, threeNew, now)
	if !out.ShouldPublish || out.Position.Confidence != location.ConfidenceNormal {
		t.Fatalf("expected publish with normal confidence for 3 agreeing new devices, got %+v", out)
	}

	// Single established device -> publishes alone with low_confidence.
	soloEst := []location.WindowReport{
		{Report: location.Report{ID: uuid.New(), BusID: busID, DeviceID: uuid.New(), Lat: 12.9716, Lng: 77.5946, IPHash: "ip9", ReceivedAt: now}, TrustScore: 0.55, DeviceTier: device.TierEstablished},
	}
	out = eng.Evaluate(busID, routeID, soloEst, now)
	if !out.ShouldPublish || out.Position.Confidence != location.ConfidenceLow {
		t.Fatalf("expected solo established device to publish low_confidence, got %+v", out)
	}
}

// Attack Simulation: 50 new Sybil devices from a single IP sending fake coordinates
// must neither publish a phantom bus on their own nor move the published position
// established by legitimate reporters.
func TestAttackSimulation_SybilSwarmFromSingleIPCannotMoveBus(t *testing.T) {
	eng := NewConsensusEngine(defaultTrustCfg())
	busID, routeID := uuid.New(), uuid.New()
	now := time.Now().UTC()

	// True bus location vs attacker spoofed location (~2.2 km away along route).
	realLat, realLng := 12.9716, 77.5946
	fakeLat, fakeLng := 12.9916, 77.5946

	// Scenario A: 50 new devices from one attacker IP alone -> capped to 2 (< M=3) -> MUST NOT publish.
	var sybilOnly []location.WindowReport
	for i := 0; i < 50; i++ {
		sybilOnly = append(sybilOnly, location.WindowReport{
			Report: location.Report{
				ID:         uuid.New(),
				BusID:      busID,
				DeviceID:   uuid.New(),
				Lat:        fakeLat + float64(i)*1e-6,
				Lng:        fakeLng,
				IPHash:     "attacker-ip-hash",
				ReceivedAt: now,
			},
			TrustScore: 0.10,
			DeviceTier: device.TierNew,
		})
	}
	outA := eng.Evaluate(busID, routeID, sybilOnly, now)
	if outA.ShouldPublish {
		t.Fatalf("Sybil swarm from single IP should never meet shadow quorum; published %+v", outA.Position)
	}

	// Scenario B: 2 legitimate reporters (1 trusted, 1 established) + 50 Sybil new devices from one IP.
	// Sybil swarm is capped to 2 devices (total weight 0.20) vs legitimate total weight 1.40,
	// so attackers are rejected as cluster outliers and published position stays pinned to real location.
	combined := append([]location.WindowReport{
		{
			Report: location.Report{
				ID: uuid.New(), BusID: busID, DeviceID: uuid.New(),
				Lat: realLat, Lng: realLng, IPHash: "legit-ip-1", ReceivedAt: now,
			},
			TrustScore: 0.85,
			DeviceTier: device.TierTrusted,
		},
		{
			Report: location.Report{
				ID: uuid.New(), BusID: busID, DeviceID: uuid.New(),
				Lat: realLat + 0.00005, Lng: realLng + 0.00005, IPHash: "legit-ip-2", ReceivedAt: now,
			},
			TrustScore: 0.55,
			DeviceTier: device.TierEstablished,
		},
	}, sybilOnly...)

	outB := eng.Evaluate(busID, routeID, combined, now)
	if !outB.ShouldPublish {
		t.Fatal("legitimate bus position should still publish under Sybil attack")
	}

	driftM := HaversineMeters(realLat, realLng, outB.Position.Lat, outB.Position.Lng)
	if driftM > 20.0 {
		t.Fatalf("Sybil swarm moved published position by %.1fm (expected <= 20m); pos=%+v", driftM, outB.Position)
	}
	if len(outB.OutlierDeviceIDs) != 2 {
		t.Fatalf("expected the 2 IP-capped attacker devices to be flagged as outliers, got %d", len(outB.OutlierDeviceIDs))
	}
	if outB.Position.ReporterCount != 2 {
		t.Fatalf("expected ReporterCount=2 legitimate devices, got %d", outB.Position.ReporterCount)
	}
	_ = fmt.Sprintf("verified drift %.2fm under 50-device single-IP Sybil attack", driftM)
}