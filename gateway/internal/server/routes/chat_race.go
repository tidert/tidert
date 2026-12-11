package routes

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tidert/tidert/gateway/internal/wire"

	schemas "github.com/maximhq/bifrost/core/schemas"
	"github.com/rs/zerolog/log"

	"github.com/tidert/tidert/gateway/internal/credentials"
	"github.com/tidert/tidert/gateway/internal/models"
	"github.com/tidert/tidert/gateway/internal/routing"
)

// dispatch picks between the standard failover path and the speculative
// race path based on the X-Runtime-Race-Count request header. Race is
// opt-in because it costs tokens: the gateway fires the same prompt at
// N credentials in parallel and returns the FIRST response, cancelling
// the rest. Latency p95 typically drops to that of the fastest provider
// (often the second-place one wins) at the cost of `N×` upstream spend
// on the duplicate dispatch.
//
// Use cases:
//   - Critical low-latency endpoints (chatbot first reply, agent step)
//   - Interactive UX where every 100 ms counts
//
// Cap: hard-limited to 4 racers to keep blast radius bounded — somebody
// setting Race-Count: 1000 doesn't get to amplify their bill 1000x.
const maxRaceCount = 4

func (h *ChatHandler) dispatch(
	r *http.Request,
	ctx *schemas.BifrostContext,
	req *schemas.BifrostChatRequest,
	resolved *models.Model,
) (*schemas.BifrostChatResponse, *schemas.BifrostError, string, int, []string) {
	raceCount := parseRaceCount(wire.Header(r.Header, "Race-Count"))
	if raceCount < 2 || h.Credentials == nil || resolved == nil {
		return h.dispatchWithFailover(r, ctx, req, resolved)
	}
	return h.dispatchSpeculativeRace(r, ctx, req, resolved, raceCount)
}

func parseRaceCount(raw string) int {
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 2 {
		return 0
	}
	if n > maxRaceCount {
		return maxRaceCount
	}
	return n
}

