package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/tidert/tidert/gateway/internal/db"
)

type Entry struct {
	ID         int64     `json:"id"`
	At         time.Time `json:"at"`
	ActorID    string    `json:"actor_id"`
	ActorEmail string    `json:"actor_email"`
	ActorKind  string    `json:"actor_kind"`
	Method     string    `json:"method"`
	Route      string    `json:"route"`
	Path       string    `json:"path"`
	TargetKind string    `json:"target_kind"`
	TargetID   string    `json:"target_id"`
	Fields     []string  `json:"fields"`
	Status     int       `json:"status"`
	Duration   int64     `json:"duration_ns"`
	IP         string    `json:"ip"`
	UserAgent  string    `json:"user_agent"`
	Instance   string    `json:"instance_id"`
}

const (
	queueSize = 8192
	batchSize = 100
)

type Recorder struct {
	DB       *db.Pool
	Instance string

	queue   chan Entry
	once    sync.Once
	done    chan struct{}
	stopped atomic.Bool
	written atomic.Int64
	failed  atomic.Int64
}

func (r *Recorder) init() {
	r.once.Do(func() {
		r.queue = make(chan Entry, queueSize)
		r.done = make(chan struct{})
	})
}

func (r *Recorder) Start(ctx context.Context) {
	if r == nil || r.DB == nil {
		return
	}
	r.init()
	go func() {
		defer close(r.done)
		for {
			select {
			case e := <-r.queue:
				r.flush(r.drain([]Entry{e}))
			case <-ctx.Done():
				r.stopped.Store(true)
				for b := r.drain(nil); len(b) > 0; b = r.drain(nil) {
					r.flush(b)
				}
				return
			}
		}
	}()
}

func (r *Recorder) Wait(timeout time.Duration) {
	if r == nil || r.done == nil {
		return
	}
	select {
	case <-r.done:
	case <-time.After(timeout):
	}
}

func (r *Recorder) drain(batch []Entry) []Entry {
	for len(batch) < batchSize {
		select {
		case e := <-r.queue:
			batch = append(batch, e)
		default:
			return batch
		}
	}
	return batch
}

func (r *Recorder) Record(e Entry) {
	if r == nil || r.DB == nil {
		return
	}
	r.init()
	if e.Instance == "" {
		e.Instance = r.Instance
	}
	if r.stopped.Load() {
		r.flush([]Entry{e})
		return
	}
	select {
	case r.queue <- e:
	default:
		r.flush([]Entry{e})
	}
}

func (r *Recorder) Stats() (written, failed int64) {
	if r == nil {
		return 0, 0
	}
	return r.written.Load(), r.failed.Load()
}

func (r *Recorder) flush(batch []Entry) {
	if len(batch) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := Insert(ctx, r.DB, batch); err != nil {
		r.failed.Add(int64(len(batch)))
		for _, e := range batch {
			log.Error().Err(err).Str("actor", e.ActorID).Str("method", e.Method).Str("path", e.Path).Int("status", e.Status).Msg("audit entry not stored")
		}
		return
	}
	r.written.Add(int64(len(batch)))
}

const columns = 15

