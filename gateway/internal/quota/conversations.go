package quota

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const DefaultConversationRetentionDays = 90

type conversation struct {
	started  time.Time
	saved    float64
	local    float64
	inflight int
	lastUsed time.Time
	idle     time.Duration
	loaded   bool
}

func (d *Definition) LimitsConversations() bool {
	return (d.MessagesPerSession != nil && *d.MessagesPerSession > 0) ||
		(d.SessionDurationSecs != nil && *d.SessionDurationSecs > 0)
}

func (e *Engine) SetConversationRetention(d time.Duration) {
	if d > 0 {
		e.convRetention = d
	}
}

func (e *Engine) loadConversation(ctx context.Context, userID, sid string) (started time.Time, messages float64, ok bool) {
	if e.pool == nil {
		return time.Time{}, 0, true
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	var startedNS int64
	err := e.pool.QueryRow(ctx, `SELECT started_ns, messages FROM gateway_session_usage WHERE user_id = $1 AND session_id = $2`, userID, sid).Scan(&startedNS, &messages)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, 0, true
	}
	if err != nil {
		return time.Time{}, 0, false
	}
	return time.Unix(0, startedNS).UTC(), messages, true
}

func (e *Engine) admitTurn(ctx context.Context, userID, sid string, def *Definition, now time.Time) (func(), *BlockInfo) {
	if !e.convsUsed.Load() {
		e.convsUsed.Store(true)
	}
	sh := e.shard(userID)
	sh.mu.RLock()
	c := sh.convs[userID][sid]
	sh.mu.RUnlock()
	var startedDB time.Time
	var savedDB float64
	loaded := true
	if c == nil {
		startedDB, savedDB, loaded = e.loadConversation(ctx, userID, sid)
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	m := sh.convs[userID]
	if m == nil {
		m = make(map[string]*conversation)
		sh.convs[userID] = m
	}
	c = m[sid]
	if c == nil {
		c = &conversation{started: now, saved: savedDB, loaded: loaded}
		if !startedDB.IsZero() {
			c.started = startedDB
		}
		m[sid] = c
	}
	c.lastUsed = now
	c.idle = def.SessionIdle()
	if d := def.SessionDurationSecs; d != nil && *d > 0 {
		limit := time.Duration(*d) * time.Second
		if elapsed := now.Sub(c.started); elapsed >= limit {
			return nil, &BlockInfo{
				UserID:       userID,
				BlockedUntil: c.started.Add(limit),
				Reason:       "session_duration_exceeded",
				Metric:       "session_duration_seconds",
				Window:       "session",
				Limit:        float64(*d),
				Actual:       elapsed.Seconds(),
			}
		}
	}
	if n := def.MessagesPerSession; n != nil && *n > 0 {
		if used := c.saved + c.local + float64(c.inflight); used >= float64(*n) {
			return nil, &BlockInfo{
				UserID:       userID,
				BlockedUntil: now,
				Reason:       "session_messages_exceeded",
				Metric:       "messages_per_session",
				Window:       "session",
				Limit:        float64(*n),
				Actual:       used,
			}
		}
	}
	c.inflight++
	return func() {
		sh.mu.Lock()
		c.inflight--
		sh.mu.Unlock()
	}, nil
}

func (e *Engine) RecordConversationMessage(userID, sid string) {
	if sid == "" || !e.convsUsed.Load() {
		return
	}
	sh := e.shard(userID)
	sh.mu.Lock()
	if c := sh.convs[userID][sid]; c != nil {
		c.local++
	}
	sh.mu.Unlock()
}

type convDelta struct {
	userID, sid string
	started     time.Time
	sent        float64
	c           *conversation
	sh          *shard
}

func (e *Engine) syncConversations(ctx context.Context) error {
	now := time.Now().UTC()
	var pending []convDelta
	for _, sh := range e.shards {
		sh.mu.RLock()
		for uid, m := range sh.convs {
			for sid, c := range m {
				if c.local > 0 || !c.loaded {
					pending = append(pending, convDelta{uid, sid, c.started, c.local, c, sh})
				}
			}
		}
		sh.mu.RUnlock()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	const chunk = 500
	for start := 0; start < len(pending); start += chunk {
		part := pending[start:min(start+chunk, len(pending))]
		var q strings.Builder
		q.WriteString("INSERT INTO gateway_session_usage (user_id, session_id, started_ns, messages, updated_ns) VALUES ")
		args := make([]any, 0, 5*len(part))
		index := make(map[[2]string]convDelta, len(part))
		for i, p := range part {
			if i > 0 {
				q.WriteString(", ")
			}
			n := len(args)
			fmt.Fprintf(&q, "($%d, $%d, $%d, $%d, $%d)", n+1, n+2, n+3, n+4, n+5)
			args = append(args, p.userID, p.sid, p.started.UnixNano(), p.sent, now.UnixNano())
			index[[2]string{p.userID, p.sid}] = p
		}
		q.WriteString(` ON CONFLICT (user_id, session_id) DO UPDATE SET
			messages = gateway_session_usage.messages + EXCLUDED.messages,
			started_ns = LEAST(gateway_session_usage.started_ns, EXCLUDED.started_ns),
			updated_ns = EXCLUDED.updated_ns
			RETURNING user_id, session_id, messages, started_ns`)
		rows, err := e.pool.Query(ctx, q.String(), args...)
		if err != nil {
			return err
		}
		type total struct {
			p        convDelta
			messages float64
			started  int64
		}
		var totals []total
		for rows.Next() {
			var uid, sid string
			var t total
			if err := rows.Scan(&uid, &sid, &t.messages, &t.started); err != nil {
				rows.Close()
				return err
			}
			t.p = index[[2]string{uid, sid}]
			totals = append(totals, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, t := range totals {
			if t.p.c == nil {
				continue
			}
			t.p.sh.mu.Lock()
			t.p.c.local -= t.p.sent
			t.p.c.saved = t.messages
			t.p.c.started = time.Unix(0, t.started).UTC()
			t.p.c.loaded = true
			t.p.sh.mu.Unlock()
		}
	}
	since := e.lastConvSync.Add(-e.flushInterval)
	if e.lastConvSync.IsZero() {
		since = now.Add(-2 * e.flushInterval)
	}
	e.lastConvSync = now
	rows, err := e.pool.Query(ctx, `SELECT user_id, session_id, messages, started_ns FROM gateway_session_usage WHERE updated_ns > $1`, since.UnixNano())
	if err != nil {
		return err
	}
	for rows.Next() {
		var uid, sid string
		var messages float64
		var started int64
		if err := rows.Scan(&uid, &sid, &messages, &started); err != nil {
			rows.Close()
			return err
		}
		sh := e.shard(uid)
		sh.mu.Lock()
		if c := sh.convs[uid][sid]; c != nil && c.loaded {
			if messages > c.saved {
				c.saved = messages
			}
			if s := time.Unix(0, started).UTC(); s.Before(c.started) {
				c.started = s
			}
		}
		sh.mu.Unlock()
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if now.Sub(e.lastConvPurge) >= time.Hour {
		if _, err := e.pool.Exec(ctx, `DELETE FROM gateway_session_usage WHERE updated_ns < $1`, now.Add(-e.convRetention).UnixNano()); err != nil {
			return err
		}
		e.lastConvPurge = now
	}
	return nil
}

func (e *Engine) pruneConversations(now time.Time) {
	for _, sh := range e.shards {
		sh.mu.Lock()
		for uid, m := range sh.convs {
			for sid, c := range m {
				if c.inflight == 0 && c.local == 0 && c.loaded && now.Sub(c.lastUsed) > c.idle {
					delete(m, sid)
				}
			}
			if len(m) == 0 {
				delete(sh.convs, uid)
			}
		}
		sh.mu.Unlock()
	}
}
