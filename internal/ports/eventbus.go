package ports

import "context"

type Event struct {
	Topic    string         `json:"topic"`
	Type     string         `json:"type"`
	Source   string         `json:"source,omitempty"`
	Data     any            `json:"data,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

type EventHandlerFunc func(ctx context.Context, evt Event) error

type EventBus interface {
	Publish(ctx context.Context, evt Event) error
	Subscribe(topic string, handler EventHandlerFunc) (unsubscribe func(), err error)
	Close(ctx context.Context) error
}
