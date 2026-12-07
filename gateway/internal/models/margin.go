package models

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"sync/atomic"

	"github.com/jackc/pgx/v5"
)

// DefaultMarkupKey is the runtime setting holding the gateway-wide margin, in
// percent, applied to models without their own.
const DefaultMarkupKey = "default_markup_percent"

var defaultMarkup atomic.Uint64

// DefaultMarkupPercent is the gateway-wide margin, 0 until set.
func DefaultMarkupPercent() float64 { return math.Float64frombits(defaultMarkup.Load()) }

// SetDefaultMarkupPercent sets the gateway-wide margin.
func SetDefaultMarkupPercent(v float64) { defaultMarkup.Store(math.Float64bits(v)) }

// ParseMarkup reads a margin stored as a JSON number or numeric string.
func ParseMarkup(raw []byte) (float64, bool) {
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return f, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if v, err := strconv.ParseFloat(s, 64); err == nil {
			return v, true
		}
	}
	return 0, false
}

// Charge is what one call cost the developer and what their user is billed.
type Charge struct {
	// Upstream is what the provider charged: its reported cost, else the
	// price list without margin.
	Upstream float64
	// Billed is what the user pays: the cost the model's pricing source
	// picks, times the token multiplier, plus the margin.
	Billed float64
	// MarkupPercent is the margin applied.
	MarkupPercent float64
	// Source is where the cost came from: "provider" or "price_list".
	Source string
	// ListPrice is the price list applied to the tokens, with the multiplier.
	ListPrice float64
}

// ChargeFor prices a call from what it consumed and the cost the provider
// reported (0 when none).
func (m Model) ChargeFor(u Usage, reported float64) Charge {
	mult := m.TokenMultiplier
	if mult <= 0 {
		mult = 1
	}
	plain := m
	plain.TokenMultiplier = 1
	pureList := plain.ListPrice(u)
	list := m.ListPrice(u)

	c := Charge{Upstream: pureList, ListPrice: list, Source: "price_list"}
	base := list
	if reported > 0 {
		c.Upstream = reported
		if m.PricingSource != "price_list" {
			base = reported * mult
			c.Source = "provider"
		}
	}
	c.MarkupPercent = DefaultMarkupPercent()
	if m.MarkupPercent != nil {
		c.MarkupPercent = *m.MarkupPercent
	}
	c.Billed = base * (1 + c.MarkupPercent/100)
	return c
}

// LoadDefaultMarkup reads the gateway-wide margin from the runtime settings.
// A missing or unreadable value leaves the current one.
func LoadDefaultMarkup(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}) {
	var raw string
	if err := q.QueryRow(ctx, `SELECT CAST(value AS TEXT) FROM gateway_runtime_settings WHERE key = $1`, DefaultMarkupKey).Scan(&raw); err != nil {
		return
	}
	if v, ok := ParseMarkup([]byte(raw)); ok {
		SetDefaultMarkupPercent(v)
	}
}
