package server

import (
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func eventText(m *sessionstore.MessagePayload) string {
	if m == nil {
		return ""
	}
	if t := strings.TrimSpace(m.Content); t != "" {
		return t
	}
	var b strings.Builder
	for _, p := range m.Parts {
		if p.Type == "text" || (p.Type == "" && p.Text != "") {
			b.WriteString(p.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

func eventToolCalls(m *sessionstore.MessagePayload) []string {
	if m == nil {
		return nil
	}
	ids := append([]string{}, m.ToolCallIDs...)
	for _, p := range m.Parts {
		if p.ToolCall != nil {
			ids = append(ids, "call")
		}
	}
	return ids
}

func visitorView(events []sessionstore.Event, transcript []sessionstore.Message) ([]sessionstore.Event, []sessionstore.Message) {
	var msgs []sessionstore.Message
	var at []int
	for i := range events {
		ev := &events[i]
		if ev.Message == nil || (ev.Message.Role != "assistant" && ev.Message.Role != "user") {
			continue
		}
		msgs = append(msgs, sessionstore.Message{Role: ev.Message.Role, Content: eventText(ev.Message), ToolCallIDs: eventToolCalls(ev.Message)})
		at = append(at, i)
	}
	drop := map[int]bool{}
	for j := range msgs {
		if msgs[j].Role == "assistant" && strings.TrimSpace(msgs[j].Content) != "" {
			if _, ok := customerText(msgs, j); !ok && len(msgs[j].ToolCallIDs) > 0 {
				drop[at[j]] = true
			}
		}
	}
	outEvents := events
	if len(drop) > 0 {
		outEvents = make([]sessionstore.Event, 0, len(events))
		for i := range events {
			if drop[i] {
				ev := events[i]
				m := *ev.Message
				m.Content = ""
				var parts []sessionstore.MessagePart
				for _, p := range m.Parts {
					if p.Type != "text" {
						parts = append(parts, p)
					}
				}
				m.Parts = parts
				ev.Message = &m
				outEvents = append(outEvents, ev)
				continue
			}
			outEvents = append(outEvents, events[i])
		}
	}
	outMsgs := make([]sessionstore.Message, 0, len(transcript))
	for i := range transcript {
		m := transcript[i]
		if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			if _, ok := customerText(transcript, i); !ok && len(m.ToolCallIDs) > 0 {
				m.Content = ""
			}
		}
		outMsgs = append(outMsgs, m)
	}
	return outEvents, outMsgs
}
