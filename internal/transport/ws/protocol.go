package ws

import "time"

type InboundMessage struct {
	Type            string     `json:"type"`
	RequestID       string     `json:"request_id,omitempty"`
	Topic           string     `json:"topic,omitempty"` // "bus" | "route"
	ID              string     `json:"id,omitempty"`
	BusID           string     `json:"bus_id,omitempty"`
	Lat             float64    `json:"lat,omitempty"`
	Lng             float64    `json:"lng,omitempty"`
	AccuracyM       float64    `json:"accuracy_m,omitempty"`
	ClientTimestamp *time.Time `json:"client_timestamp,omitempty"`
}

type AckMessage struct {
	Type             string `json:"type"`
	RequestID        string `json:"request_id,omitempty"`
	Status           string `json:"status"`
	PublicationState string `json:"publication_state,omitempty"`
}

type ErrorMessage struct {
	Type              string `json:"type"`
	RequestID         string `json:"request_id,omitempty"`
	Code              string `json:"code"`
	Message           string `json:"message"`
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"`
}