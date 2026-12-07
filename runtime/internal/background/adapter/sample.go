package adapter

import (
	"fmt"
	"time"
)

func SampleEvent(adapterName, provider string, now time.Time, override map[string]any) (Event, error) {
	if provider == "" {
		return Event{}, fmt.Errorf("provider is required")
	}
	if now.IsZero() {
		now = time.Now()
	}
	stamp := now.UTC().Format(time.RFC3339)
	ev := Event{Provider: provider, Adapter: adapterName, DedupKey: provider + ":manual:" + stamp}

	switch adapterName {
	case "cron":
		ev.Source = "cron"
		ev.Payload = map[string]any{"scheduled_for": stamp}
	case "webhook":
		ev.Source = "127.0.0.1"
		ev.Payload = map[string]any{}
		ev.Metadata = map[string]any{"path": "/hooks/" + provider}
	case "rss":
		ev.Source = "https://example.com/feed.xml"
		ev.Message = "Sample feed item"
		ev.Payload = map[string]any{
			"title":     "Sample feed item",
			"link":      "https://example.com/sample",
			"summary":   "A sample entry produced by a manual run.",
			"published": stamp,
			"id":        "manual-" + stamp,
		}
	case "telegram":
		ev.Source = "1"
		ev.Message = "manual run"
		ev.Payload = map[string]any{
			"update_id": 1,
			"message": map[string]any{
				"message_id": 1,
				"date":       now.UTC().Unix(),
				"text":       "manual run",
				"chat":       map[string]any{"id": 1, "type": "private"},
			},
		}
		ev.ReplyRef = map[string]any{"chat_id": "1", "provider": provider}
	case "discord":
		ev.Source = "0"
		ev.Message = "manual run"
		ev.Payload = map[string]any{
			"id":         "0",
			"channel_id": "0",
			"content":    "manual run",
			"author":     map[string]any{"id": "0", "username": "manual"},
		}
		ev.ReplyRef = map[string]any{"channel_id": "0", "provider": provider}
	case "whatsapp":
		ev.Source = "10000000000"
		ev.Message = "manual run"
		ev.Payload = map[string]any{
			"entry": []any{map[string]any{
				"changes": []any{map[string]any{
					"value": map[string]any{
						"metadata": map[string]any{"phone_number_id": "0"},
						"messages": []any{map[string]any{
							"id":   "manual",
							"from": "10000000000",
							"text": map[string]any{"body": "manual run"},
						}},
					},
				}},
			}},
		}
		ev.ReplyRef = map[string]any{"to": "10000000000", "phone_number_id": "0", "provider": provider}
	case "connector":
		// A synthetic connector event carrying the common fields a connector
		// trigger's default message references, so a manual fire exercises the
		// real activation path. The caller (ops.fireTrigger) overrides connector
		// and trigger with this trigger's actual values.
		ev.Source = "manual.connector"
		ev.Message = "manual run"
		ev.Payload = map[string]any{
			"connector":  "manual",
			"trigger":    "manual",
			"from":       "someone@example.com",
			"subject":    "Manual test event",
			"snippet":    "This is a manually fired test event.",
			"message_id": "manual-" + stamp,
			"thread_id":  "manual-" + stamp,
			"date":       stamp,
		}
	case "primitives":
		ev.Source = "manual"
		ev.Message = "manual run"
		ev.Payload = map[string]any{"message": "manual run"}
	default:
		return Event{}, fmt.Errorf("adapter %q cannot be fired manually", adapterName)
	}

	for k, v := range override {
		ev.Payload[k] = v
	}
	if msg, ok := ev.Payload["message"].(string); ok && msg != "" {
		ev.Message = msg
	}
	return ev, nil
}
