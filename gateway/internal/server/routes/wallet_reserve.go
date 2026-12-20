package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/tidert/tidert/gateway/internal/models"
	"github.com/tidert/tidert/gateway/internal/quota"
)

const unknownModelOutputTokens = 128_000

// promptTokensAtMost bounds the tokens of a request from its size alone: two
// bytes a token, and base64 media apart, since their bytes are not text.
func promptTokensAtMost(body []byte, m *models.Model) int {
	text, media := len(body), 0
	for _, marker := range [...]string{";base64,", `"data":"`, `"data": "`} {
		for rest := body; ; {
			i := bytes.Index(rest, []byte(marker))
			if i < 0 {
				break
			}
			rest = rest[i+len(marker):]
			end := bytes.IndexByte(rest, '"')
			if end < 0 {
				break
			}
			if bytes.IndexByte(rest[:end], ' ') < 0 {
				text -= end
				media += max(end/50, 1500)
			}
			rest = rest[end:]
		}
	}
	tokens := max(text, 0)/2 + media
	if m.MaxContextTokens > 0 {
		tokens = min(tokens, m.MaxContextTokens)
	}
	return tokens
}

// reserveWallet sets aside the most a request can cost on a prepaid wallet. It
// returns the output limit to send, unchanged whenever the wallet covers it.
func reserveWallet(ctx context.Context, m *models.Model, body []byte, limit *int, answers int) (*int, quota.Reservation) {
	hold := quota.WalletHoldFrom(ctx)
	if hold == nil {
		return limit, quota.Reserved
	}
	prompt := promptTokensAtMost(body, m)
	input := max(m.ChargeFor(models.Usage{PromptTokens: prompt}, 0).Billed,
		m.ChargeFor(models.Usage{PromptTokens: prompt, CacheWriteTokens: prompt}, 0).Billed)
	output := m.ChargeFor(models.Usage{PromptTokens: prompt, CompletionTokens: 1000}, 0).Billed -
		m.ChargeFor(models.Usage{PromptTokens: prompt}, 0).Billed
	perToken := output / 1000 * float64(max(answers, 1))

	wanted := unknownModelOutputTokens
	switch {
	case limit != nil:
		wanted = *limit
	case m.MaxOutputTokens > 0:
		wanted = m.MaxOutputTokens
	case m.MaxContextTokens > 0:
		wanted = m.MaxContextTokens
	}
	granted, outcome := hold.Reserve(ctx, input, perToken, wanted, limit != nil)
	if outcome != quota.Reserved || granted == wanted {
		return limit, outcome
	}
	return &granted, outcome
}

// takeOutputLimit gathers the limits a chat request may carry under its other
// names into max_tokens, and returns how many answers it asks for.
func takeOutputLimit(req *openAIChatRequest) int {
	if req.MaxTokens != nil && *req.MaxTokens <= 0 {
		req.MaxTokens = nil
	}
	for _, name := range [...]string{"max_completion_tokens", "max_output_tokens"} {
		if v, ok := req.Extra[name].(float64); ok && v > 0 {
			n := int(v)
			if req.MaxTokens == nil || n < *req.MaxTokens {
				req.MaxTokens = &n
			}
		}
		delete(req.Extra, name)
	}
	if n, ok := req.Extra["n"].(float64); ok && n > 1 {
		return int(min(n, 128))
	}
	return 1
}

// billedToTheEnd keeps a prepaid request running when its caller hangs up before
// an answer that is not streamed: the provider charges for it all the same.
func billedToTheEnd(ctx context.Context, stream bool) context.Context {
	if stream || quota.WalletHoldFrom(ctx) == nil {
		return ctx
	}
	return context.WithoutCancel(ctx)
}

func walletRefusal(outcome quota.Reservation) (status int, kind, message string) {
	if outcome == quota.WalletInUse {
		return http.StatusTooManyRequests, "wallet_in_use", "Too many requests at once for the remaining credit. Retry in a moment."
	}
	return http.StatusPaymentRequired, "insufficient_balance", "Insufficient wallet balance for this request. Top up your account to continue."
}

func writeWalletRefusal(w http.ResponseWriter, outcome quota.Reservation) {
	status, kind, message := walletRefusal(outcome)
	w.Header().Set("Content-Type", "application/json")
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "1")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "error",
		"error":  map[string]any{"message": message, "type": kind, "code": "quota_exceeded"},
		"detail": map[string]any{"code": "quota_exceeded", "reason": kind, "metric": "cost_usd", "window": "balance"},
	})
}
