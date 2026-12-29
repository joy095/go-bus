package handler

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/bus-tracker/api/internal/service"
	"github.com/bus-tracker/api/internal/transport/http/dto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type TransitHandler struct {
	db     *pgxpool.Pool
	locSvc *service.LocationService
}

func NewTransitHandler(db *pgxpool.Pool, locSvc *service.LocationService) *TransitHandler {
	return &TransitHandler{db: db, locSvc: locSvc}
}

type nearbyStopResponse struct {
	ID            uuid.UUID `json:"id"`
	RouteID       uuid.UUID `json:"route_id"`
	Name          string    `json:"name"`
	Lat           float64   `json:"lat"`
	Lng           float64   `json:"lng"`
	SequenceOrder int       `json:"sequence_order"`
	DistanceM     float64   `json:"distance_m"`
}

type arrivalResponse struct {
	BusID      uuid.UUID `json:"bus_id"`
	Label      string    `json:"label"`
	ETASec     int64     `json:"eta_seconds"`
	DistanceM  float64   `json:"distance_m"`
	SpeedMPS   float64   `json:"speed_mps"`
	Confidence string    `json:"confidence"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (h *TransitHandler) NearbyStops(c *gin.Context) {
	lat, errLat := strconv.ParseFloat(c.Query("lat"), 64)
	lng, errLng := strconv.ParseFloat(c.Query("lng"), 64)
	radius, errRadius := strconv.ParseFloat(c.DefaultQuery("radius", "1000"), 64)
	if errLat != nil || errLng != nil || errRadius != nil || lat < -90 || lat > 90 || lng < -180 || lng > 180 || radius <= 0 || radius > 5000 {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_COORDINATES", "Provide valid lat/lng and a radius between 1 and 5000 metres.")
		return
	}
	c.Header("Cache-Control", "public, max-age=15, stale-while-revalidate=30")
	rows, err := h.db.Query(c.Request.Context(), `
		SELECT s.id, s.route_id, s.name,
		       ST_Y(s.location::geometry), ST_X(s.location::geometry),
		       s.sequence_order, ST_Distance(s.location, ST_SetSRID(ST_MakePoint($1,$2),4326)::geography)
		FROM stops s
		JOIN routes r ON r.id=s.route_id
		WHERE s.status='active' AND s.deleted_at IS NULL AND r.status='active' AND r.deleted_at IS NULL
		  AND ST_DWithin(s.location, ST_SetSRID(ST_MakePoint($1,$2),4326)::geography, $3)
		ORDER BY ST_Distance(s.location, ST_SetSRID(ST_MakePoint($1,$2),4326)::geography)
		LIMIT 100`, lng, lat, radius)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	defer rows.Close()
	stops := make([]nearbyStopResponse, 0, 16)
	for rows.Next() {
		var item nearbyStopResponse
		if err := rows.Scan(&item.ID, &item.RouteID, &item.Name, &item.Lat, &item.Lng, &item.SequenceOrder, &item.DistanceM); err != nil {
			dto.WriteDomainError(c, err)
			return
		}
		stops = append(stops, item)
	}
	if err := rows.Err(); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"stops": stops})
}

func (h *TransitHandler) StopArrivals(c *gin.Context) {
	stopID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid stop ID.")
		return
	}
	c.Header("Cache-Control", "public, max-age=2, stale-while-revalidate=3")
	var routeID uuid.UUID
	var stopFraction, routeLength float64
	err = h.db.QueryRow(c.Request.Context(), `
		SELECT s.route_id, ST_LineLocatePoint(rp.path::geometry, s.location::geometry), rp.length_m
		FROM stops s
		JOIN routes r ON r.id=s.route_id
		JOIN route_paths rp ON rp.route_id=s.route_id
		WHERE s.id=$1 AND s.status='active' AND s.deleted_at IS NULL AND r.status='active' AND r.deleted_at IS NULL`, stopID).
		Scan(&routeID, &stopFraction, &routeLength)
	if err != nil {
		if err == pgx.ErrNoRows {
			dto.WriteError(c, http.StatusNotFound, "STOP_NOT_FOUND", "Active stop not found.")
		} else {
			dto.WriteDomainError(c, err)
		}
		return
	}
	rows, err := h.db.Query(c.Request.Context(), `SELECT id, label FROM buses WHERE route_id=$1 AND status='active' AND deleted_at IS NULL AND quarantined=FALSE`, routeID)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	defer rows.Close()
	arrivals := make([]arrivalResponse, 0, 4)
	now := time.Now().UTC()
	for rows.Next() {
		var busID uuid.UUID
		var label string
		if err := rows.Scan(&busID, &label); err != nil {
			dto.WriteDomainError(c, err)
			return
		}
		pos, err := h.locSvc.GetLatestPosition(c.Request.Context(), busID)
		if err != nil || now.Sub(pos.UpdatedAt) > 90*time.Second || pos.RouteFraction > stopFraction || pos.SpeedMPS < 1.0 {
			continue
		}
		remainingM := math.Max(0, (stopFraction-pos.RouteFraction)*routeLength)
		eta := int64(math.Ceil(remainingM / pos.SpeedMPS))
		arrivals = append(arrivals, arrivalResponse{
			BusID: busID, Label: label, ETASec: eta, DistanceM: remainingM,
			SpeedMPS: pos.SpeedMPS, Confidence: string(pos.Confidence), UpdatedAt: pos.UpdatedAt,
		})
	}
	if err := rows.Err(); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"stop_id": stopID, "arrivals": arrivals, "estimate": "approximate_route_progress"})
}
