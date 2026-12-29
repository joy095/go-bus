package handler

import (
	"net/http"

	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/service"
	"github.com/bus-tracker/api/internal/transport/http/dto"
	"github.com/bus-tracker/api/internal/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

type AuthHandler struct {
	authSvc *service.AuthService
}

func NewAuthHandler(authSvc *service.AuthService) *AuthHandler {
	return &AuthHandler{authSvc: authSvc}
}

func (h *AuthHandler) RegisterDevice(c *gin.Context) {
	var req dto.RegisterDeviceRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid registration payload.")
			return
		}
	}
	provider := device.AttestationProvider(req.AttestationProvider)
	if provider == "" {
		provider = device.AttestNone
	}

	pair, err := h.authSvc.RegisterDevice(c.Request.Context(), provider, req.AttestationToken)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	id := pair.SubjectID
	c.JSON(http.StatusCreated, dto.AuthTokenResponse{
		DeviceID:     &id,
		Role:         string(pair.Role),
		Tier:         string(pair.Tier),
		Attested:     pair.Attested,
		AccessToken:  pair.AccessToken,
		ExpiresIn:    pair.ExpiresInSec,
		RefreshToken: pair.RefreshToken,
	})
}

func (h *AuthHandler) RefreshToken(c *gin.Context) {
	var req dto.RefreshTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Refresh token is required.")
		return
	}
	pair, err := h.authSvc.Refresh(c.Request.Context(), req.RefreshToken)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	resp := dto.AuthTokenResponse{
		Role:         string(pair.Role),
		Attested:     pair.Attested,
		AccessToken:  pair.AccessToken,
		ExpiresIn:    pair.ExpiresInSec,
		RefreshToken: pair.RefreshToken,
	}
	id := pair.SubjectID
	if pair.SubjectType == "device" {
		resp.DeviceID = &id
	} else {
		resp.UserID = &id
	}
	c.JSON(http.StatusOK, resp)
}

func (h *AuthHandler) Logout(c *gin.Context) {
	var req dto.RefreshTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Refresh token is required.")
		return
	}
	if err := h.authSvc.Logout(c.Request.Context(), req.RefreshToken); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AuthHandler) DeleteMe(c *gin.Context) {
	p, ok := middleware.GetPrincipal(c)
	if !ok {
		dto.WriteError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if err := h.authSvc.DeleteMe(c.Request.Context(), p.SubjectType, p.SubjectID); err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
