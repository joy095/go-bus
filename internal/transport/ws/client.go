package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/platform/metrics"
	"github.com/bus-tracker/api/internal/platform/ratelimit"
	"github.com/bus-tracker/api/internal/service"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

type LocationReporter interface {
	SubmitReport(ctx context.Context, in service.ReportInput) (service.ReportResult, error)
}

type Client struct {
	hub                *Hub
	conn               *websocket.Conn
	claims             TicketClaims
	ipHash             string
	cfg                config.WSConfig
	requireAttestation bool
	limiter            ratelimit.Limiter
	locService         LocationReporter
	metrics            *metrics.Registry
	log                *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc

	send      chan []byte
	closeOnce sync.Once
	subs      map[string]struct{} // guarded by hub.mu
	connID    string
}

func NewClient(
	hub *Hub,
	conn *websocket.Conn,
	claims TicketClaims,
	ipHash string,
	cfg config.WSConfig,
	requireAttestation bool,
	limiter ratelimit.Limiter,
	locService LocationReporter,
	m *metrics.Registry,
	log *slog.Logger,
) *Client {
	ctx, cancel := context.WithCancel(hub.rootCtx)
	bufSize := cfg.SendBufferSize
	if bufSize < 1 {
		bufSize = 64
	}
	return &Client{
		hub:                hub,
		conn:               conn,
		claims:             claims,
		ipHash:             ipHash,
		cfg:                cfg,
		requireAttestation: requireAttestation,
		limiter:            limiter,
		locService:         locService,
		metrics:            m,
		log:                log,
		ctx:                ctx,
		cancel:             cancel,
		send:               make(chan []byte, bufSize),
		subs:               make(map[string]struct{}),
		connID:             uuid.NewString(),
	}
}

// Run owns the read and write loops for a single WS connection until closed or context canceled.
func (c *Client) Run() {
	c.conn.SetReadLimit(c.cfg.ReadLimitBytes)

	c.hub.wg.Add(1)
	defer c.hub.wg.Done()
	defer c.hub.Unregister(c)
	defer c.closeWithReason("normal")

	var loopWG sync.WaitGroup
	loopWG.Add(1)
	go func() {
		defer loopWG.Done()
		c.writeLoop()
	}()

	c.readLoop()
	c.cancel()
	loopWG.Wait()
}

func (c *Client) trySend(payload []byte) bool {
	select {
	case <-c.ctx.Done():
		return true
	default:
	}
	select {
	case c.send <- payload:
		return true
	default:
		return false
	}
}

func (c *Client) sendJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	if !c.trySend(b) {
		c.disconnectSlow()
	}
}

func (c *Client) disconnectSlow() {
	c.closeOnce.Do(func() {
		if c.metrics != nil {
			c.metrics.WSDisconnects.WithLabelValues("slow_consumer").Inc()
		}
		c.cancel()
		_ = c.conn.Close(websocket.StatusPolicyViolation, "slow consumer")
	})
}

func (c *Client) closeWithReason(reason string) {
	c.closeOnce.Do(func() {
		if c.metrics != nil {
			c.metrics.WSDisconnects.WithLabelValues(reason).Inc()
		}
		c.cancel()
		if reason == "server_shutdown" {
			_ = c.conn.Close(websocket.StatusGoingAway, "server shutting down")
		} else {
			_ = c.conn.Close(websocket.StatusNormalClosure, "")
		}
	})
}

func (c *Client) writeLoop() {
	pingInterval := c.cfg.PingInterval
	if pingInterval <= 0 {
		pingInterval = 30 * time.Second
	}
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.ctx.Done():
			return
		case payload := <-c.send:
			wctx, cancel := context.WithTimeout(c.ctx, c.cfg.WriteTimeout)
			err := c.conn.Write(wctx, websocket.MessageText, payload)
			cancel()
			if err != nil {
				c.closeWithReason("write_error")
				return
			}
		case <-ticker.C:
			pctx, cancel := context.WithTimeout(c.ctx, c.cfg.PongTimeout)
			err := c.conn.Ping(pctx)
			cancel()
			if err != nil {
				c.closeWithReason("ping_timeout")
				return
			}
		}
	}
}

func (c *Client) readLoop() {
	connPolicy := ratelimit.PerDuration("ws_msg", 10, 10*time.Second)

	for {
		_, data, err := c.conn.Read(c.ctx)
		if err != nil {
			return
		}

		// Per-connection inbound message rate limit.
		if c.limiter != nil {
			dec, rerr := c.limiter.Allow(c.ctx, "wsconn:"+c.connID, connPolicy)
			if rerr != nil || !dec.Allowed {
				if c.metrics != nil {
					c.metrics.RateLimitHits.WithLabelValues("ws_msg", "conn").Inc()
				}
				c.sendJSON(ErrorMessage{
					Type:              "error",
					Code:              "RATE_LIMITED",
					Message:           "Message rate limit exceeded.",
					RetryAfterSeconds: max(1, int(dec.RetryAfter.Seconds())),
				})
				continue
			}
		}

		var msg InboundMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			c.sendJSON(ErrorMessage{Type: "error", Code: "INVALID_JSON", Message: "Malformed JSON message."})
			continue
		}

		switch msg.Type {
		case "subscribe":
			c.handleSubscribe(msg)
		case "unsubscribe":
			c.handleUnsubscribe(msg)
		case "location_report":
			c.handleLocationReport(msg)
		default:
			c.sendJSON(ErrorMessage{
				Type:      "error",
				RequestID: msg.RequestID,
				Code:      "UNKNOWN_TYPE",
				Message:   "Unsupported message type.",
			})
		}
	}
}

