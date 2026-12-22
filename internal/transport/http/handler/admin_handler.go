package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/bus-tracker/api/internal/domain/vote"
	"github.com/bus-tracker/api/internal/service"
	"github.com/bus-tracker/api/internal/transport/http/dto"
	"github.com/bus-tracker/api/internal/transport/http/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type AdminHandler struct {
	adminSvc *service.AdminService
}

func NewAdminHandler(adminSvc *service.AdminService) *AdminHandler {
	return &AdminHandler{adminSvc: adminSvc}
}

func (h *AdminHandler) ApproveItem(c *gin.Context) { h.moderate(c, true) }
func (h *AdminHandler) RejectItem(c *gin.Context)  { h.moderate(c, false) }

func (h *AdminHandler) moderate(c *gin.Context, approve bool) {
	p, _ := middleware.GetPrincipal(c)
	targetType := vote.TargetType(c.Param("type"))
	targetID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid target ID.")
		return
	}
	if err := h.adminSvc.ModerateItem(c.Request.Context(), p.SubjectID, targetType, targetID, approve); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AdminHandler) SoftDeleteItem(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	targetType := vote.TargetType(c.Param("type"))
	targetID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid target ID.")
		return
	}
	if err := h.adminSvc.SoftDeleteItem(c.Request.Context(), p.SubjectID, targetType, targetID); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AdminHandler) BanDevice(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	devID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid device ID.")
		return
	}
	var req dto.BanDeviceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid ban payload.")
		return
	}
	var dur *time.Duration
	if req.DurationHours > 0 {
		d := time.Duration(req.DurationHours) * time.Hour
		dur = &d
	}
	ban, err := h.adminSvc.BanDevice(c.Request.Context(), p.SubjectID, devID, req.Reason, dur)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"ban_id": ban.ID, "expires_at": ban.ExpiresAt})
}

func (h *AdminHandler) UnbanDevice(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	devID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid device ID.")
		return
	}
	if err := h.adminSvc.UnbanDevice(c.Request.Context(), p.SubjectID, devID); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AdminHandler) BanUser(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid user ID.")
		return
	}
	var req dto.BanDeviceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid ban payload.")
		return
	}
	var dur *time.Duration
	if req.DurationHours > 0 {
		d := time.Duration(req.DurationHours) * time.Hour
		dur = &d
	}
	ban, err := h.adminSvc.BanUser(c.Request.Context(), p.SubjectID, userID, req.Reason, dur)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"ban_id": ban.ID, "expires_at": ban.ExpiresAt})
}

func (h *AdminHandler) UnbanUser(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid user ID.")
		return
	}
	if err := h.adminSvc.UnbanUser(c.Request.Context(), p.SubjectID, userID); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AdminHandler) QuarantineBus(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	busID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid bus ID.")
		return
	}
	var req dto.QuarantineBusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Reason is required.")
		return
	}
	if err := h.adminSvc.QuarantineBus(c.Request.Context(), p.SubjectID, busID, true, req.Reason); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AdminHandler) UnquarantineBus(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	busID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid bus ID.")
		return
	}
	if err := h.adminSvc.QuarantineBus(c.Request.Context(), p.SubjectID, busID, false, ""); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AdminHandler) RejectedReportStats(c *gin.Context) {
	hours, _ := strconv.Atoi(c.DefaultQuery("hours", "24"))
	if hours <= 0 || hours > 168 {
		hours = 24
	}
	stats, err := h.adminSvc.RejectedReportStats(c.Request.Context(), time.Now().UTC().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"window_hours": hours, "stats": stats})
}

func (h *AdminHandler) ListFlags(c *gin.Context) {
	status := c.DefaultQuery("status", "open")
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	flags, err := h.adminSvc.ListFlags(c.Request.Context(), status, limit)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"flags": flags})
}

func (h *AdminHandler) ResolveFlag(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	flagID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid flag ID.")
		return
	}
	var req dto.ResolveFlagRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid flag resolution status.")
		return
	}
	if err := h.adminSvc.ResolveFlag(c.Request.Context(), p.SubjectID, flagID, req.Status); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AdminHandler) ListAuditLogs(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	logs, err := h.adminSvc.ListAuditLogs(c.Request.Context(), limit)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"audit_logs": logs})
}