// dispatchSpeculativeRace fires `count` parallel chat completions, one
// per top-tier route (load-aware order). The first non-error response
// wins; all other in-flight requests are cancelled via the per-attempt
// context. If all racers fail the caller sees the last error (same
// contract as the regular failover path).
//
// Performance notes:
//   - errgroup-like pattern with raw goroutines so we can cancel
//     siblings the instant the first winner lands (sync.Once gates).
//   - IncInflight / DecInflight remain per-credential so the picker's
//     load awareness stays accurate during the race window.
//   - The losing goroutines keep streaming until cancel propagates;
//     Bifrost releases their slot on context cancel.
func (h *ChatHandler) dispatchSpeculativeRace(
	r *http.Request,
	ctx *schemas.BifrostContext,
	req *schemas.BifrostChatRequest,
	resolved *models.Model,
	count int,
) (*schemas.BifrostChatResponse, *schemas.BifrostError, string, int, []string) {
	allRoutes, lerr := h.Credentials.ResolveAllRoutesForAlias(r.Context(), resolved.Alias)
	if lerr != nil || len(allRoutes) == 0 {
		return h.dispatchWithFailover(r, ctx, req, resolved)
	}

	walk := routing.WalkOrder(allRoutes, h.Health)
	if len(walk) < 2 {
		return h.dispatchWithFailover(r, ctx, req, resolved)
	}
	if count > len(walk) {
		count = len(walk)
	}
	racers := walk[:count]

	type raceResult struct {
		resp      *schemas.BifrostChatResponse
		bfErr     *schemas.BifrostError
		credID    string
		elapsedMs float64
	}
	resCh := make(chan raceResult, count)

	// Each racer gets its own cancellable child context so the winner
	// can yank the rest the moment it lands.
	raceCtx, cancelAll := context.WithCancel(r.Context())
	defer cancelAll()

	var wg sync.WaitGroup
	var winnerOnce sync.Once
	var serialFails atomic.Int32

	for _, rPtr := range racers {
		alt := *rPtr
		wg.Add(1)
		go func() {
			defer wg.Done()

			// res is initialised here so the deferred send below
			// always has SOMETHING to push to resCh — even on
			// panic. Without this defer-recover, a single panic
			// in Bifrost's dispatch path would hang the receiver
			// loop ("for received < count") forever, holding the
			// HTTP response open until WriteTimeout (300 s).
			res := raceResult{credID: alt.CredentialID}
			defer func() {
				if rec := recover(); rec != nil {
					msg := fmt.Sprintf("speculative race goroutine panicked: %v", rec)
					code := http.StatusInternalServerError
					res.bfErr = &schemas.BifrostError{
						IsBifrostError: true,
						StatusCode:     &code,
						Error: &schemas.ErrorField{
							Message: msg,
						},
					}
					log.Error().
						Str("cred", alt.CredentialID).
						Str("model", req.Model).
						Interface("panic", rec).
						Msg("speculative race recovery: synthetic error result")
				}
				// Always send: receiver expects exactly count items.
				resCh <- res
			}()

			altCtx := credentials.WithResolved(raceCtx, alt)
			altBf := schemas.NewBifrostContext(altCtx, time.Now().Add(10*time.Minute))
			defer altBf.Cancel()
			applyOAuthHeaders(altBf, altCtx)
			if needsRawResponseCapture(alt.ProviderSlug) {
				altBf.SetValue(schemas.BifrostContextKeyAllowPerRequestRawOverride, true)
				altBf.SetValue(schemas.BifrostContextKeySendBackRawResponse, true)
			}

			realModel := req.Model
			if alt.RealModelID != "" {
				realModel = alt.RealModelID
			}
			altReq := *req
			altReq.Provider = schemas.ModelProvider(alt.ProviderSlug)
			altReq.Model = realModel

			// Inflight via defer so a panic between Inc and Dec
			// can't leave the counter monotonically growing —
			// the picker would otherwise route around this cred
			// forever (BUG #8).
			if h.Health != nil {
				h.Health.IncInflight(alt.CredentialID)
				defer h.Health.DecInflight(alt.CredentialID)
			}
			start := time.Now()
			resp, bfErr := h.Client.ChatCompletionRequest(altBf, &altReq)
			elapsedMs := float64(time.Since(start).Microseconds()) / 1000.0

			res.resp = resp
			res.bfErr = bfErr
			res.elapsedMs = elapsedMs

			if bfErr != nil {
				serialFails.Add(1)
				if h.Health != nil {
					code := 0
					if bfErr.StatusCode != nil {
						code = *bfErr.StatusCode
					}
					h.Health.MarkFailure(alt.CredentialID, classifyBfErr(bfErr), errMessageBfChat(bfErr), code)
				}
			} else {
				// Winner gates the cancel signal so siblings stop
				// burning tokens as fast as possible.
				winnerOnce.Do(func() {
					if h.Health != nil {
						h.Health.RecordLatency(alt.CredentialID, elapsedMs)
						h.Health.MarkSuccess(alt.CredentialID)
					}
					cancelAll()
				})
			}
			// res is sent by the deferred recover() block above.
		}()
	}

	// Wait until the FIRST winner OR every racer has errored.
	var winner *raceResult
	var lastErr raceResult
	winnerReceived := 0
	for received := 0; received < count; received++ {
		res := <-resCh
		if res.bfErr == nil && winner == nil {
			cp := res
			winner = &cp
			winnerReceived = received + 1
			// Don't break — we want to drain the channel so all
			// goroutines complete cleanly. They'll exit via ctx cancel
			// almost immediately, which means receiving their results
			// is cheap.
			continue
		}
		if res.bfErr != nil {
			lastErr = res
		}
	}
	wg.Wait()

	if winner != nil {
		trail := []string{}
		for i := 0; i < winnerReceived-1; i++ {
			// Use credential IDs from the racers list as best-effort
			// trail; we know the winner came 1st, runner-ups follow.
			trail = append(trail, racers[i].CredentialID)
		}
		log.Debug().
			Str("served_by", winner.credID).
			Int("racers", count).
			Int32("losers_failed", serialFails.Load()).
			Float64("winner_ms", winner.elapsedMs).
			Msg("speculative race completed")
		return winner.resp, nil, winner.credID, count, trail
	}
	// All racers failed: return the last observed error so the caller
	// gets some signal. The dispatcher's failover loop is NOT re-tried
	// here on purpose — if the top-tier routes all 5xx-d, falling back
	// would defeat the point of opting in to speculative racing.
	return nil, lastErr.bfErr, lastErr.credID, count, nil
}
