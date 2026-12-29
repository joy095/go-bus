package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/bus-tracker/api/internal/platform/metrics"
)

type PartitionManager interface {
	EnsurePartitions(ctx context.Context, daysAhead int) error
	PurgePartitionsOlderThan(ctx context.Context, retentionDays int) (int, error)
}

type TierCounter interface {
	CountByTier(ctx context.Context) (map[device.Tier]int64, error)
}

type GeoBBox struct {
	MinLat float64
	MaxLat float64
	MinLng float64
	MaxLng float64
}

type MaintenanceWorker struct {
	partitions    PartitionManager
	tierCounter   TierCounter
	retentionDays int
	metrics       *metrics.Registry
	log           *slog.Logger
}

func NewMaintenanceWorker(
	partitions PartitionManager,
	tierCounter TierCounter,
	retentionDays int,
	m *metrics.Registry,
	log *slog.Logger,
) *MaintenanceWorker {
	return &MaintenanceWorker{
		partitions:    partitions,
		tierCounter:   tierCounter,
		retentionDays: retentionDays,
		metrics:       m,
		log:           log,
	}
}

func (s *LocationService) ListLivePositions(ctx context.Context, bbox *GeoBBox, limit int) ([]location.PublishedPosition, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	all, err := s.liveStore.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]location.PublishedPosition, 0, min(limit, len(all)))
	for _, pos := range all {
		if bbox != nil && (pos.Lat < bbox.MinLat || pos.Lat > bbox.MaxLat || pos.Lng < bbox.MinLng || pos.Lng > bbox.MaxLng) {
			continue
		}
		out = append(out, pos)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// Run executes partition management, raw report purging, and tier-metric updates until ctx is canceled.
func (w *MaintenanceWorker) Run(ctx context.Context) {
	w.runOnce(ctx)

	partTicker := time.NewTicker(6 * time.Hour)
	tierTicker := time.NewTicker(1 * time.Minute)
	defer partTicker.Stop()
	defer tierTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-partTicker.C:
			w.runPartitions(ctx)
		case <-tierTicker.C:
			w.refreshTierMetrics(ctx)
		}
	}
}

func (w *MaintenanceWorker) runOnce(ctx context.Context) {
	w.runPartitions(ctx)
	w.refreshTierMetrics(ctx)
}

func (w *MaintenanceWorker) runPartitions(ctx context.Context) {
	if err := w.partitions.EnsurePartitions(ctx, 3); err != nil {
		w.log.Error("ensure partitions failed", slog.String("error", err.Error()))
	}
	dropped, err := w.partitions.PurgePartitionsOlderThan(ctx, w.retentionDays)
	if err != nil {
		w.log.Error("purge old location partitions failed", slog.String("error", err.Error()))
	} else if dropped > 0 {
		w.log.Info("purged expired location partitions", slog.Int("dropped", dropped))
	}
}

func (w *MaintenanceWorker) refreshTierMetrics(ctx context.Context) {
	if w.metrics == nil || w.tierCounter == nil {
		return
	}
	counts, err := w.tierCounter.CountByTier(ctx)
	if err != nil {
		w.log.Error("refresh tier metrics failed", slog.String("error", err.Error()))
		return
	}
	for tier, cnt := range counts {
		w.metrics.DevicesByTier.WithLabelValues(string(tier)).Set(float64(cnt))
	}
}