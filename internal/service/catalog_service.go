package service

import (
	"context"
	"fmt"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/bus"
	"github.com/bus-tracker/api/internal/domain/route"
	"github.com/bus-tracker/api/internal/domain/stop"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/google/uuid"
)

const maxStopRouteDistanceM = 150.0

type CatalogStore interface {
	HasDuplicateRouteNearby(ctx context.Context, normalizedName string, start, end route.Coord, radiusM float64) (bool, error)
	CreateRoute(ctx context.Context, rt route.Route) (route.Route, error)
	GetRouteByID(ctx context.Context, id uuid.UUID, activeStopsOnly bool) (route.Route, error)
	ListRoutes(ctx context.Context, status domain.Status, limit, offset int) ([]route.Route, error)
	UpdateRoute(ctx context.Context, rt route.Route) error

	IsPointNearRoute(ctx context.Context, routeID uuid.UUID, lat, lng, radiusM float64) (bool, error)
	HasDuplicateStopNearby(ctx context.Context, routeID uuid.UUID, normalizedName string, lat, lng, radiusM float64) (bool, error)
	CreateStop(ctx context.Context, s stop.Stop) (stop.Stop, error)
	GetStopByID(ctx context.Context, id uuid.UUID) (stop.Stop, error)
	UpdateStop(ctx context.Context, s stop.Stop) error

	CreateBus(ctx context.Context, b bus.Bus) (bus.Bus, error)
	GetBusByID(ctx context.Context, id uuid.UUID) (bus.Bus, error)
	ListBusesByRoute(ctx context.Context, routeID uuid.UUID, status domain.Status) ([]bus.Bus, error)
	UpdateBus(ctx context.Context, b bus.Bus) error
}

type CatalogBanStore interface {
	IsBanned(ctx context.Context, targetType string, targetID uuid.UUID) (bool, error)
}

type CatalogService struct {
	store CatalogStore
	bans  CatalogBanStore
}

func NewCatalogService(store CatalogStore, bans CatalogBanStore) *CatalogService {
	return &CatalogService{store: store, bans: bans}
}

func (s *CatalogService) ensureActorNotBanned(ctx context.Context, actorID uuid.UUID) error {
	if s.bans == nil {
		return nil
	}
	banned, err := s.bans.IsBanned(ctx, "user", actorID)
	if err != nil {
		return err
	}
	if banned {
		return domain.ErrBanned
	}
	return nil
}

func (s *CatalogService) CreateRoute(ctx context.Context, actorID uuid.UUID, code, name string, path []route.Coord) (route.Route, error) {
	if err := s.ensureActorNotBanned(ctx, actorID); err != nil {
		return route.Route{}, err
	}
	cleanCode, _, err := SanitizeText(code, 1, 32)
	if err != nil {
		return route.Route{}, fmt.Errorf("route code: %w", err)
	}
	cleanName, normName, err := SanitizeText(name, 2, 120)
	if err != nil {
		return route.Route{}, fmt.Errorf("route name: %w", err)
	}
	if len(path) < 2 || len(path) > 2000 {
		return route.Route{}, fmt.Errorf("%w: route path requires 2 to 2000 coordinates", domain.ErrValidation)
	}
	for _, pt := range path {
		if pt.Lat < -90 || pt.Lat > 90 || pt.Lng < -180 || pt.Lng > 180 {
			return route.Route{}, fmt.Errorf("%w: invalid coordinate in route path", domain.ErrValidation)
		}
	}

	dup, err := s.store.HasDuplicateRouteNearby(ctx, normName, path[0], path[len(path)-1], 250.0)
	if err != nil {
		return route.Route{}, err
	}
	if dup {
		return route.Route{}, domain.ErrDuplicateNearby
	}

	return s.store.CreateRoute(ctx, route.Route{
		Code:            cleanCode,
		Name:            cleanName,
		NormalizedName:  normName,
		Path:            path,
		CreatedByUserID: actorID,
	})
}

func (s *CatalogService) UpdateRoute(ctx context.Context, routeID, actorID uuid.UUID, actorRole user.Role, code, name string) (route.Route, error) {
	if err := s.ensureActorNotBanned(ctx, actorID); err != nil {
		return route.Route{}, err
	}
	rt, err := s.store.GetRouteByID(ctx, routeID, true)
	if err != nil {
		return route.Route{}, err
	}
	if !canMutateCatalogItem(rt.CreatedByUserID, rt.Status, actorID, actorRole) {
		return route.Route{}, domain.ErrForbidden
	}
	cleanCode, _, err := SanitizeText(code, 1, 32)
	if err != nil {
		return route.Route{}, err
	}
	cleanName, normName, err := SanitizeText(name, 2, 120)
	if err != nil {
		return route.Route{}, err
	}
	rt.Code = cleanCode
	rt.Name = cleanName
	rt.NormalizedName = normName
	if err := s.store.UpdateRoute(ctx, rt); err != nil {
		return route.Route{}, err
	}
	return rt, nil
}

