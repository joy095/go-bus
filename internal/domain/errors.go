package domain

import "errors"

var (
	ErrNotFound            = errors.New("resource not found")
	ErrConflict            = errors.New("resource conflict")
	ErrDuplicateNearby     = errors.New("duplicate resource within geographic proximity")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrForbidden           = errors.New("forbidden")
	ErrAttestationRequired = errors.New("device attestation required")
	ErrBanned              = errors.New("subject is banned")
	ErrValidation          = errors.New("validation failed")
	ErrQuarantined         = errors.New("bus is quarantined")
	ErrRateLimited         = errors.New("rate limit exceeded")
	ErrTokenReuse          = errors.New("refresh token reuse detected")
)

type Status string

const (
	StatusPending  Status = "pending"
	StatusActive   Status = "active"
	StatusRejected Status = "rejected"
)