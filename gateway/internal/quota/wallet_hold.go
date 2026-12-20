package quota

import (
	"context"
	"math"
	"sync/atomic"
	"time"
)

const (
	comfortableOutputTokens = 16_384
	modestOutputTokens      = 4096
	leastOutputTokens       = 256

	walletWait     = 10 * time.Second
	walletWaitStep = 25 * time.Millisecond
)

// WaitForWallet retries while the wallet is only held by the user's own requests
// in progress, and reports whether try succeeded before the wait ran out.
func WaitForWallet(ctx context.Context, try func() bool) bool {
	ticker := time.NewTicker(walletWaitStep)
	defer ticker.Stop()
	deadline := time.Now().Add(walletWait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			if try() {
				return true
			}
		}
	}
	return false
}

type Reservation int

const (
	Reserved Reservation = iota
	WalletInUse
	WalletTooLow
)

// WalletHold is what one request sets aside on a prepaid wallet: the most it
// can cost, from the moment its model is known until its real cost is charged.
type WalletHold struct {
	engine  *Engine
	userID  string
	release func()
	amount  float64
	refs    atomic.Int32
}

// PrepaidHold takes over an admitted request's release on a prepaid plan. It is
// nil on any other plan, whose requests keep the usual-cost hold.
func (e *Engine) PrepaidHold(ctx context.Context, userID string, release func()) *WalletHold {
	if e == nil {
		return nil
	}
	billTo := e.BillingIdentity(userID)
	def, _, err := e.registry.ResolveForUser(ctx, billTo)
	if err != nil || def == nil || def.PrepaidOnly == nil || !*def.PrepaidOnly {
		return nil
	}
	h := &WalletHold{engine: e, userID: billTo, release: release}
	h.refs.Store(1)
	return h
}

// Reserve sets aside inputUSD plus the output tokens wanted, and returns how
// many of them the wallet can pay. A caller who named their own limit gets it
// whole when it fits; otherwise a request alone takes at most a quarter of what
// is free, and one beside others a smaller share, so that many can run at once.
// While the wallet is held by the user's other requests, it waits its turn.
func (h *WalletHold) Reserve(ctx context.Context, inputUSD, outputTokenUSD float64, wanted int, named bool) (int, Reservation) {
	granted, outcome := h.reserve(inputUSD, outputTokenUSD, wanted, named)
	if outcome == WalletInUse {
		WaitForWallet(ctx, func() bool {
			granted, outcome = h.reserve(inputUSD, outputTokenUSD, wanted, named)
			return outcome != WalletInUse
		})
	}
	return granted, outcome
}

func (h *WalletHold) reserve(inputUSD, outputTokenUSD float64, wanted int, named bool) (int, Reservation) {
	h.release()
	sh := h.engine.shard(h.userID)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.unholdLocked(h.userID, h.amount)
	h.amount = 0

	others := sh.holds[h.userID]
	free := sh.overage[h.userID] - others
	refusal := WalletTooLow
	if others > 0 {
		refusal = WalletInUse
	}
	if free <= 0 || inputUSD > free {
		return 0, refusal
	}
	granted := wanted
	if outputTokenUSD > 0 {
		payable := int(min((free-inputUSD)/outputTokenUSD, math.MaxInt32))
		least := comfortableOutputTokens
		if payable < comfortableOutputTokens {
			least = min(payable, modestOutputTokens)
		}
		part := 4
		if others > 0 {
			part = 100
		}
		share := max(payable/part, least)
		if !named || wanted > payable {
			granted = min(wanted, share)
		}
		if granted < min(wanted, leastOutputTokens) {
			return 0, refusal
		}
	}
	h.amount = inputUSD + float64(granted)*outputTokenUSD
	sh.holds[h.userID] += h.amount
	return granted, Reserved
}

func (h *WalletHold) Retain() {
	if h != nil {
		h.refs.Add(1)
	}
}

// Release gives the hold back once nothing is left to charge for the request.
func (h *WalletHold) Release() {
	if h == nil || h.refs.Add(-1) != 0 {
		return
	}
	h.release()
	sh := h.engine.shard(h.userID)
	sh.mu.Lock()
	sh.unholdLocked(h.userID, h.amount)
	h.amount = 0
	sh.mu.Unlock()
}

func (sh *shard) unholdLocked(userID string, amount float64) {
	if amount <= 0 {
		return
	}
	if left := sh.holds[userID] - amount; left > 1e-12 {
		sh.holds[userID] = left
	} else {
		delete(sh.holds, userID)
	}
}

type walletHoldKey struct{}

func WithWalletHold(ctx context.Context, h *WalletHold) context.Context {
	return context.WithValue(ctx, walletHoldKey{}, h)
}

func WalletHoldFrom(ctx context.Context) *WalletHold {
	h, _ := ctx.Value(walletHoldKey{}).(*WalletHold)
	return h
}