func (s *CatalogService) AddStop(ctx context.Context, routeID, actorID uuid.UUID, name string, lat, lng float64, seqOrder int) (stop.Stop, error) {
	if err := s.ensureActorNotBanned(ctx, actorID); err != nil {
		return stop.Stop{}, err
	}
	rt, err := s.store.GetRouteByID(ctx, routeID, true)
	if err != nil {
		return stop.Stop{}, err
	}
	if rt.Status == domain.StatusRejected {
		return stop.Stop{}, fmt.Errorf("%w: cannot add stop to a rejected route", domain.ErrValidation)
	}
	cleanName, normName, err := SanitizeText(name, 2, 120)
	if err != nil {
		return stop.Stop{}, err
	}
	if lat < -90 || lat > 90 || lng < -180 || lng > 180 || seqOrder < 0 {
		return stop.Stop{}, domain.ErrValidation
	}
	near, err := s.store.IsPointNearRoute(ctx, routeID, lat, lng, maxStopRouteDistanceM)
	if err != nil {
		return stop.Stop{}, err
	}
	if !near {
		return stop.Stop{}, fmt.Errorf("%w: stop must be within %.0fm of route path", domain.ErrValidation, maxStopRouteDistanceM)
	}
	dup, err := s.store.HasDuplicateStopNearby(ctx, routeID, normName, lat, lng, 100.0)
	if err != nil {
		return stop.Stop{}, err
	}
	if dup {
		return stop.Stop{}, domain.ErrDuplicateNearby
	}
	return s.store.CreateStop(ctx, stop.Stop{
		RouteID:         routeID,
		Name:            cleanName,
		NormalizedName:  normName,
		Lat:             lat,
		Lng:             lng,
		SequenceOrder:   seqOrder,
		CreatedByUserID: actorID,
	})
}

func (s *CatalogService) UpdateStop(ctx context.Context, stopID, actorID uuid.UUID, actorRole user.Role, name string, lat, lng float64, seqOrder int) (stop.Stop, error) {
	if err := s.ensureActorNotBanned(ctx, actorID); err != nil {
		return stop.Stop{}, err
	}
	st, err := s.store.GetStopByID(ctx, stopID)
	if err != nil {
		return stop.Stop{}, err
	}
	if !canMutateCatalogItem(st.CreatedByUserID, st.Status, actorID, actorRole) {
		return stop.Stop{}, domain.ErrForbidden
	}
	cleanName, normName, err := SanitizeText(name, 2, 120)
	if err != nil {
		return stop.Stop{}, err
	}
	if lat < -90 || lat > 90 || lng < -180 || lng > 180 || seqOrder < 0 {
		return stop.Stop{}, domain.ErrValidation
	}
	near, err := s.store.IsPointNearRoute(ctx, st.RouteID, lat, lng, maxStopRouteDistanceM)
	if err != nil {
		return stop.Stop{}, err
	}
	if !near {
		return stop.Stop{}, fmt.Errorf("%w: stop must be within %.0fm of route path", domain.ErrValidation, maxStopRouteDistanceM)
	}
	st.Name = cleanName
	st.NormalizedName = normName
	st.Lat = lat
	st.Lng = lng
	st.SequenceOrder = seqOrder
	if err := s.store.UpdateStop(ctx, st); err != nil {
		return stop.Stop{}, err
	}
	return st, nil
}

func (s *CatalogService) CreateBus(ctx context.Context, routeID, actorID uuid.UUID, label string) (bus.Bus, error) {
	if err := s.ensureActorNotBanned(ctx, actorID); err != nil {
		return bus.Bus{}, err
	}
	rt, err := s.store.GetRouteByID(ctx, routeID, true)
	if err != nil {
		return bus.Bus{}, err
	}
	if rt.Status == domain.StatusRejected {
		return bus.Bus{}, fmt.Errorf("%w: cannot add bus to a rejected route", domain.ErrValidation)
	}
	cleanLabel, normLabel, err := SanitizeText(label, 1, 64)
	if err != nil {
		return bus.Bus{}, err
	}
	return s.store.CreateBus(ctx, bus.Bus{
		RouteID:         routeID,
		Label:           cleanLabel,
		NormalizedLabel: normLabel,
		CreatedByUserID: actorID,
	})
}

func (s *CatalogService) UpdateBus(ctx context.Context, busID, actorID uuid.UUID, actorRole user.Role, label string) (bus.Bus, error) {
	if err := s.ensureActorNotBanned(ctx, actorID); err != nil {
		return bus.Bus{}, err
	}
	b, err := s.store.GetBusByID(ctx, busID)
	if err != nil {
		return bus.Bus{}, err
	}
	if !canMutateCatalogItem(b.CreatedByUserID, b.Status, actorID, actorRole) {
		return bus.Bus{}, domain.ErrForbidden
	}
	cleanLabel, normLabel, err := SanitizeText(label, 1, 64)
	if err != nil {
		return bus.Bus{}, err
	}
	b.Label = cleanLabel
	b.NormalizedLabel = normLabel
	if err := s.store.UpdateBus(ctx, b); err != nil {
		return bus.Bus{}, err
	}
	return b, nil
}

func (s *CatalogService) GetRoute(ctx context.Context, id uuid.UUID, includePendingStops bool) (route.Route, error) {
	return s.store.GetRouteByID(ctx, id, !includePendingStops)
}

func (s *CatalogService) ListRoutes(ctx context.Context, status domain.Status, limit, offset int) ([]route.Route, error) {
	if status == "" {
		status = domain.StatusActive
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return s.store.ListRoutes(ctx, status, limit, offset)
}

func (s *CatalogService) GetBus(ctx context.Context, id uuid.UUID) (bus.Bus, error) {
	return s.store.GetBusByID(ctx, id)
}

func (s *CatalogService) ListBusesByRoute(ctx context.Context, routeID uuid.UUID, status domain.Status) ([]bus.Bus, error) {
	if status == "" {
		status = domain.StatusActive
	}
	return s.store.ListBusesByRoute(ctx, routeID, status)
}

// Ownership check: moderators/admins may edit any item; verified users only their own pending items.
func canMutateCatalogItem(ownerID uuid.UUID, status domain.Status, actorID uuid.UUID, actorRole user.Role) bool {
	if actorRole.IsModeratorOrAdmin() {
		return true
	}
	return ownerID == actorID && status == domain.StatusPending
}
