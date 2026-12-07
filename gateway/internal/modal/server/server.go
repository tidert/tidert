// Package server wires the HTTP router for gateway-modal-go.
//
// Governance parity with gateway-go is the explicit goal: every
// middleware the chat path applies, the modal path applies too — in
// the SAME order:
//
//  1. RateLimitByIP (pre-auth, defends JWKS lookups)
//  2. RequireAuth   (JWKS for JWTs + LRU for sk-fluxrt-* keys)
//  3. RateLimit     (per-user, soft)
//  4. RateLimitByAPIKey (per-key, soft; no-op on JWT principals)
//  5. Per-route: EnforceGlobalCost → RequireScope → RequireQuota → admission
//
// The admission pool is LAST in the chain so we only count requests
// that survived auth + scope + quota + cost ceiling. A flood of
// invalid-token requests doesn't burn the audio pool.
package server

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/fluxrt/fluxrt/gateway/internal/auth"
	"github.com/fluxrt/fluxrt/gateway/internal/credentials"
	"github.com/fluxrt/fluxrt/gateway/internal/globalcost"
	"github.com/fluxrt/fluxrt/gateway/internal/modal"
	"github.com/fluxrt/fluxrt/gateway/internal/modal/admission"
	modalcfg "github.com/fluxrt/fluxrt/gateway/internal/modal/config"
	modalroutes "github.com/fluxrt/fluxrt/gateway/internal/modal/server/routes"
	"github.com/fluxrt/fluxrt/gateway/internal/models"
	"github.com/fluxrt/fluxrt/gateway/internal/quota"
	"github.com/fluxrt/fluxrt/gateway/internal/ratelimit"
	mw "github.com/fluxrt/fluxrt/gateway/internal/server/middleware"
	"github.com/fluxrt/fluxrt/gateway/internal/transcribe"
	"github.com/fluxrt/fluxrt/gateway/internal/usage"
)

// Deps groups the live dependencies the router needs.
type Deps struct {
	Verifier    *auth.Verifier
	Registry    *modal.Registry
	Models      *models.Repo
	Credentials *credentials.Repo
	Limiter     *ratelimit.Limiter
	IPLimiter   *ratelimit.Limiter
	QuotaEngine *quota.Engine
	GlobalCost  *globalcost.Tracker
	Recorder    *usage.Recorder
	PlansReg    *quota.Registry
}

