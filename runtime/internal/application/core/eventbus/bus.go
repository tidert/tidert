package eventbus

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/tidert/tidert/runtime/internal/domain/ports"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
)

var ErrBusClosed = errors.New("eventbus: bus is closed")
var ErrBusFull = errors.New("eventbus: channel full, event dropped")

const (
	defaultWorkerCount = 4

	defaultChannelSize = 1024
)

type Bus struct {
	mu          sync.RWMutex
	subscribers map[string][]ports.EventHandlerFunc
	closed      bool
	logger      *slog.Logger

	events  chan ports.Event
	workers int

	published   atomic.Uint64
	delivered   atomic.Uint64
	dropped     atomic.Uint64
	handlerErrs atomic.Uint64
}

func New(logger *slog.Logger) *Bus {
	if logger == nil {
		logger = slog.Default()
	}
	b := &Bus{
		subscribers: make(map[string][]ports.EventHandlerFunc),
		logger:      logger,
		events:      make(chan ports.Event, defaultChannelSize),
		workers:     defaultWorkerCount,
	}
	b.startWorkers()
	return b
}

func (b *Bus) startWorkers() {
	for i := 0; i < b.workers; i++ {
		safego.Go("eventbus.worker", func() { b.worker() })
	}
}

func (b *Bus) worker() {
	for evt := range b.events {
		b.mu.RLock()
		if b.closed {
			b.mu.RUnlock()
			return
		}
		var handlers []ports.EventHandlerFunc
		if h, ok := b.subscribers[evt.Topic]; ok {
			handlers = append(handlers, h...)
		}
		if h, ok := b.subscribers[""]; ok {
			handlers = append(handlers, h...)
		}
		b.mu.RUnlock()

		for _, h := range handlers {
			if err := callHandler(h, evt); err != nil {
				b.handlerErrs.Add(1)
				b.logger.Warn("eventbus: handler error",
					slog.String("topic", evt.Topic),
					slog.String("type", evt.Type),
					slog.String("err", err.Error()))
			}
			b.delivered.Add(1)
		}
	}
}

func (b *Bus) Publish(_ context.Context, evt ports.Event) error {
	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return ErrBusClosed
	}
	b.mu.RUnlock()

	select {
	case b.events <- evt:
		b.published.Add(1)
		return nil
	default:
		b.dropped.Add(1)
		b.logger.Warn("eventbus: channel full, event dropped",
			slog.String("topic", evt.Topic),
			slog.String("type", evt.Type))
		return ErrBusFull
	}
}

func (b *Bus) Subscribe(topic string, handler ports.EventHandlerFunc) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrBusClosed
	}
	b.subscribers[topic] = append(b.subscribers[topic], handler)
	topicCopy := topic
	handlerIdx := len(b.subscribers[topic]) - 1
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if handlers, ok := b.subscribers[topicCopy]; ok {
			b.subscribers[topicCopy] = append(handlers[:handlerIdx], handlers[handlerIdx+1:]...)
		}
	}, nil
}

func (b *Bus) Close(_ context.Context) error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	close(b.events)
	return nil
}

func (b *Bus) Stats() map[string]uint64 {
	return map[string]uint64{
		"published":    b.published.Load(),
		"delivered":    b.delivered.Load(),
		"dropped":      b.dropped.Load(),
		"handler_errs": b.handlerErrs.Load(),
	}
}

var _ ports.EventBus = (*Bus)(nil)

func callHandler(h ports.EventHandlerFunc, evt ports.Event) (err error) {
	defer safego.RecoverErr("eventbus.handler", &err)
	return h(context.Background(), evt)
}
