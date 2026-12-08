package runtime

import (
	"fmt"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

const maxMessageBytes = 100 * 1024

func snipOversizedMessages(msgs []llm.ChatMessage, maxBytes int) {
	if maxBytes <= 0 {
		return
	}
	for i := range msgs {
		if len(msgs[i].Content) > maxBytes {
			msgs[i].Content = snipText(msgs[i].Content, maxBytes)
		}
		for j := range msgs[i].Parts {
			if len(msgs[i].Parts[j].Text) > maxBytes {
				msgs[i].Parts[j].Text = snipText(msgs[i].Parts[j].Text, maxBytes)
			}
		}
	}
}

func snipText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	const markerRoom = 80
	head := (maxBytes - markerRoom) / 2
	if head < 0 {
		head = 0
	}
	tail := maxBytes - markerRoom - head
	if tail < 0 {
		tail = 0
	}
	dropped := len(s) - head - tail
	return s[:head] +
		fmt.Sprintf("\n…[%d bytes truncated — oversized message clipped]…\n", dropped) +
		s[len(s)-tail:]
}
