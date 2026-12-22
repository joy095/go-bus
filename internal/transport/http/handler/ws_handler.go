package handler

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/platform/auth"
	"github.com/bus-tracker/api/internal/platform/metrics"
	"github.com/bus-tracker/api/internal/platform/ratelimit"
	"github.com/bus-tracker/api/internal/transport/http/dto"
	"github.com/bus-tracker/api/internal/transport/http/middleware"
	"github.com/bus-tracker/api/internal/transport/ws"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
)

type WSHandler struct {
	cfg                config.WSConfig
	isProduction       bool
	requireAttestation bool
	ipHashSecret       string
	tickets            ws.TicketStore
	hub                *ws.Hub
	limiter            ratelimit.Limiter
	locService         ws.LocationReporter
	metrics            *metrics.Registry
	log                *slog.Logger
}

func NewWSHandler(
	cfg config.WSConfig,
	isProduction bool,
	requireAttestation bool,
	ipHashSecret string,
	tickets ws.TicketStore,
	hub *ws.Hub,
	limiter ratelimit.Limiter,
	locService ws.LocationReporter,
	m *metrics.Registry,
	log *slog.Logger,
) *WSHandler {
	return &WSHandler{
		cfg:                cfg,
		isProduction:       isProduction,
		requireAttestation: requireAttestation,
		ipHashSecret:       ipHashSecret,
		tickets:            tickets,
		hub:                hub,
		limiter:            limiter,
		locService:         locService,
		metrics:            m,
		log:                log,
	}
}

func (h *WSHandler) IssueTicket(c *gin.Context) {
	ipHash := auth.HashIPDaily(h.ipHashSecret, c.ClientIP(), time.Now().UTC())
	claims := ws.TicketClaims{
		SubjectType: "public",
		IPHash:      ipHash,
	}
	if p, ok := middleware.GetPrincipal(c); ok {
		claims.SubjectType = p.SubjectType
		claims.SubjectID = p.SubjectID
		claims.Role = p.Role
		claims.Attested = p.Attested
	}

	ticket, err := h.tickets.Issue(c.Request.Context(), claims, h.cfg.TicketTTL)
	if err != nil {
		dto.WriteError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to issue WebSocket ticket.")
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"ticket":     ticket,
		"expires_in": int(h.cfg.TicketTTL.Seconds()),
	})
}

func (h *WSHandler) Upgrade(c *gin.Context) {
	// Enforce WSS (TLS terminated at trusted proxy) in production.
	if h.isProduction && c.Request.TLS == nil && !strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		dto.WriteError(c, http.StatusUpgradeRequired, "TLS_REQUIRED", "Secure WebSocket (wss) is required in production.")
		return
	}

	ticket := strings.TrimSpace(c.Query("ticket"))
	if ticket == "" {
		dto.WriteError(c, http.StatusUnauthorized, "MISSING_TICKET", "A single-use WebSocket ticket is required.")
		return
	}

	claims, err := h.tickets.Consume(c.Request.Context(), ticket)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}

	// Clear http.Server read/write deadlines before hijacking so long-lived WS connections are not terminated.
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	acceptOpts := &websocket.AcceptOptions{
		OriginPatterns: h.cfg.OriginPatterns,
	}
	if !h.isProduction && len(acceptOpts.OriginPatterns) == 0 {
		acceptOpts.InsecureSkipVerify = true
	}

	conn, err := websocket.Accept(c.Writer, c.Request, acceptOpts)
	if err != nil {
		h.log.Warn("ws accept failed", slog.String("error", err.Error()))
		return
	}

	ipHash := auth.HashIPDaily(h.ipHashSecret, c.ClientIP(), time.Now().UTC())
	client := ws.NewClient(
		h.hub,
		conn,
		claims,
		ipHash,
		h.cfg,
		h.requireAttestation,
		h.limiter,
		h.locService,
		h.metrics,
		h.log,
	)
	if err := h.hub.Register(client); err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "connection limit exceeded")
		return
	}

	client.Run()
}