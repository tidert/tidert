package sessionstore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

func ReadTranscript(p Paths, sid string) ([]Message, error) {
	if sid == "" {
		return nil, nil
	}
	dir := p.SessionDir(sid)
	snap, _, err := ReadSnapshot(dir)
	if err != nil {
		return nil, err
	}
	jres, jerr := ReadJSONL(p.EventsFile(sid), JSONLBestEffort, "")
	return TranscriptFromParts(snap, jres.Events), jerr
}

func MessagesAfterCutoffPinned(msgs []Message, cutoff uint64, pinned []uint64) []Message {
	if cutoff == 0 || len(pinned) == 0 {
		return MessagesAfterCutoff(msgs, cutoff)
	}
	keep := make(map[uint64]struct{}, len(pinned))
	for _, p := range pinned {
		keep[p] = struct{}{}
	}
	out := make([]Message, 0, len(msgs))
	for i := range msgs {
		if msgs[i].Seq == 0 || msgs[i].Seq > cutoff {
			out = append(out, msgs[i])
			continue
		}
		if _, ok := keep[msgs[i].Seq]; ok {
			out = append(out, msgs[i])
		}
	}
	return out
}

func MessagesAfterCutoff(msgs []Message, cutoff uint64) []Message {
	if cutoff == 0 {
		return msgs
	}
	kept := 0
	for i := range msgs {
		if msgs[i].Seq == 0 || msgs[i].Seq > cutoff {
			kept++
		}
	}
	if kept == len(msgs) {
		return msgs
	}
	out := make([]Message, 0, kept)
	for i := range msgs {
		if msgs[i].Seq == 0 || msgs[i].Seq > cutoff {
			out = append(out, msgs[i])
		}
	}
	return out
}

