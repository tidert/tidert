package channelhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tidert/tidert/runtime/internal/platform/brand"
	"github.com/tidert/tidert/runtime/pkg/channel"
)

// ErrNoConversation means the conversation of a person was deleted: they start a new one.
var ErrNoConversation = errors.New("the conversation no longer exists")

// API runs turns through the runtime's public API, with the rights of a project key acting for one named user.
type API struct {
	base string
	key  func(app string) string
	http *http.Client
	// ApprovalText is what a person reads when a turn stops to ask for their approval.
	ApprovalText string
}

const apiWait = 90 * time.Second

// NewAPI takes the address of the runtime and the project key of each app.
func NewAPI(base string, key func(app string) string) *API {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Every waiting turn holds a connection to the same host: keep them instead of opening one per call.
	transport.MaxIdleConns, transport.MaxIdleConnsPerHost = 0, 1024
	return &API{base: strings.TrimRight(base, "/"), key: key, http: &http.Client{Transport: transport, Timeout: apiWait + 30*time.Second},
		ApprovalText: "This needs your approval. Open the app to approve it."}
}

func (a *API) Open(ctx context.Context, app string, person Person) (string, error) {
	var made struct {
		ID string `json:"id"`
	}
	if err := a.post(ctx, app, person, "/v1/conversations", map[string]any{"agent": app}, &made); err != nil {
		return "", err
	}
	if made.ID == "" {
		return "", channel.Temporary(0, "the runtime returned no conversation")
	}
	return made.ID, nil
}

// Run posts the message and waits for the end of the turn. Each wait posts the same message id, which the runtime
// runs once: a turn of an hour, a lost connection or another host taking over never runs it twice.
func (a *API) Run(ctx context.Context, turn Turn) (string, error) {
	body := map[string]any{"content": turn.Text, "client_message_id": turn.MessageID, "wait": int(apiWait.Seconds())}
	if len(turn.Person.Context) > 0 {
		body["context"] = turn.Person.Context
	}
	path := "/v1/conversations/" + url.PathEscape(turn.Person.Conversation) + "/messages"
	for {
		var out struct {
			Status  string `json:"status"`
			Replies []struct {
				Content string `json:"content"`
			} `json:"replies"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := a.post(ctx, turn.App, turn.Person, path, body, &out); err != nil {
			return "", err
		}
		var said []string
		for _, r := range out.Replies {
			if text := strings.TrimSpace(r.Content); text != "" {
				said = append(said, text)
			}
		}
		switch out.Status {
		case "completed":
			return strings.Join(said, "\n\n"), nil
		case "waiting_approval":
			return strings.Join(append(said, a.ApprovalText), "\n\n"), nil
		case "running", "idle":
			// Not settled yet: wait again.
		default:
			return "", errors.New("the turn ended " + out.Status + ": " + out.Error.Message)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (a *API) post(ctx context.Context, app string, person Person, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.key(app))
	req.Header.Set(brand.UserHeader, person.UserID)
	resp, err := a.http.Do(req)
	if err != nil {
		return channel.Temporary(0, "the runtime does not answer: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		return channel.Temporary(0, "the runtime's answer was cut: %v", err)
	}
	if resp.StatusCode < 300 {
		if err := json.Unmarshal(answer, out); err != nil {
			return channel.Temporary(0, "the runtime's answer cannot be read: %v", err)
		}
		return nil
	}
	var refused struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			Retryable bool   `json:"retryable"`
		} `json:"error"`
	}
	_ = json.Unmarshal(answer, &refused)
	if refused.Error.Code == "conversation_not_found" {
		return ErrNoConversation
	}
	why := "the runtime refused: " + strconv.Itoa(resp.StatusCode) + " " + refused.Error.Code + " " + refused.Error.Message
	if refused.Error.Retryable || resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		after, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return channel.Temporary(time.Duration(after)*time.Second, "%s", why)
	}
	return errors.New(why)
}