func (c *Client) handleSubscribe(msg InboundMessage) {
	topic, err := buildTopic(msg.Topic, msg.ID)
	if err != nil {
		c.sendJSON(ErrorMessage{Type: "error", RequestID: msg.RequestID, Code: "INVALID_TOPIC", Message: "Invalid topic or ID."})
		return
	}
	if err := c.hub.Subscribe(c, topic); err != nil {
		code := "SUBSCRIBE_FAILED"
		if errors.Is(err, domain.ErrRateLimited) {
			code = "MAX_SUBSCRIPTIONS"
		}
		c.sendJSON(ErrorMessage{Type: "error", RequestID: msg.RequestID, Code: code, Message: "Could not subscribe to topic."})
		return
	}
	c.sendJSON(AckMessage{Type: "subscribed", RequestID: msg.RequestID, Status: "ok"})
}

func (c *Client) handleUnsubscribe(msg InboundMessage) {
	topic, err := buildTopic(msg.Topic, msg.ID)
	if err != nil {
		return
	}
	c.hub.Unsubscribe(c, topic)
	c.sendJSON(AckMessage{Type: "unsubscribed", RequestID: msg.RequestID, Status: "ok"})
}

func (c *Client) handleLocationReport(msg InboundMessage) {
	if c.claims.SubjectType != "device" {
		c.sendJSON(ErrorMessage{Type: "error", RequestID: msg.RequestID, Code: "UNAUTHORIZED", Message: "Device authentication required to report location."})
		return
	}
	if c.requireAttestation && !c.claims.Attested {
		c.sendJSON(ErrorMessage{Type: "error", RequestID: msg.RequestID, Code: "ATTESTATION_REQUIRED", Message: "Device attestation required."})
		return
	}

	busID, err := uuid.Parse(msg.BusID)
	if err != nil {
		c.sendJSON(ErrorMessage{Type: "error", RequestID: msg.RequestID, Code: "VALIDATION_ERROR", Message: "Invalid bus_id."})
		return
	}

	// Enforce the exact same 1 report per 3s per device rate limit as HTTP.
	if c.limiter != nil {
		locPolicy := ratelimit.PerDuration("location_device", 1, 3*time.Second)
		dec, rerr := c.limiter.Allow(c.ctx, "dev:"+c.claims.SubjectID.String(), locPolicy)
		if rerr != nil || !dec.Allowed {
			if c.metrics != nil {
				c.metrics.RateLimitHits.WithLabelValues("location_device", "device").Inc()
			}
			c.sendJSON(ErrorMessage{
				Type:              "error",
				RequestID:         msg.RequestID,
				Code:              "RATE_LIMITED",
				Message:           "Location report rate limit exceeded.",
				RetryAfterSeconds: max(1, int(dec.RetryAfter.Seconds())),
			})
			return
		}
	}

	res, err := c.locService.SubmitReport(c.ctx, service.ReportInput{
		BusID:           busID,
		DeviceID:        c.claims.SubjectID,
		Lat:             msg.Lat,
		Lng:             msg.Lng,
		AccuracyM:       msg.AccuracyM,
		ClientTimestamp: msg.ClientTimestamp,
		IPHash:          c.ipHash,
	})
	if err != nil {
		code := "VALIDATION_ERROR"
		switch {
		case errors.Is(err, domain.ErrBanned):
			code = "BANNED"
		case errors.Is(err, domain.ErrRateLimited):
			code = "RATE_LIMITED"
		case errors.Is(err, domain.ErrNotFound):
			code = "NOT_FOUND"
		case res.RejectionReason != "":
			code = string(res.RejectionReason)
		}
		c.sendJSON(ErrorMessage{
			Type:      "error",
			RequestID: msg.RequestID,
			Code:      code,
			Message:   "Location report rejected.",
		})
		return
	}

	c.sendJSON(AckMessage{
		Type:             "report_ack",
		RequestID:        msg.RequestID,
		Status:           "accepted",
		PublicationState: string(res.PublicationState),
	})
}

// Allow topic "live" without requiring a UUID:

func buildTopic(kind, id string) (string, error) {
	if kind == "live" {
		return "live", nil
	}
	if kind != "bus" && kind != "route" {
		return "", fmt.Errorf("invalid topic kind")
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return "", err
	}
	return kind + ":" + parsed.String(), nil
}