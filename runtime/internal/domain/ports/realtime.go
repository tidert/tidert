package ports

import "context"

type RealtimeMessage struct {
	Namespace string `json:"namespace,omitempty"`
	Room      string `json:"room,omitempty"`
	Event     string `json:"event"`
	Data      any    `json:"data"`
}

type RealtimeClient interface {
	ID() string
	Rooms() []string
	Join(room string) error
	Leave(room string) error
	Emit(event string, data any) error
	Disconnect()
	Auth() map[string]any
}

type ConnectionHandler func(ctx context.Context, client RealtimeClient) error

type DisconnectHandler func(clientID string)

type EventHandler func(ctx context.Context, client RealtimeClient, data any) error

type AuthHandler func(ctx context.Context, token string, metadata map[string]any) error

type RealtimeServer interface {
	SetAuthHandler(h AuthHandler)
	OnConnection(h ConnectionHandler)
	OnDisconnection(h DisconnectHandler)
	OnEvent(event string, h EventHandler)
	Emit(ctx context.Context, namespace, room, event string, data any) error
	Broadcast(ctx context.Context, namespace, event string, data any) error
	Close(ctx context.Context) error
}
