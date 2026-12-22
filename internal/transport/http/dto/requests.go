package dto

import "time"

type RegisterDeviceRequest struct {
	AttestationProvider string `json:"attestation_provider" binding:"omitempty,oneof=none play_integrity app_attest"`
	AttestationToken    string `json:"attestation_token" binding:"omitempty,max=8192"`
}

type RefreshTokenRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required,min=16,max=512"`
}

type OAuthCallbackRequest struct {
	IDToken string `json:"id_token" binding:"required,min=16,max=8192"`
}

type LineStringInput struct {
	Type        string      `json:"type" binding:"required,eq=LineString"`
	Coordinates [][]float64 `json:"coordinates" binding:"required,min=2,max=2000,dive,len=2"`
}

type CreateRouteRequest struct {
	Code string          `json:"code" binding:"required,min=1,max=32"`
	Name string          `json:"name" binding:"required,min=2,max=120"`
	Path LineStringInput `json:"path" binding:"required"`
}

type UpdateRouteRequest struct {
	Code string `json:"code" binding:"required,min=1,max=32"`
	Name string `json:"name" binding:"required,min=2,max=120"`
}

type CreateStopRequest struct {
	Name          string  `json:"name" binding:"required,min=2,max=120"`
	Lat           float64 `json:"lat" binding:"required,gte=-90,lte=90"`
	Lng           float64 `json:"lng" binding:"required,gte=-180,lte=180"`
	SequenceOrder int     `json:"sequence_order" binding:"gte=0,lte=10000"`
}

type UpdateStopRequest struct {
	Name          string  `json:"name" binding:"required,min=2,max=120"`
	Lat           float64 `json:"lat" binding:"required,gte=-90,lte=90"`
	Lng           float64 `json:"lng" binding:"required,gte=-180,lte=180"`
	SequenceOrder int     `json:"sequence_order" binding:"gte=0,lte=10000"`
}

type CreateBusRequest struct {
	Label string `json:"label" binding:"required,min=1,max=64"`
}

type UpdateBusRequest struct {
	Label string `json:"label" binding:"required,min=1,max=64"`
}

type CastVoteRequest struct {
	TargetType string `json:"target_type" binding:"required,oneof=route stop bus"`
	TargetID   string `json:"target_id" binding:"required,uuid4"`
	Vote       string `json:"vote" binding:"required,oneof=confirm reject"`
}

type CreateFlagRequest struct {
	TargetType string `json:"target_type" binding:"required,oneof=route stop bus"`
	TargetID   string `json:"target_id" binding:"required,uuid4"`
	Reason     string `json:"reason" binding:"required,oneof=spam duplicate inaccurate offensive other"`
	Details    string `json:"details" binding:"omitempty,max=500"`
}

type ResolveFlagRequest struct {
	Status string `json:"status" binding:"required,oneof=resolved dismissed"`
}

type SubmitLocationRequest struct {
	Lat             float64    `json:"lat" binding:"required,gte=-90,lte=90"`
	Lng             float64    `json:"lng" binding:"required,gte=-180,lte=180"`
	AccuracyM       float64    `json:"accuracy_m" binding:"gte=0,lte=10000"`
	ClientTimestamp *time.Time `json:"client_timestamp,omitempty"`
}

type BanDeviceRequest struct {
	Reason        string `json:"reason" binding:"required,min=3,max=500"`
	DurationHours int    `json:"duration_hours" binding:"omitempty,gte=0,lte=8760"`
}

type QuarantineBusRequest struct {
	Reason string `json:"reason" binding:"required,min=3,max=500"`
}