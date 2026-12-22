package dto

import (
	"time"

	"github.com/bus-tracker/api/internal/domain/bus"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/bus-tracker/api/internal/domain/route"
	"github.com/bus-tracker/api/internal/domain/stop"
	"github.com/google/uuid"
)

type AuthTokenResponse struct {
	DeviceID     *uuid.UUID `json:"device_id,omitempty"`
	UserID       *uuid.UUID `json:"user_id,omitempty"`
	Role         string     `json:"role"`
	Tier         string     `json:"tier,omitempty"`
	Attested     bool       `json:"attested"`
	AccessToken  string     `json:"access_token"`
	ExpiresIn    int        `json:"expires_in"`
	RefreshToken string     `json:"refresh_token"`
}

type StopResponse struct {
	ID            uuid.UUID `json:"id"`
	RouteID       uuid.UUID `json:"route_id"`
	Name          string    `json:"name"`
	Lat           float64   `json:"lat"`
	Lng           float64   `json:"lng"`
	SequenceOrder int       `json:"sequence_order"`
	Status        string    `json:"status"`
}

type DestinationResponse struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	SequenceOrder int       `json:"sequence_order"`
}

type GeoLineString struct {
	Type        string      `json:"type"`
	Coordinates [][]float64 `json:"coordinates"`
}

type RouteResponse struct {
	ID          uuid.UUID            `json:"id"`
	Code        string               `json:"code"`
	Name        string               `json:"name"`
	Status      string               `json:"status"`
	LengthM     float64              `json:"length_m"`
	Destination *DestinationResponse `json:"destination,omitempty"`
	Path        *GeoLineString       `json:"path,omitempty"`
	Stops       []StopResponse       `json:"stops,omitempty"`
	CreatedAt   time.Time            `json:"created_at"`
}

type BusResponse struct {
	ID          uuid.UUID                   `json:"id"`
	RouteID     uuid.UUID                   `json:"route_id"`
	Label       string                      `json:"label"`
	Status      string                      `json:"status"`
	Quarantined bool                        `json:"quarantined"`
	Position    *location.PublishedPosition `json:"position,omitempty"`
	CreatedAt   time.Time                   `json:"created_at"`
}

func ToStopResponse(s stop.Stop) StopResponse {
	return StopResponse{
		ID:            s.ID,
		RouteID:       s.RouteID,
		Name:          s.Name,
		Lat:           s.Lat,
		Lng:           s.Lng,
		SequenceOrder: s.SequenceOrder,
		Status:        string(s.Status),
	}
}

func ToRouteResponse(r route.Route, includeGeometry bool) RouteResponse {
	resp := RouteResponse{
		ID:        r.ID,
		Code:      r.Code,
		Name:      r.Name,
		Status:    string(r.Status),
		LengthM:   r.LengthM,
		CreatedAt: r.CreatedAt,
	}
	if includeGeometry && len(r.Path) > 0 {
		coords := make([][]float64, len(r.Path))
		for i, c := range r.Path {
			coords[i] = []float64{c.Lng, c.Lat}
		}
		resp.Path = &GeoLineString{Type: "LineString", Coordinates: coords}
	}
	if len(r.Stops) > 0 {
		resp.Stops = make([]StopResponse, len(r.Stops))
		for i, s := range r.Stops {
			resp.Stops[i] = ToStopResponse(s)
		}
		if dest := r.Destination(); dest != nil {
			resp.Destination = &DestinationResponse{
				ID:            dest.ID,
				Name:          dest.Name,
				SequenceOrder: dest.SequenceOrder,
			}
		}
	}
	return resp
}

func ToBusResponse(b bus.Bus, pos *location.PublishedPosition) BusResponse {
	return BusResponse{
		ID:          b.ID,
		RouteID:     b.RouteID,
		Label:       b.Label,
		Status:      string(b.Status),
		Quarantined: b.Quarantined,
		Position:    pos,
		CreatedAt:   b.CreatedAt,
	}
}