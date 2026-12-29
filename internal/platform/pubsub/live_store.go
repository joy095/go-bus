package pubsub

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/google/uuid"
)

// LivePositionStore caches the latest published anonymized bus position in memory.
type LivePositionStore interface {
	Set(ctx context.Context, pos location.PublishedPosition, ttl time.Duration) error
	Get(ctx context.Context, busID uuid.UUID) (location.PublishedPosition, error)
	ListAll(ctx context.Context) ([]location.PublishedPosition, error)
	Delete(ctx context.Context, busID uuid.UUID) error
}

type memPosEntry struct {
	pos       location.PublishedPosition
	expiresAt time.Time
}

type MemoryLivePositionStore struct {
	mu      sync.RWMutex
	entries map[uuid.UUID]memPosEntry
}

func NewMemoryLivePositionStore() *MemoryLivePositionStore {
	return &MemoryLivePositionStore{entries: make(map[uuid.UUID]memPosEntry)}
}

func (s *MemoryLivePositionStore) Set(_ context.Context, pos location.PublishedPosition, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[pos.BusID] = memPosEntry{pos: pos, expiresAt: time.Now().Add(ttl)}
	return nil
}

func (s *MemoryLivePositionStore) Get(_ context.Context, busID uuid.UUID) (location.PublishedPosition, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[busID]
	if !ok || time.Now().After(e.expiresAt) {
		return location.PublishedPosition{}, domain.ErrNotFound
	}
	return e.pos, nil
}

func (s *MemoryLivePositionStore) ListAll(_ context.Context) ([]location.PublishedPosition, error) {
	now := time.Now()
	s.mu.RLock()
	out := make([]location.PublishedPosition, 0, len(s.entries))
	for _, e := range s.entries {
		if !now.After(e.expiresAt) {
			out = append(out, e.pos)
		}
	}
	s.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func (s *MemoryLivePositionStore) Delete(_ context.Context, busID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, busID)
	return nil
}