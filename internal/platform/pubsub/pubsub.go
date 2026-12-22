package pubsub

import "context"

type Message struct {
	Topic   string
	Payload []byte
}

// PubSub abstracts topic fan-out for live WebSocket broadcasts.
type PubSub interface {
	Publish(ctx context.Context, topic string, payload []byte) error
	Subscribe(ctx context.Context, topic string) (<-chan Message, func(), error)
	Close() error
}
