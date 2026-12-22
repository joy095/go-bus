package ws

import (
	"context"
	"sync"
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/platform/auth"
	"github.com/google/uuid"
)

type TicketClaims struct {
	SubjectType string    `json:"subject_type"` // "public" | "device" | "user"
	SubjectID   uuid.UUID `json:"subject_id"`
	Role        user.Role `json:"role"`
	Attested    bool      `json:"attested"`
	IPHash      string    `json:"ip_hash"`
}

// TicketStore issues and atomically consumes short-lived single-use WS tickets.
type TicketStore interface {
	Issue(ctx context.Context, claims TicketClaims, ttl time.Duration) (string, error)
	Consume(ctx context.Context, ticket string) (TicketClaims, error)
}

type memTicket struct {
	claims    TicketClaims
	expiresAt time.Time
}

type MemoryTicketStore struct {
	mu      sync.Mutex
	tickets map[string]memTicket
}

func NewMemoryTicketStore() *MemoryTicketStore {
	return &MemoryTicketStore{tickets: make(map[string]memTicket)}
}

func (s *MemoryTicketStore) Issue(_ context.Context, claims TicketClaims, ttl time.Duration) (string, error) {
	raw, err := auth.GenerateOpaqueToken(32)
	if err != nil {
		return "", err
	}
	hash := auth.HashToken(raw)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if len(s.tickets) > 10000 {
		for k, v := range s.tickets {
			if now.After(v.expiresAt) {
				delete(s.tickets, k)
			}
		}
	}
	s.tickets[hash] = memTicket{claims: claims, expiresAt: now.Add(ttl)}
	return raw, nil
}

func (s *MemoryTicketStore) Consume(_ context.Context, ticket string) (TicketClaims, error) {
	hash := auth.HashToken(ticket)

	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.tickets[hash]
	if !ok {
		return TicketClaims{}, domain.ErrUnauthorized
	}
	delete(s.tickets, hash)
	if time.Now().UTC().After(entry.expiresAt) {
		return TicketClaims{}, domain.ErrUnauthorized
	}
	return entry.claims, nil
}
