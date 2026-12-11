package daemonclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/background/runner"
	"github.com/tidert/tidert/runtime/internal/application/background/store"
)

type LaunchSpec struct {
	AppID string `json:"app_id,omitempty"`

	SessionID string `json:"session_id,omitempty"`

	OwnerUserID string `json:"owner_user_id,omitempty"`
	Message     string `json:"message"`
	Title       string `json:"title,omitempty"`
	Workdir     string `json:"workdir,omitempty"`
	Mode        string `json:"mode,omitempty"`

	EntryAgent string `json:"entry_agent,omitempty"`
	Context    string `json:"context,omitempty"`

	Model string `json:"model,omitempty"`

	Attachments []BlobRef `json:"attachments,omitempty"`

	WaitForReply bool          `json:"wait_for_reply,omitempty"`
	ReplyTimeout time.Duration `json:"reply_timeout,omitempty"`

	StreamReply bool `json:"stream_reply,omitempty"`

	TriggerEvent map[string]any `json:"trigger_event,omitempty"`
}

type LaunchResult struct {
	SessionID  string
	UserSeq    uint64
	ReplySeq   uint64
	Reply      string
	Created    bool
	Idempotent bool
}

func (c *Client) Launch(ctx context.Context, spec LaunchSpec, perJobSessionID string) (LaunchResult, error) {
	if spec.Message == "" {
		return LaunchResult{}, errors.New("daemonclient: empty message")
	}
	if spec.AppID == "" {
		return LaunchResult{}, errors.New("daemonclient: empty app id")
	}

	ctx = withActAs(ctx, spec.OwnerUserID)

	shared := spec.SessionID != ""
	sid := spec.SessionID
	if !shared {
		sid = perJobSessionID
	}

	exists, err := c.SessionExists(ctx, spec.AppID, sid)
	if err != nil {
		return LaunchResult{}, err
	}

	markContinued := func(v bool) {
		if spec.TriggerEvent == nil {
			return
		}
		te := make(map[string]any, len(spec.TriggerEvent)+1)
		for k, val := range spec.TriggerEvent {
			te[k] = val
		}
		te["continued"] = v
		spec.TriggerEvent = te
	}

	res := LaunchResult{SessionID: sid}
	switch {
	case !exists:
		markContinued(false)
		cr, err := c.CreateSession(ctx, spec.AppID, CreateSessionRequest{
			SessionID:       sid,
			Message:         spec.Message,
			Title:           spec.Title,
			Workdir:         spec.Workdir,
			Mode:            spec.Mode,
			EntryAgent:      spec.EntryAgent,
			Context:         spec.Context,
			Model:           spec.Model,
			Attachments:     spec.Attachments,
			ClientMessageID: perJobSessionID,
			TriggerEvent:    spec.TriggerEvent,
		})
		if err != nil {
			return LaunchResult{}, err
		}
		res.Created = true
		res.UserSeq = cr.FirstMessage.Seq
	default:
		// The session already exists - either it's a genuinely shared/reused
		// session getting a new turn, or this is a retry of a per-event job
		// whose earlier attempt errored after the session had already been
		// durably created server-side (e.g. a 503 mid-request). Always
		// posting here and trusting PostMessage's client_message_id dedup
		// (api_sessions.go's SeenClientMessage) makes both cases safe: it
		// hands back the already-recorded message when our id was seen
		// before, or delivers it for real when it wasn't - so a retry can
		// never silently drop the event, unlike a blind "session exists ->
		// nothing to do" skip would.
		markContinued(shared)
		if spec.Model != "" {
			if err := c.SetModel(ctx, spec.AppID, sid, spec.Model); err != nil {
				return LaunchResult{}, err
			}
		}
		pm, err := c.PostMessage(ctx, spec.AppID, sid, PostMessageRequest{
			Message:         spec.Message,
			Mode:            spec.Mode,
			Attachments:     spec.Attachments,
			ClientMessageID: perJobSessionID,
			TriggerEvent:    spec.TriggerEvent,
		})
		if err != nil {
			return LaunchResult{}, err
		}
		res.UserSeq = pm.Seq
		res.Idempotent = pm.Idempotent
	}

	if spec.WaitForReply {
		wctx := ctx
		if spec.ReplyTimeout > 0 {
			var cancel context.CancelFunc
			wctx, cancel = context.WithTimeout(ctx, spec.ReplyTimeout)
			defer cancel()
		}
		msg, err := c.WaitForReply(wctx, spec.AppID, sid, res.UserSeq)
		if err != nil {
			return res, err
		}
		res.Reply = msg.Content
		res.ReplySeq = msg.Seq
	}
	return res, nil
}

type Processor struct {
	client *Client
	log    *slog.Logger
}

func NewProcessor(client *Client, log *slog.Logger) *Processor {
	if log == nil {
		log = slog.Default()
	}
	return &Processor{client: client, log: log}
}

func (p *Processor) Process(ctx context.Context, job store.Job) error {
	var spec LaunchSpec
	if job.PayloadJSON != "" {
		if err := json.Unmarshal([]byte(job.PayloadJSON), &spec); err != nil {
			return fmt.Errorf("decode payload: %w", err)
		}
	}
	if spec.AppID == "" {
		spec.AppID = job.AppID
	}
	if spec.Message == "" {
		return errors.New("job has no message to launch")
	}

	perJob := "bg-" + job.ID
	res, err := p.client.Launch(ctx, spec, perJob)
	if err != nil {
		return Classify(err, job.Attempts)
	}

	p.log.Info("background: launched session",
		"app", spec.AppID, "session", res.SessionID,
		"created", res.Created, "idempotent", res.Idempotent,
		"reply_seq", res.ReplySeq, "dedup", job.DedupKey)
	return nil
}

func Classify(err error, attempts int) error {

	var rt *ErrReplyTimeout
	if errors.As(err, &rt) {
		return err
	}
	var ae *APIError
	if errors.As(err, &ae) {
		if ae.Retryable() {
			return runner.Retry(err, backoff(attempts))
		}

		if (ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden) && attempts < 5 {
			return runner.Retry(err, backoff(attempts))
		}
		return err
	}

	return err
}

func backoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := time.Duration(attempts) * 5 * time.Second
	if d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}
