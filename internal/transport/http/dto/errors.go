package dto

import (
	"errors"
	"net/http"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/gin-gonic/gin"
)

const RequestIDKey = "request_id"

type ErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

func WriteError(c *gin.Context, status int, code, message string) {
	reqID, _ := c.Get(RequestIDKey)
	idStr, _ := reqID.(string)
	c.AbortWithStatusJSON(status, ErrorResponse{
		Error: ErrorBody{
			Code:      code,
			Message:   message,
			RequestID: idStr,
		},
	})
}

// WriteDomainError maps domain errors to safe HTTP status codes without leaking internal details.
func WriteDomainError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrValidation):
		WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Request failed validation.")
	case errors.Is(err, domain.ErrNotFound):
		WriteError(c, http.StatusNotFound, "NOT_FOUND", "Requested resource was not found.")
	case errors.Is(err, domain.ErrDuplicateNearby):
		WriteError(c, http.StatusConflict, "DUPLICATE_NEARBY", "A similar item already exists nearby.")
	case errors.Is(err, domain.ErrConflict):
		WriteError(c, http.StatusConflict, "CONFLICT", "Resource already exists or conflicts with current state.")
	case errors.Is(err, domain.ErrTokenReuse):
		WriteError(c, http.StatusUnauthorized, "TOKEN_REUSE_DETECTED", "Session invalidated due to token reuse.")
	case errors.Is(err, domain.ErrUnauthorized):
		WriteError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required or token invalid.")
	case errors.Is(err, domain.ErrAttestationRequired):
		WriteError(c, http.StatusForbidden, "ATTESTATION_REQUIRED", "Valid device attestation is required.")
	case errors.Is(err, domain.ErrBanned):
		WriteError(c, http.StatusForbidden, "BANNED", "Access has been restricted.")
	case errors.Is(err, domain.ErrForbidden):
		WriteError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.")
	case errors.Is(err, domain.ErrRateLimited):
		c.Header("Retry-After", "60")
		WriteError(c, http.StatusTooManyRequests, "RATE_LIMITED", "Too many requests. Please retry later.")
	default:
		WriteError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected error occurred.")
	}
}