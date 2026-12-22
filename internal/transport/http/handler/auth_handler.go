package handler

import (
	"net/http"

	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/platform/auth"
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

func (h *AuthHandler) OAuthStart(c *gin.Context) {
	provider := user.OAuthProvider(c.Param("provider"))
	if provider != user.ProviderGoogle && provider != user.ProviderApple {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_PROVIDER", "Supported providers are google and apple.")
		return
	}
	nonce, err := auth.GenerateOpaqueToken(24)
	if err != nil {
		dto.WriteError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Could not initialize OAuth flow.")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"provider": provider,
		"nonce":    nonce,
	})
}

func (h *AuthHandler) OAuthCallback(c *gin.Context) {
	provider := user.OAuthProvider(c.Param("provider"))
	if provider != user.ProviderGoogle && provider != user.ProviderApple {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_PROVIDER", "Supported providers are google and apple.")
		return
	}
	var req dto.OAuthCallbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "id_token is required.")
		return
	}
	pair, err := h.authSvc.LoginOAuth(c.Request.Context(), provider, req.IDToken)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	id := pair.SubjectID
	c.JSON(http.StatusOK, dto.AuthTokenResponse{
		UserID:       &id,
		Role:         string(pair.Role),
		Attested:     true,
		AccessToken:  pair.AccessToken,
		ExpiresIn:    pair.ExpiresInSec,
		RefreshToken: pair.RefreshToken,
	})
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