func New(cfg modalcfg.Config, deps Deps) *http.Server {
	r := chi.NewRouter()

	// chi recoverer turns a panic into a 500 instead of letting net/http
	// drop the conn. Critical for isolation: a panic in a provider
	// implementation MUST NOT crash the process.
	r.Use(chimw.RequestID)
	r.Use(chimw.Recoverer)

	// Probe routes are unauthenticated by design (systemd / k8s).
	r.Get("/healthz", modalroutes.HealthHandler{}.Healthz)

	audioPool := admission.New("audio", cfg.AudioMaxInflight, 1)
	imagePool := admission.New("image", cfg.ImageMaxInflight, 3)
	videoPool := admission.New("video", cfg.VideoMaxInflight, 30)
	// Realtime WS sessions hold the slot for the WHOLE session lifetime
	// (minutes). Retry-After of 5s tells clients to try again shortly
	// rather than thinking we're hard-down.
	realtimePool := admission.New("realtime", cfg.RealtimeMaxInflight, 5)

	audioH := &modalroutes.AudioHandler{
		Registry:        deps.Registry,
		RequestTimeoutS: cfg.AudioRequestTimeoutS,
		Models:          deps.Models,
		Recorder:        deps.Recorder,
		Quota:           deps.QuotaEngine,
		GlobalCost:      deps.GlobalCost,
	}
	decisionPool := admission.New("decision", cfg.DecisionMaxInflight, 1)
	decisionsH := &modalroutes.DecisionsHandler{
		Registry:        deps.Registry,
		RequestTimeoutS: cfg.ImageRequestTimeoutS,
		Models:          deps.Models,
		Recorder:        deps.Recorder,
		Quota:           deps.QuotaEngine,
		GlobalCost:      deps.GlobalCost,
	}
	imagesH := &modalroutes.ImagesHandler{
		Registry:        deps.Registry,
		RequestTimeoutS: cfg.ImageRequestTimeoutS,
		Models:          deps.Models,
		Recorder:        deps.Recorder,
		Quota:           deps.QuotaEngine,
		GlobalCost:      deps.GlobalCost,
	}
	videosH := &modalroutes.VideosHandler{
		Registry:        deps.Registry,
		RequestTimeoutS: cfg.VideoRequestTimeoutS,
		Models:          deps.Models,
		Recorder:        deps.Recorder,
		Quota:           deps.QuotaEngine,
		GlobalCost:      deps.GlobalCost,
	}
	realtimeH := &modalroutes.RealtimeHandler{
		Registry:     deps.Registry,
		Models:       deps.Models,
		Recorder:     deps.Recorder,
		Quota:        deps.QuotaEngine,
		GlobalCost:   deps.GlobalCost,
		IdleTimeoutS: cfg.RealtimeIdleTimeoutS,
		MaxSessionS:  cfg.RealtimeMaxSessionS,
		CloseGraceS:  cfg.RealtimeCloseGraceS,
	}
	// Whisper-style transcriptions. Same package gateway-go uses
	// internally (well, a peer copy in internal/transcribe/) so usage
	// events flow into the EXACT same gateway_usage_events table with
	// kind="transcription" — /v1/usage/me on gateway-go aggregates
	// both binaries' calls transparently.
	transcribeH := &transcribe.Handler{
		Models:      deps.Models,
		Credentials: deps.Credentials,
		Recorder:    deps.Recorder,
		Quota:       deps.QuotaEngine,
		GlobalCost:  deps.GlobalCost,
		ServedBy:    "gateway-modal-go",
	}

	r.Group(func(pr chi.Router) {
		// Pre-auth IP throttle. Runs BEFORE the JWT verifier so a
		// token-spray attack can't exhaust JWKS lookups.
		if deps.IPLimiter != nil {
			pr.Use(mw.RateLimitByIP(deps.IPLimiter, cfg.TrustProxyHeaders))
		}
		// Auth — same verifier rules as chat (JWT + sk-fluxrt-*).
		if deps.Verifier != nil && !cfg.AuthDisabled {
			pr.Use(mw.RequireAuth(deps.Verifier, ""))
		}
		// Per-user soft limiter.
		if deps.Limiter != nil {
			pr.Use(mw.RateLimit(deps.Limiter))
		}
		// Per-API-key soft limiter; no-op on JWT principals.
		if deps.Limiter != nil {
			pr.Use(mw.RateLimitByAPIKey(deps.Limiter))
		}

		// Per-route enforcement chain. EnforceGlobalCost short-circuits
		// to allow when cap=0, so the overhead is one atomic load when
		// no cap is set. Scope-gating mirrors what gateway-go does for
		// the existing /v1/audio/transcriptions route.
		audioChain := pr.With(
			mw.EnforceGlobalCost(deps.GlobalCost),
			mw.RequireScope("audio:write"),
		)
		imagesChain := pr.With(
			mw.EnforceGlobalCost(deps.GlobalCost),
			mw.RequireScope("images:write"),
		)
		decisionsChain := pr.With(
			mw.EnforceGlobalCost(deps.GlobalCost),
			mw.RequireScope("decisions:write"),
		)
		videosChain := pr.With(
			mw.EnforceGlobalCost(deps.GlobalCost),
			mw.RequireScope("videos:write"),
		)
		realtimeChain := pr.With(
			mw.EnforceGlobalCost(deps.GlobalCost),
			mw.RequireScope("realtime:write"),
		)

		if deps.QuotaEngine != nil {
			audioChain = audioChain.With(mw.RequireQuota(deps.QuotaEngine, nil))
			imagesChain = imagesChain.With(mw.RequireQuota(deps.QuotaEngine, nil))
			decisionsChain = decisionsChain.With(mw.RequireQuota(deps.QuotaEngine, nil))
			videosChain = videosChain.With(mw.RequireQuota(deps.QuotaEngine, nil))
			realtimeChain = realtimeChain.With(mw.RequireQuota(deps.QuotaEngine, nil))
		}

		// Admission pool is applied LAST — it only counts requests that
		// passed every previous gate. A flood of unauth'd 401s never
		// touches the audio pool.
		audioChain.With(audioPool.Middleware).
			Post("/v1/audio/speech", audioH.Speech)
		audioChain.With(audioPool.Middleware).
			Post("/v1/audio/transcriptions", transcribeH.Transcribe)
		// Whisper translation — outputs English regardless of input
		// language. Same shared Handler, different mode internally.
		audioChain.With(audioPool.Middleware).
			Post("/v1/audio/translations", transcribeH.Translate)
		imagesChain.With(imagePool.Middleware).
			Post("/v1/images/generations", imagesH.Generate)
		imagesChain.With(imagePool.Middleware).
			Post("/v1/images/edits", imagesH.Edit)
		decisionsChain.With(decisionPool.Middleware).
			Post("/v1/decisions", decisionsH.Decide)
		videosChain.With(videoPool.Middleware).
			Post("/v1/videos/generations", videosH.Generate)
		// Realtime WebSocket — single GET endpoint with Upgrade.
		// chi treats POST as default for our handlers but WS upgrade
		// requires GET. We mount on GET explicitly.
		realtimeChain.With(realtimePool.Middleware).
			Get("/v1/realtime", realtimeH.Open)
	})

	return &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // streaming — no global cap
		IdleTimeout:       120 * time.Second,
	}
}

func Shutdown(srv *http.Server, deadline time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	return srv.Shutdown(ctx)
}
