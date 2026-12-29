package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/transport/http/dto"
	"github.com/bus-tracker/api/internal/transport/http/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ShareHandler struct{ db *pgxpool.Pool }

func NewShareHandler(db *pgxpool.Pool) *ShareHandler { return &ShareHandler{db: db} }

type createShareRequest struct {
	RouteID string  `json:"routeId" binding:"required,uuid"`
	BusID   *string `json:"busId"`
}
type sharePoint struct {
	Lat        float64   `json:"lat"`
	Lng        float64   `json:"lng"`
	Accuracy   float64   `json:"accuracyM"`
	CapturedAt time.Time `json:"capturedAt"`
}
type shareLocationsRequest struct {
	Points []sharePoint `json:"points" binding:"required,min=1,max=100,dive"`
}

func (h *ShareHandler) allowGuestDevice(c *gin.Context, subjectType string, role user.Role, subjectID uuid.UUID) bool {
	if subjectType != "device" || role != user.RoleAnonymousDevice {
		dto.WriteError(c, http.StatusForbidden, "GUEST_DEVICE_REQUIRED", "This endpoint accepts anonymous guest-device sessions only.")
		return false
	}
	var banned bool
	err := h.db.QueryRow(c.Request.Context(), `SELECT EXISTS(SELECT 1 FROM bans WHERE target_type='device' AND target_id=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > NOW()))`, subjectID).Scan(&banned)
	if err != nil {
		dto.WriteDomainError(c, err)
		return false
	}
	if banned {
		dto.WriteError(c, http.StatusForbidden, "BANNED", "This guest device is not allowed to share locations.")
		return false
	}
	return true
}

func (h *ShareHandler) Create(c *gin.Context) {
	p, ok := middleware.GetPrincipal(c)
	if !ok {
		dto.WriteError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if !h.allowGuestDevice(c, p.SubjectType, p.Role, p.SubjectID) {
		return
	}
	var req createShareRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "routeId and optional busId are required.")
		return
	}
	routeID, _ := uuid.Parse(req.RouteID)
	var busID any
	if req.BusID != nil && *req.BusID != "" {
		id, err := uuid.Parse(*req.BusID)
		if err != nil {
			dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid busId.")
			return
		}
		busID = id
	}
	ctx := c.Request.Context()
	var activeRoute bool
	if err := h.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM routes WHERE id=$1 AND status='active' AND deleted_at IS NULL)`, routeID).Scan(&activeRoute); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	if !activeRoute {
		dto.WriteError(c, http.StatusNotFound, "ROUTE_NOT_FOUND", "Active route not found.")
		return
	}
	if busID != nil {
		var matchingBus bool
		if err := h.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM buses WHERE id=$1 AND route_id=$2 AND status='active' AND deleted_at IS NULL AND quarantined=FALSE)`, busID, routeID).Scan(&matchingBus); err != nil {
			dto.WriteDomainError(c, err)
			return
		}
		if !matchingBus {
			dto.WriteError(c, http.StatusUnprocessableEntity, "INVALID_BUS", "busId must belong to the selected active route.")
			return
		}
	}
	var shareID uuid.UUID
	err := h.db.QueryRow(ctx, `INSERT INTO rider_shares(route_id,bus_id,device_id) VALUES($1,$2,$3) RETURNING id`, routeID, busID, p.SubjectID).Scan(&shareID)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"shareId": shareID.String(), "status": "active"})
}

func (h *ShareHandler) AddLocations(c *gin.Context) {
	p, ok := middleware.GetPrincipal(c)
	if !ok {
		dto.WriteError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if !h.allowGuestDevice(c, p.SubjectType, p.Role, p.SubjectID) {
		return
	}
	shareID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid share id.")
		return
	}
	var req shareLocationsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Provide 1 to 100 valid GPS points.")
		return
	}
	ctx := c.Request.Context()
	tx, err := h.db.Begin(ctx)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	defer tx.Rollback(ctx)
	var active bool
	if err = tx.QueryRow(ctx, `SELECT ended_at IS NULL FROM rider_shares WHERE id=$1 AND device_id=$2 FOR UPDATE`, shareID, p.SubjectID).Scan(&active); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			dto.WriteError(c, http.StatusNotFound, "SHARE_NOT_FOUND", "Active share not found.")
		} else {
			dto.WriteDomainError(c, err)
		}
		return
	}
	if !active {
		dto.WriteError(c, http.StatusNotFound, "SHARE_NOT_FOUND", "Active share not found.")
		return
	}
	for _, pt := range req.Points {
		if pt.Lat < -90 || pt.Lat > 90 || pt.Lng < -180 || pt.Lng > 180 || pt.Accuracy < 0 || pt.Accuracy > 200 {
			dto.WriteError(c, http.StatusUnprocessableEntity, "INVALID_POINT", "GPS point is outside accepted bounds.")
			return
		}
		captured := pt.CapturedAt
		if captured.IsZero() || captured.After(time.Now().Add(2*time.Minute)) {
			captured = time.Now().UTC()
		}
		_, err = tx.Exec(ctx, `INSERT INTO rider_share_points(share_id,location,accuracy_m,captured_at) VALUES($1,ST_SetSRID(ST_MakePoint($2,$3),4326)::geography,$4,$5)`, shareID, pt.Lng, pt.Lat, pt.Accuracy, captured)
		if err != nil {
			dto.WriteDomainError(c, err)
			return
		}
	}
	if err = tx.Commit(ctx); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"accepted": len(req.Points)})
}

func (h *ShareHandler) Stop(c *gin.Context) {
	p, ok := middleware.GetPrincipal(c)
	if !ok {
		dto.WriteError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid share id.")
		return
	}
	tag, err := h.db.Exec(c.Request.Context(), `UPDATE rider_shares SET ended_at=NOW() WHERE id=$1 AND device_id=$2 AND ended_at IS NULL`, id, p.SubjectID)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	if tag.RowsAffected() == 0 {
		dto.WriteError(c, http.StatusNotFound, "SHARE_NOT_FOUND", "Active share not found.")
		return
	}
	c.Status(http.StatusNoContent)
}