func MergeMessagesBySeq(a, b []Message) []Message {
	bySeq := make(map[uint64]Message, len(a)+len(b))
	var zero []Message
	for i := range a {
		if a[i].Seq == 0 {
			zero = append(zero, a[i])
			continue
		}
		if _, ok := bySeq[a[i].Seq]; !ok {
			bySeq[a[i].Seq] = a[i]
		}
	}
	for i := range b {
		if b[i].Seq == 0 {
			continue
		}
		if _, ok := bySeq[b[i].Seq]; !ok {
			bySeq[b[i].Seq] = b[i]
		}
	}
	out := make([]Message, 0, len(bySeq)+len(zero))
	for _, m := range bySeq {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return append(out, zero...)
}

func TranscriptFromParts(snap *SessionSnapshot, events []Event) []Message {
	var out []Message
	var cutoff uint64
	if snap != nil {
		out = append(out, snap.Messages...)
		cutoff = snap.CutoffSeq
	}
	for i := range events {
		ev := &events[i]
		if ev.Seq <= cutoff {
			continue
		}
		if ev.Type == EventToolResult && ev.Tool != nil && ev.Tool.CallID != "" {
			out = append(out, ToolResultMessage(ev))
			continue
		}
		if ev.Message == nil {
			continue
		}
		switch ev.Type {
		case EventUserMessage, EventAssistantMessage, EventSystemMessage:
		default:
			continue
		}
		parts, content, toolIDs, atts := NormalizeMessageParts(ev.Message)
		out = append(out, Message{
			Seq:                ev.Seq,
			StepID:             ev.StepID,
			Role:               ev.Message.Role,
			Parts:              parts,
			Content:            content,
			Reasoning:          ev.Message.Reasoning,
			ReasoningStartedAt: ev.Message.ReasoningStartedAt,
			ReasoningEndedAt:   ev.Message.ReasoningEndedAt,
			TsUnixNano:         ev.TsUnixNano,
			ToolCallIDs:        toolIDs,
			Attachments:        atts,
		})
	}
	return out
}

// ExtractEpisodeText strips framing instructions around a compaction handoff
// summary so episodic memory indexes only clean semantic facts and decisions.
func ExtractEpisodeText(summary string) string {
	s := strings.TrimSpace(summary)
	if s == "" {
		return ""
	}
	const openTag, closeTag = "<recap>", "</recap>"
	if i := strings.Index(s, openTag); i >= 0 {
		if j := strings.LastIndex(s, closeTag); j > i {
			s = strings.TrimSpace(s[i+len(openTag) : j])
		}
	}
	return s
}

// RecallEventMessage converts a journal event (user, assistant, tool_result,
// compaction summary, or summary-tree node) into an indexable memory record.
func RecallEventMessage(ev *Event) (Message, bool) {
	if ev == nil || ev.Seq == 0 {
		return Message{}, false
	}
	switch ev.Type {
	case EventToolResult:
		if ev.Tool != nil && ev.Tool.CallID != "" {
			return ToolResultMessage(ev), true
		}
	case EventUserMessage, EventAssistantMessage:
		if ev.Message != nil && ev.Message.Role != "system" {
			parts, content, toolIDs, atts := NormalizeMessageParts(ev.Message)
			return Message{
				Seq:         ev.Seq,
				StepID:      ev.StepID,
				Role:        ev.Message.Role,
				Parts:       parts,
				Content:     content,
				TsUnixNano:  ev.TsUnixNano,
				ToolCallIDs: toolIDs,
				Attachments: atts,
			}, true
		}
	case EventContextCompacted:
		if cc := ev.CtxCompact; cc != nil && cc.CutoffSeq > 0 && cc.Strategy != "unapplied" && cc.Strategy != "aborted" {
			if body := ExtractEpisodeText(cc.Summary); body != "" {
				text := fmt.Sprintf("[episode up to seq %d]\n%s", cc.CutoffSeq, body)
				return Message{
					Seq:        ev.Seq,
					Role:       "episode",
					Content:    text,
					TsUnixNano: ev.TsUnixNano,
					Parts:      []MessagePart{{Type: PartTypeText, Text: text}},
				}, true
			}
		}
	case EventContextNodeSummarized:
		if tn := ev.TreeNode; tn != nil && tn.ToSeq > 0 {
			if body := strings.TrimSpace(tn.Text); body != "" {
				text := fmt.Sprintf("[episode seq %d..%d]\n%s", tn.FromSeq, tn.ToSeq, body)
				return Message{
					Seq:        ev.Seq,
					Role:       "episode",
					Content:    text,
					TsUnixNano: ev.TsUnixNano,
					Parts:      []MessagePart{{Type: PartTypeText, Text: text}},
				}, true
			}
		}
	}
	return Message{}, false
}

// StreamRecallMessages streams indexable messages and episodic summaries for sid
// with Seq > afterSeq line-by-line from disk, avoiding loading the entire
// events.jsonl file into memory on multi-month sessions.
func StreamRecallMessages(p Paths, sid string, afterSeq uint64, fn func(Message) bool) error {
	if sid == "" || p.Root == "" || fn == nil {
		return nil
	}
	dir := p.SessionDir(sid)
	var cutoff uint64
	if snap, _, err := ReadSnapshot(dir); err == nil && snap != nil {
		cutoff = snap.CutoffSeq
		if afterSeq < cutoff {
			for i := range snap.Messages {
				m := &snap.Messages[i]
				if m.Seq > afterSeq && m.Role != "system" {
					if !fn(*m) {
						return nil
					}
				}
			}
			for i := range snap.TreeNodes {
				tn := &snap.TreeNodes[i]
				seq := tn.AtSeq
				if seq == 0 {
					seq = tn.ToSeq
				}
				if seq > afterSeq && seq <= cutoff && strings.TrimSpace(tn.Text) != "" {
					text := fmt.Sprintf("[episode seq %d..%d]\n%s", tn.FromSeq, tn.ToSeq, strings.TrimSpace(tn.Text))
					if !fn(Message{Seq: seq, Role: "episode", Content: text, Parts: []MessagePart{{Type: PartTypeText, Text: text}}}) {
						return nil
					}
				}
			}
			if cc := snap.ContextCompaction; cc != nil && cc.CutoffSeq > 0 {
				seq := cc.AtSeq
				if seq == 0 {
					seq = cc.CutoffSeq
				}
				if seq > afterSeq && seq <= cutoff {
					if body := ExtractEpisodeText(cc.Summary); body != "" {
						text := fmt.Sprintf("[episode up to seq %d]\n%s", cc.CutoffSeq, body)
						if !fn(Message{Seq: seq, Role: "episode", Content: text, TsUnixNano: cc.TsUnixNano, Parts: []MessagePart{{Type: PartTypeText, Text: text}}}) {
							return nil
						}
					}
				}
			}
		}
	}

	f, err := os.Open(p.EventsFile(sid))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()

	minSeq := max(afterSeq, cutoff)
	reader := bufio.NewReaderSize(f, 64<<10)
	type seqHead struct {
		Seq  uint64    `json:"seq"`
		Type EventType `json:"type"`
	}
	for {
		line, rerr := reader.ReadBytes('\n')
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			var h seqHead
			if json.Unmarshal(line, &h) == nil && h.Seq > minSeq {
				switch h.Type {
				case EventUserMessage, EventAssistantMessage, EventToolResult, EventContextCompacted, EventContextNodeSummarized:
					var ev Event
					if json.Unmarshal(line, &ev) == nil {
						if msg, ok := RecallEventMessage(&ev); ok {
							if !fn(msg) {
								return nil
							}
						}
					}
				}
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return nil
			}
			return rerr
		}
	}
}