func Insert(ctx context.Context, pool *db.Pool, batch []Entry) error {
	var sb strings.Builder
	sb.WriteString(`INSERT INTO gateway_admin_audit (at_ns, actor_id, actor_email, actor_kind, method, route, path, target_kind, target_id, fields, status, duration_ns, ip, user_agent, instance_id) VALUES `)
	args := make([]any, 0, len(batch)*columns)
	for i, e := range batch {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(")
		for c := 0; c < columns; c++ {
			if c > 0 {
				sb.WriteString(", ")
			}
			fmt.Fprintf(&sb, "$%d", i*columns+c+1)
		}
		sb.WriteString(")")
		fields := ""
		if len(e.Fields) > 0 {
			b, _ := json.Marshal(e.Fields)
			fields = string(b)
		}
		at := e.At
		if at.IsZero() {
			at = time.Now()
		}
		args = append(args, at.UnixNano(), e.ActorID, e.ActorEmail, e.ActorKind, e.Method, e.Route, e.Path, e.TargetKind, e.TargetID, fields, e.Status, e.Duration, e.IP, clip(e.UserAgent, 300), e.Instance)
	}
	_, err := pool.Exec(ctx, sb.String(), args...)
	return err
}

var maxTime = time.Unix(0, math.MaxInt64)

func ns(t time.Time) int64 {
	if t.IsZero() || t.Before(time.Unix(0, 0)) {
		return 0
	}
	if t.After(maxTime) {
		return math.MaxInt64
	}
	return t.UnixNano()
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

type Filter struct {
	From       time.Time
	Until      time.Time
	Actor      string
	TargetKind string
	TargetID   string
	Query      string
	FailedOnly bool
	Before     int64
	Limit      int
}

type Page struct {
	Entries []Entry `json:"entries"`
	Next    string  `json:"next_cursor,omitempty"`
}

func List(ctx context.Context, pool *db.Pool, f Filter) (Page, error) {
	where := []string{"at_ns >= $1", "at_ns < $2"}
	args := []any{ns(f.From), ns(f.Until)}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if f.Actor != "" {
		add("(actor_id = ? OR actor_email = ?)", f.Actor)
	}
	if f.TargetKind != "" {
		add("target_kind = ?", f.TargetKind)
	}
	if f.TargetID != "" {
		add("target_id = ?", f.TargetID)
	}
	if f.Query != "" {
		add("(LOWER(path) LIKE ? OR LOWER(actor_email) LIKE ? OR LOWER(actor_id) LIKE ? OR LOWER(fields) LIKE ?)", "%"+strings.ToLower(f.Query)+"%")
	}
	if f.FailedOnly {
		where = append(where, "(status < 200 OR status >= 300)")
	}
	if f.Before > 0 {
		add("id < ?", f.Before)
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	args = append(args, limit+1)
	rows, err := pool.Query(ctx, `
		SELECT id, at_ns, actor_id, actor_email, actor_kind, method, route, path, target_kind, target_id, fields, status, duration_ns, ip, user_agent, instance_id
		FROM gateway_admin_audit
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY id DESC
		LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	out := Page{Entries: []Entry{}}
	for rows.Next() {
		var e Entry
		var at int64
		var fields string
		if err := rows.Scan(&e.ID, &at, &e.ActorID, &e.ActorEmail, &e.ActorKind, &e.Method, &e.Route, &e.Path, &e.TargetKind, &e.TargetID, &fields, &e.Status, &e.Duration, &e.IP, &e.UserAgent, &e.Instance); err != nil {
			return Page{}, err
		}
		e.At = time.Unix(0, at).UTC()
		e.Fields = []string{}
		if fields != "" {
			_ = json.Unmarshal([]byte(fields), &e.Fields)
		}
		out.Entries = append(out.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	if len(out.Entries) > limit {
		out.Entries = out.Entries[:limit]
		out.Next = strconv.FormatInt(out.Entries[limit-1].ID, 10)
	}
	return out, nil
}

type Facets struct {
	Actors  []Count `json:"actors"`
	Targets []Count `json:"targets"`
	Total   int64   `json:"total"`
	Failed  int64   `json:"failed"`
}

type Count struct {
	Value string `json:"value"`
	Label string `json:"label"`
	N     int64  `json:"n"`
}

func Summarize(ctx context.Context, pool *db.Pool, from, until time.Time) (Facets, error) {
	out := Facets{Actors: []Count{}, Targets: []Count{}}
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(CASE WHEN status < 200 OR status >= 300 THEN 1 ELSE 0 END), 0)
		FROM gateway_admin_audit WHERE at_ns >= $1 AND at_ns < $2
	`, ns(from), ns(until)).Scan(&out.Total, &out.Failed); err != nil {
		return out, err
	}
	rows, err := pool.Query(ctx, `
		SELECT actor_id, MAX(actor_email), COUNT(*) FROM gateway_admin_audit
		WHERE at_ns >= $1 AND at_ns < $2 GROUP BY actor_id ORDER BY COUNT(*) DESC LIMIT 50
	`, ns(from), ns(until))
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var c Count
		if err := rows.Scan(&c.Value, &c.Label, &c.N); err == nil {
			out.Actors = append(out.Actors, c)
		}
	}
	rows.Close()
	rows, err = pool.Query(ctx, `
		SELECT target_kind, COUNT(*) FROM gateway_admin_audit
		WHERE at_ns >= $1 AND at_ns < $2 AND target_kind <> '' GROUP BY target_kind ORDER BY COUNT(*) DESC LIMIT 50
	`, ns(from), ns(until))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Count
		if err := rows.Scan(&c.Value, &c.N); err == nil {
			c.Label = c.Value
			out.Targets = append(out.Targets, c)
		}
	}
	return out, rows.Err()
}
