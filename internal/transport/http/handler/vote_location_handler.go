package handler

import (
	"net/http"
	"time"

	"github.com/bus-tracker/api/internal/domain/vote"
	"github.com/bus-tracker/api/internal/platform/auth"
	"github.com/bus-tracker/api/internal/service"
	"github.com/bus-tracker/api/internal/transport/http/dto"
	"github.com/bus-tracker/api/internal/transport/http/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type VoteLocationHandler struct {
	voteSvc      *service.VoteService
	locSvc       *service.LocationService
	adminSvc     *service.AdminService
	ipHashSecret string
}

func NewVoteLocationHandler(
	voteSvc *service.VoteService,
	locSvc *service.LocationService,
	adminSvc *service.AdminService,
	ipHashSecret string,
) *VoteLocationHandler {
	return &VoteLocationHandler{
		voteSvc:      voteSvc,
		locSvc:       locSvc,
		adminSvc:     adminSvc,
		ipHashSecret: ipHashSecret,
	}
}

func (h *VoteLocationHandler) CastVote(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	var req dto.CastVoteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid vote payload.")
		return
	}
	targetID, err := uuid.Parse(req.TargetID)
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid target_id.")
		return
	}

	res, err := h.voteSvc.CastVote(c.Request.Context(), p.SubjectID, vote.TargetType(req.TargetType), targetID, vote.Choice(req.Vote))
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"activated":             res.Activated,
		"weight":                res.Weight,
		"trusted_confirm_count": res.Tally.TrustedConfirmCount,
	})
}

func (h *VoteLocationHandler) CreateFlag(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	var req dto.CreateFlagRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid flag payload.")
		return
	}
	targetID, err := uuid.Parse(req.TargetID)
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid target_id.")
		return
	}

	flag, err := h.adminSvc.CreateFlag(c.Request.Context(), p.SubjectID, req.TargetType, req.Reason, req.Details, targetID)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"id":         flag.ID,
		"status":     flag.Status,
		"created_at": flag.CreatedAt,
	})
}

func (h *VoteLocationHandler) SubmitLocation(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	busID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid bus ID.")
		return
	}
	var req dto.SubmitLocationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid location payload.")
		return
	}

	ipHash := auth.HashIPDaily(h.ipHashSecret, c.ClientIP(), time.Now().UTC())
	res, err := h.locSvc.SubmitReport(c.Request.Context(), service.ReportInput{
		BusID:           busID,
		DeviceID:        p.SubjectID,
		Lat:             req.Lat,
		Lng:             req.Lng,
		AccuracyM:       req.AccuracyM,
		ClientTimestamp: req.ClientTimestamp,
		IPHash:          ipHash,
	})
	if err != nil {
		if service.IsValidationError(err) && res.RejectionReason != "" {
			dto.WriteError(c, http.StatusUnprocessableEntity, string(res.RejectionReason), "Location report rejected.")
			return
		}
		dto.WriteDomainError(c, err)
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"status":            "accepted",
		"publication_state": res.PublicationState,
		"received_at":       res.ReceivedAt,
	})
}