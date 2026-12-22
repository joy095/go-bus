package pubsub

import (
	"context"
	"sync"
)

type MemoryPubSub struct {
	mu     sync.RWMutex
	subs   map[string]map[chan Message]struct{}
	closed bool
}

func NewMemoryPubSub() *MemoryPubSub {
	return &MemoryPubSub{
		subs: make(map[string]map[chan Message]struct{}),
	}
}

func (m *MemoryPubSub) Publish(_ context.Context, topic string, payload []byte) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil
	}
	msg := Message{Topic: topic, Payload: append([]byte(nil), payload...)}
	for ch := range m.subs[topic] {
		select {
		case ch <- msg:
		default:
			// Non-blocking fan-out: slow hub consumer drops/handles backpressure downstream.
		}
	}
	return nil
}

func (m *MemoryPubSub) Subscribe(ctx context.Context, topic string) (<-chan Message, func(), error) {
	ch := make(chan Message, 64)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		close(ch)
		return ch, func() {}, nil
	}
	if _, ok := m.subs[topic]; !ok {
		m.subs[topic] = make(map[chan Message]struct{})
	}
	m.subs[topic][ch] = struct{}{}
	m.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			m.mu.Lock()
			if set, ok := m.subs[topic]; ok {
				delete(set, ch)
				if len(set) == 0 {
					delete(m.subs, topic)
				}
			}
			m.mu.Unlock()
			close(ch)
		})
	}

	go func() {
		<-ctx.Done()
		unsub()
	}()

	return ch, unsub, nil
}

func (m *MemoryPubSub) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	for topic, set := range m.subs {
		for ch := range set {
			close(ch)
		}
		delete(m.subs, topic)
	}
	return nil
}