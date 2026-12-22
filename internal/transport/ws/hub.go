package ws

import (
	"context"
	"log/slog"
	"sync"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/platform/metrics"
	"github.com/bus-tracker/api/internal/platform/pubsub"
	"github.com/google/uuid"
)

type topicBinding struct {
	clients map[*Client]struct{}
	cancel  context.CancelFunc
}

// Hub tracks active WS clients, enforces per-IP and per-device connection caps,
// multiplexes PubSub topics, evicts slow consumers, and guarantees leak-free shutdown.
type Hub struct {
	cfg     config.WSConfig
	ps      pubsub.PubSub
	metrics *metrics.Registry
	log     *slog.Logger

	rootCtx    context.Context
	rootCancel context.CancelFunc
	wg         sync.WaitGroup

	mu           sync.Mutex
	closed       bool
	clients      map[*Client]struct{}
	ipCounts     map[string]int
	deviceCounts map[uuid.UUID]int
	topics       map[string]*topicBinding
}

func NewHub(cfg config.WSConfig, ps pubsub.PubSub, m *metrics.Registry, log *slog.Logger) *Hub {
	ctx, cancel := context.WithCancel(context.Background())
	return &Hub{
		cfg:          cfg,
		ps:           ps,
		metrics:      m,
		log:          log,
		rootCtx:      ctx,
		rootCancel:   cancel,
		clients:      make(map[*Client]struct{}),
		ipCounts:     make(map[string]int),
		deviceCounts: make(map[uuid.UUID]int),
		topics:       make(map[string]*topicBinding),
	}
}

func (h *Hub) Register(c *Client) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return domain.ErrForbidden
	}
	if h.ipCounts[c.ipHash] >= h.cfg.MaxConnsPerIP {
		return domain.ErrRateLimited
	}
	if c.claims.SubjectType == "device" && h.deviceCounts[c.claims.SubjectID] >= h.cfg.MaxConnsPerDev {
		return domain.ErrRateLimited
	}

	h.clients[c] = struct{}{}
	h.ipCounts[c.ipHash]++
	if c.claims.SubjectType == "device" {
		h.deviceCounts[c.claims.SubjectID]++
	}
	if h.metrics != nil {
		h.metrics.WSConnections.Inc()
	}
	return nil
}

func (h *Hub) Unregister(c *Client) {
	h.mu.Lock()
	if _, ok := h.clients[c]; !ok {
		h.mu.Unlock()
		return
	}
	delete(h.clients, c)
	if h.ipCounts[c.ipHash] <= 1 {
		delete(h.ipCounts, c.ipHash)
	} else {
		h.ipCounts[c.ipHash]--
	}
	if c.claims.SubjectType == "device" {
		if h.deviceCounts[c.claims.SubjectID] <= 1 {
			delete(h.deviceCounts, c.claims.SubjectID)
		} else {
			h.deviceCounts[c.claims.SubjectID]--
		}
	}

	var cancels []context.CancelFunc
	for topic := range c.subs {
		if tb, ok := h.topics[topic]; ok {
			delete(tb.clients, c)
			if len(tb.clients) == 0 {
				cancels = append(cancels, tb.cancel)
				delete(h.topics, topic)
			}
		}
	}
	c.subs = nil
	if h.metrics != nil {
		h.metrics.WSConnections.Dec()
	}
	h.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
}

func (h *Hub) Subscribe(c *Client, topic string) error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return domain.ErrForbidden
	}
	if _, already := c.subs[topic]; already {
		h.mu.Unlock()
		return nil
	}
	if len(c.subs) >= h.cfg.MaxSubsPerConn {
		h.mu.Unlock()
		return domain.ErrRateLimited
	}

	tb, exists := h.topics[topic]
	if !exists {
		subCtx, cancel := context.WithCancel(h.rootCtx)
		ch, unsub, err := h.ps.Subscribe(subCtx, topic)
		if err != nil {
			cancel()
			h.mu.Unlock()
			return err
		}
		tb = &topicBinding{
			clients: make(map[*Client]struct{}),
			cancel: func() {
				cancel()
				unsub()
			},
		}
		h.topics[topic] = tb
		h.wg.Add(1)
		go h.pumpTopic(subCtx, topic, ch)
	}
	tb.clients[c] = struct{}{}
	c.subs[topic] = struct{}{}
	h.mu.Unlock()
	return nil
}

func (h *Hub) Unsubscribe(c *Client, topic string) {
	h.mu.Lock()
	delete(c.subs, topic)
	var cancel context.CancelFunc
	if tb, ok := h.topics[topic]; ok {
		delete(tb.clients, c)
		if len(tb.clients) == 0 {
			cancel = tb.cancel
			delete(h.topics, topic)
		}
	}
	h.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

func (h *Hub) pumpTopic(ctx context.Context, topic string, ch <-chan pubsub.Message) {
	defer h.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			h.fanOut(topic, msg.Payload)
		}
	}
}

func (h *Hub) fanOut(topic string, payload []byte) {
	h.mu.Lock()
	tb, ok := h.topics[topic]
	if !ok {
		h.mu.Unlock()
		return
	}
	targets := make([]*Client, 0, len(tb.clients))
	for c := range tb.clients {
		targets = append(targets, c)
	}
	h.mu.Unlock()

	for _, c := range targets {
		if !c.trySend(payload) {
			// Bounded send buffer full -> disconnect slow consumer immediately.
			c.disconnectSlow()
		}
	}
}

func (h *Hub) ActiveConnections() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// Close gracefully disconnects all clients, stops all pubsub topic pumps, and waits for goroutines to exit.
func (h *Hub) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	h.rootCancel()

	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	cancels := make([]context.CancelFunc, 0, len(h.topics))
	for topic, tb := range h.topics {
		cancels = append(cancels, tb.cancel)
		delete(h.topics, topic)
	}
	h.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	for _, c := range clients {
		c.closeWithReason("server_shutdown")
	}
	h.wg.Wait()
}