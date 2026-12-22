package pubsub

import (
	"context"
	"fmt"
	"sync"

	"github.com/redis/go-redis/v9"
)

type RedisPubSub struct {
	client *redis.Client
}

func NewRedisPubSub(client *redis.Client) *RedisPubSub {
	return &RedisPubSub{client: client}
}

func (r *RedisPubSub) Publish(ctx context.Context, topic string, payload []byte) error {
	if err := r.client.Publish(ctx, "bus:"+topic, payload).Err(); err != nil {
		return fmt.Errorf("redis publish: %w", err)
	}
	return nil
}

func (r *RedisPubSub) Subscribe(ctx context.Context, topic string) (<-chan Message, func(), error) {
	ps := r.client.Subscribe(ctx, "bus:"+topic)
	if _, err := ps.Receive(ctx); err != nil {
		_ = ps.Close()
		return nil, nil, fmt.Errorf("redis subscribe: %w", err)
	}

	out := make(chan Message, 64)
	var once sync.Once
	cancelCtx, cancel := context.WithCancel(ctx)
	unsub := func() {
		once.Do(func() {
			cancel()
			_ = ps.Close()
		})
	}

	go func() {
		defer close(out)
		ch := ps.Channel()
		for {
			select {
			case <-cancelCtx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				select {
				case out <- Message{Topic: topic, Payload: []byte(msg.Payload)}:
				default:
				}
			}
		}
	}()

	return out, unsub, nil
}

func (r *RedisPubSub) Close() error {
	return nil
}