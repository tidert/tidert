package traces

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Cause struct {
	Kind     string         `json:"kind"`
	Step     string         `json:"step"`
	Code     string         `json:"code"`
	Message  string         `json:"message"`
	Count    int            `json:"count"`
	Traces   int            `json:"traces"`
	Sessions int            `json:"sessions"`
	Users    int            `json:"users"`
	FirstNs  int64          `json:"first_ns"`
	LastNs   int64          `json:"last_ns"`
	PerDay   map[string]int `json:"per_day"`
	Recent   []string       `json:"recent_traces"`
	traces   map[string]bool
	sessions map[string]bool
	users    map[string]bool
}

var codeField = regexp.MustCompile(`"code"\s*:\s*"([^"]{1,80})"`)

func stepOf(name string) (kind, step string) {
	switch {
	case strings.HasPrefix(name, "tool "):
		return "tool", strings.TrimPrefix(name, "tool ")
	case strings.HasPrefix(name, "chat "):
		return "model", strings.TrimPrefix(name, "chat ")
	case strings.HasPrefix(name, "agent"):
		return "agent", name
	}
	return "runtime", name
}

func codeOf(kind, msg string) string {
	if m := codeField.FindStringSubmatch(msg); m != nil {
		return m[1]
	}
	if kind == "model" {
		head, _, _ := strings.Cut(msg, " — ")
		return strings.TrimSpace(head)
	}
	return ""
}

func messageOf(kind, msg string) string {
	if kind == "model" {
		if _, detail, ok := strings.Cut(msg, " — "); ok {
			msg = detail
		} else {
			return msg
		}
	}
	return errorKey(msg)
}

func (s *Store) Failures(ctx context.Context, sinceNs int64, limit int) ([]Cause, int, error) {
	rows, err := s.pool.Query(ctx, `SELECT trace_id, name, start_ns, COALESCE(status_message, ''), COALESCE(session_id, ''), COALESCE(user_id, '')
		FROM gateway_trace_spans
		WHERE start_ns >= $1 AND is_error
		ORDER BY start_ns DESC LIMIT $2`, sinceNs, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	byKey := map[[4]string]*Cause{}
	sampled := 0
	for rows.Next() {
		var traceID, name, msg, session, user string
		var start int64
		if err := rows.Scan(&traceID, &name, &start, &msg, &session, &user); err != nil {
			return nil, 0, err
		}
		sampled++
		kind, step := stepOf(name)
		code := codeOf(kind, msg)
		message := messageOf(kind, msg)
		if strings.TrimSpace(msg) == "" {
			message = "no reason recorded"
		}
		k := [4]string{kind, step, code, message}
		c := byKey[k]
		if c == nil {
			c = &Cause{Kind: kind, Step: step, Code: code, Message: message, FirstNs: start, LastNs: start, PerDay: map[string]int{}, Recent: []string{}, traces: map[string]bool{}, sessions: map[string]bool{}, users: map[string]bool{}}
			byKey[k] = c
		}
		c.Count++
		c.FirstNs = min(c.FirstNs, start)
		c.LastNs = max(c.LastNs, start)
		c.PerDay[time.Unix(0, start).UTC().Format("2006-01-02")]++
		if !c.traces[traceID] {
			c.traces[traceID] = true
			if len(c.Recent) < 5 {
				c.Recent = append(c.Recent, traceID)
			}
		}
		if session != "" {
			c.sessions[session] = true
		}
		if user != "" {
			c.users[user] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	out := make([]Cause, 0, len(byKey))
	for _, c := range byKey {
		c.Traces, c.Sessions, c.Users = len(c.traces), len(c.sessions), len(c.users)
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].LastNs > out[j].LastNs
	})
	return out, sampled, nil
}
