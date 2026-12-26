package routes

import (
	"errors"

	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/tidert/tidert/gateway/internal/background"
	"github.com/tidert/tidert/gateway/internal/safeurl"
)

type addedModel struct {
	Alias  string `json:"alias"`
	Routes int    `json:"routes"`
	Priced bool   `json:"priced"`
	Reason string `json:"reason,omitempty"`
	Local  bool   `json:"local,omitempty"`
}

type skippedModel struct {
	Model  string `json:"model"`
	Reason string `json:"reason"`
}

func (h *PricingHandler) AddProviderModels(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	slug := pathParam(r, "slug")
	var body struct {
		Models []string `json:"models"`
	}
	if err := decodeJSON(r, &body); err != nil {
		badJSON(w, err)
		return
	}
	if len(body.Models) == 0 || len(body.Models) > 200 {
		writeJSON(w, http.StatusBadRequest, errPayload("missing_field", "models: 1 to 200 model ids of this provider"))
		return
	}
	ctx := r.Context()
	var compat string
	var baseURL *string
	if err := h.DB.QueryRow(ctx, `SELECT compat, base_url FROM gateway_providers WHERE slug = $1 AND archived_at IS NULL`, slug).Scan(&compat, &baseURL); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, errPayload("not_found", "no provider "+slug))
			return
		}
		writeDBError(w, r, err)
		return
	}
	rows, err := h.DB.Query(ctx, `SELECT id FROM gateway_credentials WHERE provider_slug = $1 AND status = 'active' ORDER BY created_at`, slug)
	if err != nil {
		writeDBError(w, r, err)
		return
	}
	var creds []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			writeDBError(w, r, err)
			return
		}
		creds = append(creds, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		writeDBError(w, r, err)
		return
	}
	if len(creds) == 0 {
		writeJSON(w, http.StatusBadRequest, errPayload("no_credential", "add a key for "+slug+" on Credentials first"))
		return
	}

	var skipped []skippedModel
	var wanted []string
	seen := map[string]bool{}
	for _, m := range body.Models {
		m = strings.TrimSpace(m)
		switch {
		case m == "" || len(m) > 200:
			skipped = append(skipped, skippedModel{m, "not a model id"})
			continue
		case seen[m]:
			continue
		}
		seen[m] = true
		var taken bool
		if err := h.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM gateway_models WHERE alias = $1)`, m).Scan(&taken); err != nil {
			writeDBError(w, r, err)
			return
		}
		if taken {
			skipped = append(skipped, skippedModel{m, "a model with this name already exists"})
			continue
		}
		wanted = append(wanted, m)
	}

	tx, err := h.DB.Begin(ctx)
	if err != nil {
		writeDBError(w, r, err)
		return
	}
	defer tx.Rollback(ctx)
	for _, m := range wanted {
		if _, err := tx.Exec(ctx, `
			INSERT INTO gateway_models (alias, provider_slug, real_model_id,
			    cost_per_1k_input_tokens, cost_per_1k_output_tokens,
			    cost_per_1k_cache_read_tokens, cost_per_1k_cache_write_tokens,
			    token_multiplier, is_custom, metadata, created_at, updated_at)
			VALUES ($1, $2, $3, 0, 0, 0, 0, 1.0, false, '{}'::jsonb, NOW(), NOW())`, m, slug, m); err != nil {
			writeDBError(w, r, err)
			return
		}
		for i, c := range creds {
			if _, err := tx.Exec(ctx, `
				INSERT INTO gateway_routes (id, model_alias, credential_id, priority, provider_slug, real_model_id, compat, base_url, dispatch_headers, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, '{}'::jsonb, NOW())`, uuid.New(), m, c, i, slug, m, compat, baseURL); err != nil {
				writeDBError(w, r, err)
				return
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		writeDBError(w, r, err)
		return
	}
	for _, m := range wanted {
		background.Notify(ctx, h.DB, background.ChannelConfigCache, "model:"+m)
		background.Notify(ctx, h.DB, background.ChannelConfigCache, "route:")
	}

	added := make([]addedModel, 0, len(wanted))
	priced := map[string]bool{}
	reasons := map[string]string{}
	pricesOn := h.Checker != nil && len(h.Checker.Sources) > 0
	if len(wanted) > 0 && pricesOn {
		done, left, err := h.Checker.Import(ctx, wanted)
		if err != nil {
			for _, m := range wanted {
				reasons[m] = "the price lists could not be read: " + err.Error()
			}
		}
		for _, d := range done {
			priced[d.Alias] = true
		}
		for _, s := range left {
			reasons[s.Alias] = s.Reason
		}
	}
	for _, m := range wanted {
		a := addedModel{Alias: m, Routes: len(creds), Priced: priced[m], Reason: reasons[m]}
		if !pricesOn {
			a.Reason = "price lists are off (TIDE_GATEWAY_PRICE_CATALOGS)"
		}
		if !a.Priced && baseURL != nil && safeurl.OnThisMachine(*baseURL) {
			a.Local, a.Reason = true, "runs on this machine: no provider bills it"
		}
		added = append(added, a)
	}
	if skipped == nil {
		skipped = []skippedModel{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "skipped": skipped})
}
