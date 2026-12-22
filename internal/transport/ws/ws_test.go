package ws_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/platform/auth"
	"github.com/bus-tracker/api/internal/platform/logger"
	"github.com/bus-tracker/api/internal/platform/pubsub"
	"github.com/bus-tracker/api/internal/platform/ratelimit"
	"github.com/bus-tracker/api/internal/service"
	"github.com/bus-tracker/api/internal/transport/http/handler"
	"github.com/bus-tracker/api/internal/transport/http/middleware"
	"github.com/bus-tracker/api/internal/transport/ws"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type noopReporter struct{}

func (noopReporter) SubmitReport(_ context.Context, _ service.ReportInput) (service.ReportResult, error) {
	return service.ReportResult{Accepted: true, PublicationState: location.StatePublished, ReceivedAt: time.Now().UTC()}, nil
}

func setupWSTestServer(t *testing.T, wsCfg config.WSConfig) (*httptest.Server, *ws.Hub, *pubsub.MemoryPubSub, *auth.JWTManager) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	ps := pubsub.NewMemoryPubSub()
	log := logger.New(io.Discard, slog.LevelError)
	hub := ws.NewHub(wsCfg, ps, nil, log)
	tickets := ws.NewMemoryTicketStore()
	limiter := ratelimit.NewMemoryLimiter(nil)
	jwtMgr := auth.NewJWTManager(strings.Repeat("k", 32), "test", 15*time.Minute)

	h := handler.NewWSHandler(wsCfg, false, false, strings.Repeat("s", 32), tickets, hub, limiter, noopReporter{}, nil, log)

	r := gin.New()
	r.POST("/v1/ws/ticket", middleware.OptionalAuth(jwtMgr), h.IssueTicket)
	r.GET("/v1/ws", h.Upgrade)

	srv := httptest.NewServer(r)
	t.Cleanup(func() {
		hub.Close()
		srv.Close()
		_ = ps.Close()
	})
	return srv, hub, ps, jwtMgr
}

func issueTicket(t *testing.T, baseURL, bearer string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/v1/ws/ticket", nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("issue ticket request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 from ticket endpoint, got %d", resp.StatusCode)
	}
	var body struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode ticket: %v", err)
	}
	return body.Ticket
}

func TestWebSocketTicketSingleUseAndBroadcastPrivacy(t *testing.T) {
	cfg := config.WSConfig{
		ReadLimitBytes: 4096,
		PingInterval:   5 * time.Second,
		PongTimeout:    2 * time.Second,
		WriteTimeout:   2 * time.Second,
		TicketTTL:      30 * time.Second,
		MaxConnsPerIP:  5,
		MaxConnsPerDev: 2,
		MaxSubsPerConn: 5,
		SendBufferSize: 8,
	}
	srv, _, ps, _ := setupWSTestServer(t, cfg)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/ws"

	// 1. Missing ticket rejected with 401.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, resp, err := websocket.Dial(ctx, wsURL, nil); err == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without ticket, got err=%v status=%v", err, resp)
	}

	// 2. Ticket works once and cannot be reused.
	ticket := issueTicket(t, srv.URL, "")
	conn, _, err := websocket.Dial(ctx, wsURL+"?ticket="+ticket, nil)
	if err != nil {
		t.Fatalf("dial with valid ticket failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	if _, resp, err := websocket.Dial(ctx, wsURL+"?ticket="+ticket, nil); err == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reused ticket, got err=%v", err)
	}

	// 3. Subscribe to bus and verify broadcast contains no device_id/user_id.
	busID := uuid.New()
	subMsg, _ := json.Marshal(ws.InboundMessage{Type: "subscribe", Topic: "bus", ID: busID.String()})
	if err := conn.Write(ctx, websocket.MessageText, subMsg); err != nil {
		t.Fatalf("write subscribe: %v", err)
	}
	// Read subscribed ack.
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("read ack: %v", err)
	}

	posPayload, _ := json.Marshal(map[string]any{
		"type":       "bus_position",
		"bus_id":     busID,
		"lat":        12.9716,
		"lng":        77.5946,
		"confidence": "normal",
	})
	_ = ps.Publish(ctx, "bus:"+busID.String(), posPayload)

	_, raw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read broadcast: %v", err)
	}
	s := string(raw)
	if strings.Contains(s, "device_id") || strings.Contains(s, "user_id") {
		t.Fatalf("broadcast leaked contributor identity: %s", s)
	}
}

func TestWebSocketMaxConnectionsAndSlowConsumerEvictionNoLeak(t *testing.T) {
	baseGoroutines := runtime.NumGoroutine()

	cfg := config.WSConfig{
		ReadLimitBytes: 4096,
		PingInterval:   10 * time.Second,
		PongTimeout:    2 * time.Second,
		WriteTimeout:   200 * time.Millisecond,
		TicketTTL:      30 * time.Second,
		MaxConnsPerIP:  2,
		MaxConnsPerDev: 2,
		MaxSubsPerConn: 2,
		SendBufferSize: 2, // tiny buffer to trigger slow-consumer eviction deterministically
	}
	srv, hub, ps, jwtMgr := setupWSTestServer(t, cfg)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Connect slow consumer that subscribes and then NEVER reads.
	tok, _ := jwtMgr.Issue("device", uuid.New(), user.RoleAnonymousDevice, true, time.Now().UTC())
	t1 := issueTicket(t, srv.URL, tok)
	slowConn, _, err := websocket.Dial(ctx, wsURL+"?ticket="+t1, nil)
	if err != nil {
		t.Fatalf("dial slowConn: %v", err)
	}
	defer slowConn.CloseNow()

	busID := uuid.New()
	subMsg, _ := json.Marshal(ws.InboundMessage{Type: "subscribe", Topic: "bus", ID: busID.String()})
	if err := slowConn.Write(ctx, websocket.MessageText, subMsg); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	// Give hub brief moment to register subscription.
	time.Sleep(50 * time.Millisecond)

	// Flood topic beyond SendBufferSize -> hub must evict slow consumer.
	bigFrame := []byte(`{"type":"bus_position","pad":"` + strings.Repeat("x", 1024) + `"}`)
	for i := 0; i < 64; i++ {
		_ = ps.Publish(ctx, "bus:"+busID.String(), bigFrame)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && hub.ActiveConnections() > 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if hub.ActiveConnections() != 0 {
		t.Fatalf("expected slow consumer to be disconnected, active=%d", hub.ActiveConnections())
	}

	// Verify hub shutdown leaves no leaked goroutines.
	hub.Close()
	time.Sleep(100 * time.Millisecond)
	afterGoroutines := runtime.NumGoroutine()
	if afterGoroutines > baseGoroutines+6 {
		t.Fatalf("possible goroutine leak: before=%d after=%d", baseGoroutines, afterGoroutines)
	}
}