package service

import (
	"context"
	"errors"
	"testing"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/bus"
	"github.com/bus-tracker/api/internal/domain/route"
	"github.com/bus-tracker/api/internal/domain/stop"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/google/uuid"
)

type fakeCatalogStore struct {
	route           route.Route
	stop            stop.Stop
	bus             bus.Bus
	nearRoute       bool
	lastActiveOnly  bool
}

func (f *fakeCatalogStore) HasDuplicateRouteNearby(_ context.Context, _ string, _, _ route.Coord, _ float64) (bool, error) {
	return false, nil
}
func (f *fakeCatalogStore) CreateRoute(_ context.Context, rt route.Route) (route.Route, error) {
	rt.ID = uuid.New()
	rt.Status = domain.StatusPending
	return rt, nil
}
func (f *fakeCatalogStore) GetRouteByID(_ context.Context, _ uuid.UUID, activeStopsOnly bool) (route.Route, error) {
	f.lastActiveOnly = activeStopsOnly
	return f.route, nil
}
func (f *fakeCatalogStore) ListRoutes(_ context.Context, _ domain.Status, _, _ int) ([]route.Route, error) {
	return nil, nil
}
func (f *fakeCatalogStore) UpdateRoute(_ context.Context, _ route.Route) error { return nil }
func (f *fakeCatalogStore) IsPointNearRoute(_ context.Context, _ uuid.UUID, _, _, _ float64) (bool, error) {
	return f.nearRoute, nil
}
func (f *fakeCatalogStore) HasDuplicateStopNearby(_ context.Context, _ uuid.UUID, _ string, _, _, _ float64) (bool, error) {
	return false, nil
}
func (f *fakeCatalogStore) CreateStop(_ context.Context, s stop.Stop) (stop.Stop, error) {
	s.ID = uuid.New()
	s.Status = domain.StatusPending
	return s, nil
}
func (f *fakeCatalogStore) GetStopByID(_ context.Context, _ uuid.UUID) (stop.Stop, error) {
	return f.stop, nil
}
func (f *fakeCatalogStore) UpdateStop(_ context.Context, _ stop.Stop) error { return nil }
func (f *fakeCatalogStore) CreateBus(_ context.Context, b bus.Bus) (bus.Bus, error) {
	b.ID = uuid.New()
	b.Status = domain.StatusPending
	return b, nil
}
func (f *fakeCatalogStore) GetBusByID(_ context.Context, _ uuid.UUID) (bus.Bus, error) {
	return f.bus, nil
}
func (f *fakeCatalogStore) ListBusesByRoute(_ context.Context, _ uuid.UUID, _ domain.Status) ([]bus.Bus, error) {
	return nil, nil
}
func (f *fakeCatalogStore) UpdateBus(_ context.Context, _ bus.Bus) error { return nil }

type fakeBanStore struct {
	banned map[uuid.UUID]bool
}

func (f fakeBanStore) IsBanned(_ context.Context, targetType string, targetID uuid.UUID) (bool, error) {
	if targetType != "user" {
		return false, nil
	}
	return f.banned[targetID], nil
}

func TestCatalogSecurityHardening(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	routeID := uuid.New()
	stopID := uuid.New()
	busID := uuid.New()

	t.Run("banned user is blocked from all catalog writes", func(t *testing.T) {
		st := &fakeCatalogStore{
			route:     route.Route{ID: routeID, Status: domain.StatusPending, CreatedByUserID: userID},
			stop:      stop.Stop{ID: stopID, RouteID: routeID, Status: domain.StatusPending, CreatedByUserID: userID},
			bus:       bus.Bus{ID: busID, RouteID: routeID, Status: domain.StatusPending, CreatedByUserID: userID},
			nearRoute: true,
		}
		svc := NewCatalogService(st, fakeBanStore{banned: map[uuid.UUID]bool{userID: true}})

		if _, err := svc.CreateRoute(ctx, userID, "500D", "Silk Board", []route.Coord{{Lng: 77.6, Lat: 12.9}, {Lng: 77.61, Lat: 12.91}}); !errors.Is(err, domain.ErrBanned) {
			t.Fatalf("expected ErrBanned on CreateRoute, got %v", err)
		}
		if _, err := svc.AddStop(ctx, routeID, userID, "Stop A", 12.9, 77.6, 1); !errors.Is(err, domain.ErrBanned) {
			t.Fatalf("expected ErrBanned on AddStop, got %v", err)
		}
		if _, err := svc.CreateBus(ctx, routeID, userID, "KA-01-F-1000"); !errors.Is(err, domain.ErrBanned) {
			t.Fatalf("expected ErrBanned on CreateBus, got %v", err)
		}
		if _, err := svc.UpdateStop(ctx, stopID, userID, user.RoleVerifiedUser, "Stop B", 12.9, 77.6, 1); !errors.Is(err, domain.ErrBanned) {
			t.Fatalf("expected ErrBanned on UpdateStop, got %v", err)
		}
	})

	t.Run("rejects off-corridor stop on AddStop and UpdateStop", func(t *testing.T) {
		st := &fakeCatalogStore{
			route:     route.Route{ID: routeID, Status: domain.StatusActive, CreatedByUserID: userID},
			stop:      stop.Stop{ID: stopID, RouteID: routeID, Status: domain.StatusPending, CreatedByUserID: userID},
			nearRoute: false,
		}
		svc := NewCatalogService(st, fakeBanStore{})

		if _, err := svc.AddStop(ctx, routeID, userID, "Far Stop", 13.5, 77.9, 1); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("expected ErrValidation for off-corridor AddStop, got %v", err)
		}
		if _, err := svc.UpdateStop(ctx, stopID, userID, user.RoleVerifiedUser, "Far Stop", 13.5, 77.9, 1); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("expected ErrValidation for off-corridor UpdateStop, got %v", err)
		}
	})

	t.Run("rejects adding stop or bus to a rejected route", func(t *testing.T) {
		st := &fakeCatalogStore{
			route:     route.Route{ID: routeID, Status: domain.StatusRejected, CreatedByUserID: userID},
			nearRoute: true,
		}
		svc := NewCatalogService(st, fakeBanStore{})

		if _, err := svc.AddStop(ctx, routeID, userID, "Stop A", 12.9, 77.6, 1); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("expected ErrValidation for AddStop on rejected route, got %v", err)
		}
		if _, err := svc.CreateBus(ctx, routeID, userID, "KA-01-F-1000"); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("expected ErrValidation for CreateBus on rejected route, got %v", err)
		}
	})

	t.Run("GetRoute hides pending stops by default and allows opt-in for moderators", func(t *testing.T) {
		st := &fakeCatalogStore{route: route.Route{ID: routeID, Status: domain.StatusActive}}
		svc := NewCatalogService(st, fakeBanStore{})

		if _, err := svc.GetRoute(ctx, routeID, false); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !st.lastActiveOnly {
			t.Fatal("expected activeStopsOnly=true when includePendingStops=false")
		}

		if _, err := svc.GetRoute(ctx, routeID, true); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if st.lastActiveOnly {
			t.Fatal("expected activeStopsOnly=false when includePendingStops=true")
		}
	})
}
