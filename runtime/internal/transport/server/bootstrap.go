package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	nethttp "net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/bgtask"
	"github.com/fluxrt/fluxrt/runtime/internal/application/blobstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/catalog"
	"github.com/fluxrt/fluxrt/runtime/internal/application/contextsvc"
	"github.com/fluxrt/fluxrt/runtime/internal/application/core/eventbus"
	"github.com/fluxrt/fluxrt/runtime/internal/application/core/servicebus"
	"github.com/fluxrt/fluxrt/runtime/internal/application/credentials"
	"github.com/fluxrt/fluxrt/runtime/internal/application/decide"
	"github.com/fluxrt/fluxrt/runtime/internal/application/diskguard"
	"github.com/fluxrt/fluxrt/runtime/internal/application/dispatch"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
	"github.com/fluxrt/fluxrt/runtime/internal/application/mediagen"
	"github.com/fluxrt/fluxrt/runtime/internal/application/modulescope"
	"github.com/fluxrt/fluxrt/runtime/internal/application/modulesettings"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy/approval"
	"github.com/fluxrt/fluxrt/runtime/internal/application/provision"
	"github.com/fluxrt/fluxrt/runtime/internal/application/publicapi"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/skills"
	"github.com/fluxrt/fluxrt/runtime/internal/application/subagent"
	"github.com/fluxrt/fluxrt/runtime/internal/application/userskills"
	"github.com/fluxrt/fluxrt/runtime/internal/application/usersnippets"
	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/cgjail"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/connector"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/embeddings"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/mcphub"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/mcpservers"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/middlewareplugin"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/module/gateway"
	appdbmod "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/appdb"
	bashmod "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/bash"
	catalogmod "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/catalog"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/database"
	httpmod "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/http"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/mcp"
	phonemod "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/phone"
	vcsmod "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/vcs"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/objstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"
	persistdb "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/tokenizer"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/errsink"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/hostenv"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safehttp"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/index"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/meta"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/wiring"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/turn"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/http"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/realtime/socketio"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server/httplimit"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server/mcpoauth"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
	"github.com/lmittmann/tint"
	"gorm.io/gorm"
)

type Daemon struct {
	// desk is the ContactDesk a build registered with UseContactDesk; nil without one.
	desk ContactDesk

	appState sync.Map

	cfg                 *config.Config
	logger              *slog.Logger
	logFile             *os.File
	httpSrv             *http.Server
	v1Handler           nethttp.Handler
	ipLimiter           *httplimit.Limiter
	userLimiter         *httplimit.Limiter
	embedSessionLimiter *httplimit.Limiter
	rt                  ports.RealtimeServer
	bus                 ports.ServiceBus
	modules             *module.Registry
	gdb                 *gorm.DB
	scope               *modulescope.Registry
	errsink             *errsink.Sink

	sessionStore    *sessionstore.Bus
	sessionFlusher  *sessionstore.DiskFlusher
	sessionPaths    sessionstore.Paths
	envelopeBuilder *sessionstore.EnvelopeBuilder
	bridge          *SocketIOBridge
	workspaceLive   *workspaceLive
	blobStore       *blobstore.Store
	// objects are the buckets every file lives in: R2 in production, so no file stays on any server.
	objects         objstore.Buckets
	officeConverter *officeConverter

	keySets       []*JWKS
	jwtVerifier   *JWTVerifier
	tokenExchange *TokenExchange
	gatewayTokens *GatewayTokens
	authValidator AuthValidator

	workerMgr         *worker.Manager
	llmClient         *llm.Client
	llmService        interface{ Shutdown() }
	embeddingsClient  *embeddings.Client
	tokenizerClient   *tokenizer.Client
	serviceGateway    *gateway.Server
	gatewayAddr       string
	gatewaySecret     string
	contextBG         atomic.Pointer[contextsvc.Background]
	summaryMaintainer *summaryMaintainer
	summarySlider     *summarySlider
	contextTracker    *contextsvc.Tracker
	compactor         *contextCompactor
	ctxParts          sync.Map
	identityVars      sync.Map
	compactionAttempt sync.Map // sessionID -> time.Time of last proactive compaction attempt
	agents            *subagent.Manager

	appCompiler  *compiler.Compiler
	appMgr       appmgr.Manager
	provisioner  *provision.Provisioner
	userSkills   *userskills.Store
	userSnippets *usersnippets.Store
	mcpCatalog   *mcpCatalog
	hubToolCat   *hubToolCatalog
	mcpOAuth     *mcpoauth.Service

	managedMCP     *mcpservers.Store
	creds          *credentials.Store
	credResolver   *credentials.Resolver
	sealer         credentials.Sealer
	moduleSettings *modulesettings.Store
	mcpHub         *mcphub.Client

	engine           agentrun.Runner
	grantOnce        func(sessionID, toolName string, params map[string]any)
	oneShot          agentrun.OneShotInvoker
	hookSrc          *hookSource
	promptBuilder    *wiring.Builder
	sessionRunner    *sessionRunner
	lifecycle        lifecycleFirer
	approvalRegistry *approval.Registry
	background       *bgtask.Manager
	eventBus         ports.EventBus

	secretsOnce sync.Once
	// functions: the declarations and recent runs of apps' own code (functions/).
	functions *appFunctions
	secrets   *secretStore

	modelDefaults *modelDefaultsStore

	previewSecret     []byte
	previewSecretOnce sync.Once
	previewLastKey    sync.Map

	thumbQueueOnce sync.Once
	thumbQueue     chan thumbJob

	// Applications built into the daemon (vertical.go), built once on first use.
	verticalsOnce sync.Once
	verticalList  []Vertical

	// In-flight KB ingest jobs by document id, so deleting/cancelling a document
	// stops its crawl instead of letting it run to completion.
	kbJobsMu      sync.Mutex
	kbJobs        map[string]context.CancelFunc
	thumbInflight sync.Map

	once    sync.Once
	cfgPath string
}

func (d *Daemon) SetConfigPath(path string) { d.cfgPath = path }

func Build(cfg *config.Config) (*Daemon, error) {
	if isolatesAgents(cfg) && os.Getenv(safehttp.EgressGuardEnv) == "" {
		_ = os.Setenv(safehttp.EgressGuardEnv, "1")
	}
	if isolatesAgents(cfg) && os.Getenv(bashmod.SandboxEnv) == "" {
		_ = os.Setenv(bashmod.SandboxEnv, "bwrap")
	}
	var cgroupSetupErr error
	cgroupEnvelope := cgjail.Envelope()
	if cfg.Server.Cloud && os.Getenv(cgjail.RequiredEnv) == "" {
		_ = os.Setenv(cgjail.RequiredEnv, "1")
	}
	if cfg.Server.Cloud && os.Getenv(cgjail.JailsEnv) == "" {
		if jails, jerr := cgjail.Setup(cgroupEnvelope); jerr == nil {
			_ = os.Setenv(cgjail.JailsEnv, jails)
		} else {
			cgroupSetupErr = jerr
		}
	}
	if isolatesAgents(cfg) && os.Getenv(bashmod.SandboxProbeAddrEnv) == "" && cfg.Server.Port > 0 {
		_ = os.Setenv(bashmod.SandboxProbeAddrEnv, net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Server.Port)))
	}
	if strings.TrimSpace(cfg.Server.WorkdirQuota) != "" && os.Getenv(workdir.QuotaEnv) == "" {
		_ = os.Setenv(workdir.QuotaEnv, "1")
	}
	if len(cfg.Server.SandboxNetworkApps) > 0 && os.Getenv(bashmod.SandboxNetAppsEnv) == "" {
		_ = os.Setenv(bashmod.SandboxNetAppsEnv, strings.Join(cfg.Server.SandboxNetworkApps, ","))
	}
	logger, logFile := newLogger(cfg)
	if err := configureFeatures(cfg.Features, logger); err != nil {
		return nil, err
	}
	// a server whose operator turned agent commands off (modules.disabled: [bash]) needs neither their limits nor their
	// sandbox: neither is checked, and their absence is not reported at every start
	runsCommands := !slices.Contains(cfg.Modules.Disabled, "bash") && (len(cfg.Modules.Enabled) == 0 || slices.Contains(cfg.Modules.Enabled, "bash"))
	if isolatesAgents(cfg) && runsCommands {
		if cgroupSetupErr != nil && cfg.Server.Cloud {
			logger.Error("agent commands run without resource limits", "err", cgroupSetupErr.Error())
		} else if jails := os.Getenv(cgjail.JailsEnv); jails != "" {
			logger.Info("agent commands capped", "jails", jails, "memory_mb", cgroupEnvelope.MemoryBytes>>20, "cpus", cgroupEnvelope.CPUs, "pids", cgroupEnvelope.Pids)
		}
		go func() {
			time.Sleep(15 * time.Second)
			if err := bashmod.SandboxHealth(); err != nil {
				logger.Error("agent commands are refused: their protection does not start", "err", err.Error())
			} else {
				logger.Info("agent command protection ready")
			}
		}()
	}

	gdb, err := db.Open(db.Options{
		Driver:          cfg.Database.Driver,
		DSN:             cfg.Database.DSN,
		MaxOpenConns:    cfg.Database.MaxOpenConns,
		MaxIdleConns:    cfg.Database.MaxIdleConns,
		ConnMaxLifetime: cfg.Database.ConnMaxLifetime,
		LogLevel:        cfg.Database.LogLevel,
	}, logger)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: db: %w", err)
	}
	if err := db.AutoMigrate(gdb); err != nil {
		return nil, fmt.Errorf("bootstrap: migrate: %w", err)
	}
	db.TrustAbsence(gdb)
	scope, err := modulescope.Parse(os.Getenv("FLUXRT_PRODUCT_SCOPES"))
	if err != nil {
		logger.Error("module scope: FLUXRT_PRODUCT_SCOPES is not valid JSON, nothing is observed", "err", err.Error())
		scope = nil
	}
	if scope != nil {
		obs := modulescope.NewObserver(scope)
		if err := obs.Register(gdb); err != nil {
			logger.Error("module scope: observer not registered", "err", err.Error())
			scope = nil
		} else {
			go obs.Report(context.Background(), 5*time.Minute, logger)
			logger.Info("module scope: observing, nothing is hidden")
		}
	}

	flusher, store, paths, err := buildSessionStore(cfg, logger)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: session store: %w", err)
	}

	bus := servicebus.New()
	evtBus := eventbus.New(logger)
	mods := module.Default.WithBus(busAdapter{bus: bus})
	if off := mods.Restrict(cfg.Modules.Enabled, cfg.Modules.Disabled); len(off) > 0 {
		logger.Info("modules turned off by the configuration", "modules", off)
	}

	// Per-IP HTTP flood guard. Disabled by default (nil limiter, zero hot-path
	// cost) so desktop/self-host are never throttled; the cloud opts in via
	// limits.http_per_ip_rps. RealIP (set in the http adapter) makes RemoteAddr
	// the true client address.
	ipLimiter := httplimit.New(cfg.Limits.HTTPPerIPRPS, cfg.Limits.HTTPPerIPBurst)
	// Per-account fair-use baseline (keyed by JWT user id). Applied to everyone
	// today via config; Tranche 2 lets a plan override it per-tier. nil = off.
	userLimiter := httplimit.New(cfg.Limits.PerUserRPS, cfg.Limits.PerUserBurst)
	// Anti-abuse net on NEW embed-session creation, keyed by (app id + client IP).
	// Admission only, disabled by default (nil = zero cost, allows). See Limits.
	embedSessionLimiter := httplimit.New(cfg.Limits.EmbedSessionRPS, cfg.Limits.EmbedSessionBurst)

	// Free-disk watcher on the data volume (workdirs). Disabled by default
	// (min-free 0 → desktop/self-host unaffected); the cloud sets
	// limits.min_free_disk_mb. Background statfs only; callers read an atomic.
	diskguard.Configure(cfg.Sessions.Root, cfg.Limits.MinFreeDiskMB<<20)
	// Lower the http.download ceiling from config (0 = keep the 10 GiB default).
	httpmod.SetMaxDownloadBytes(cfg.Limits.MaxDownloadMB << 20)

	var projectOrigin func(string) bool
	if cfg.PublicAPI.Enabled && gdb != nil {
		projectOrigin = publicapi.NewOriginChecker(gdb, 30*time.Second)
	}
	httpSrv := http.New(http.Options{
		Addr:            cfg.Server.Host + ":" + strconv.Itoa(cfg.Server.Port),
		ReadTimeout:     cfg.Server.ReadTimeout,
		WriteTimeout:    cfg.Server.WriteTimeout,
		HandlerTimeout:  cfg.Server.HandlerTimeout,
		ShutdownTimeout: cfg.Server.ShutdownTimeout,
		CORSOrigins:     cfg.Server.CORSOrigins,
		ProjectOrigin:   projectOrigin,
		Middlewares: []func(nethttp.Handler) nethttp.Handler{
			httplimit.Middleware(ipLimiter, func(r *nethttp.Request) string { return r.RemoteAddr }),
		},
	}, logger)

	socketOrigins := append([]string{}, cfg.Server.CORSOrigins...)
	for _, h := range []string{cfg.Server.Host, "127.0.0.1", "localhost"} {
		if h == "" {
			continue
		}
		socketOrigins = append(socketOrigins,
			fmt.Sprintf("http://%s:%d", h, cfg.Server.Port))
	}

	siosrv := socketio.New(socketio.Options{
		Path:                     "/socket.io/",
		Namespace:                "/events",
		PingInterval:             cfg.SocketIO.PingInterval,
		PingTimeout:              cfg.SocketIO.PingTimeout,
		ConnectTimeout:           cfg.SocketIO.ConnectTimeout,
		MaxHTTPBufferSize:        cfg.SocketIO.MaxHTTPBufferSize,
		AllowedOrigins:           socketOrigins,
		ExtraOrigin:              projectOrigin,
		RedisURL:                 cfg.SocketIO.RedisURL,
		MaxDisconnectionDuration: 2 * time.Minute,
	}, logger)

	httpSrv.Router().Handle("/socket.io/*", siosrv.Handler())

	builder := sessionstore.NewEnvelopeBuilder(cfg.Sessions.InstanceID, cfg.Sessions.Capabilities)

	var (
		keySets     []*JWKS
		jwtVerifier *JWTVerifier
		exchange    *TokenExchange
		authVal     AuthValidator = NullAuth{}
	)
	if cfg.Auth.Enabled {
		trusted, sets := trustedIssuers(cfg, logger)
		keySets = sets
		if cfg.Auth.TokenExchange.Enabled {
			x, err := NewTokenExchange(cfg.Auth.TokenExchange)
			if err != nil {
				return nil, fmt.Errorf("bootstrap: token exchange: %w", err)
			}
			exchange = x
			trusted = append(trusted, x.TrustedIssuer())
		}
		if len(trusted) > 0 {
			jwtVerifier = NewMultiIssuerVerifier(cfg.Auth.JWTLeeway, trusted...)
			if exchange != nil {
				exchange.UseVerifier(jwtVerifier)
			}
			authVal = &JWTAuthValidator{Verifier: jwtVerifier, DevMode: cfg.Auth.DevMode}
		}
		if cfg.Auth.Issuer != "" {
			startRevocationFeed(revocationFeedURL(cfg.Auth.JWKSURL, os.Getenv("FLUXRT_AUTH_URL")), logger)
		}
	}
	var gatewayTokens *GatewayTokens
	if cfg.Auth.GatewayTokens.Enabled {
		g, err := NewGatewayTokens(cfg.Auth.GatewayTokens)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: gateway tokens: %w", err)
		}
		gatewayTokens = g
	}
	if cfg.Auth.Enabled && !cfg.Auth.DevMode && jwtVerifier == nil {
		return nil, fmt.Errorf("bootstrap: auth.enabled with dev_mode off requires a JWT verifier (set auth.issuer and auth.jwks_url, or auth.issuers); refusing to start in header-trust mode")
	}

	bridge := NewSocketIOBridge(siosrv, store, builder, paths, authVal, logger)

	wmgr := worker.NewManager(logger)

	compileSources := []catalog.ManifestSource{catalog.RegistrySource{Registry: mods}}
	for _, dir := range manifestDirsFor() {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			compileSources = append(compileSources, catalog.DirSource{Dir: dir})
		}
	}
	appCompiler := compiler.New().WithSources(compileSources...)
	appRoot := cfg.Apps.Root
	if !filepath.IsAbs(appRoot) {
		if abs, err := filepath.Abs(appRoot); err == nil {
			appRoot = abs
		}
	}
	if err := os.MkdirAll(appRoot, 0o755); err != nil {
		return nil, fmt.Errorf("bootstrap: mkdir apps root: %w", err)
	}
	hostenv.Allow(cfg.Apps.Env.All, cfg.Apps.Env.Allow)
	am, err := appmgr.New(appmgr.Config{
		DB:           gdb,
		Root:         appRoot,
		Compiler:     appCompiler,
		Logger:       logger,
		Channel:      cfg.Apps.Channel,
		Cloud:        cfg.Server.Cloud,
		NoGateway:    strings.TrimSpace(cfg.Workers.LLM.GatewayURL) == "",
		Builtins:     cfg.Apps.Builtins,
		Install:      cfg.Apps.Install,
		HubProvision: cfg.Apps.HubProvision,
		Hub: appmgr.HubConfig{
			URL:             cfg.Apps.Hub.URL,
			Timeout:         cfg.Apps.Hub.Timeout,
			VerifySSL:       cfg.Apps.Hub.VerifySSL,
			MaxArchiveBytes: cfg.Apps.Hub.MaxArchiveBytes,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("bootstrap: appmgr: %w", err)
	}
	database.Setup(am)

	var mcpOAuth *mcpoauth.Service
	var mcpSrvStore *mcpservers.Store
	var credStore *credentials.Store
	var credResolver *credentials.Resolver
	var moduleSettings *modulesettings.Store
	var appSecrets *secretStore
	var kbSealer credentials.Sealer
	if sealer, serr := mcpoauth.NewSealer(mcpoauth.DefaultKeyPath()); serr != nil {
		logger.Warn("bootstrap: mcp oauth + managed servers + credential vault disabled (key file unavailable)", slog.String("error", serr.Error()))
	} else {
		kbSealer = sealer
		mcpOAuth = mcpoauth.NewService(gdb, sealer)
		mcpSrvStore = mcpservers.NewStore(gdb, sealer)
		mcp.Setup(mcpSrvStore)
		credStore = credentials.NewStore(gdb, sealer)
		credResolver = credentials.NewResolver(credStore)
		moduleSettings = modulesettings.NewStore(gdb, sealer)
		appSecrets = newPersistedSecretStore(gdb, sealer)
	}

	if cfg.Apps.Hub.DaemonKey != "" && os.Getenv("FLUXRT_DAEMON_KEY") == "" {
		_ = os.Setenv("FLUXRT_DAEMON_KEY", cfg.Apps.Hub.DaemonKey)
	}

	d := &Daemon{
		cfg:                 cfg,
		logger:              logger,
		logFile:             logFile,
		httpSrv:             httpSrv,
		ipLimiter:           ipLimiter,
		userLimiter:         userLimiter,
		embedSessionLimiter: embedSessionLimiter,
		rt:                  siosrv,
		bus:                 bus,
		eventBus:            evtBus,
		modules:             mods,
		gdb:                 gdb,
		scope:               scope,
		sessionStore:        store,
		sessionFlusher:      flusher,
		sessionPaths:        paths,
		envelopeBuilder:     builder,
		bridge:              bridge,
		keySets:             keySets,
		jwtVerifier:         jwtVerifier,
		tokenExchange:       exchange,
		gatewayTokens:       gatewayTokens,
		authValidator:       authVal,
		workerMgr:           wmgr,
		appCompiler:         appCompiler,
		appMgr:              am,
		provisioner:         provision.New(filepath.Join(filepath.Dir(cfg.Apps.Root), "tools"), nil, logger),
		userSkills:          userskills.NewStore(gdb),
		userSnippets:        usersnippets.NewStore(gdb),
		mcpOAuth:            mcpOAuth,
		managedMCP:          mcpSrvStore,
		creds:               credStore,
		credResolver:        credResolver,
		sealer:              kbSealer,
		moduleSettings:      moduleSettings,
		secrets:             appSecrets,
		modelDefaults:       newModelDefaultsStore(gdb),
		mcpHub:              mcphub.NewClient(cfg.Apps.Hub.URL, cfg.Apps.Hub.Timeout, cfg.Apps.Hub.VerifySSL),
	}
	if newContactDesk != nil {
		d.desk = newContactDesk(d)
	}
	connector.Guard = d.connectorGuard
	sessionstore.WorkHidden = d.appHidesWork
	llm.FreshUserJWT = d.freshGatewayJWT
	sessionstore.ReplyFilter = func(_ string, text string) string { return withoutInternals(text) }
	// Error collector: the daemon only CAPTURES here (writes an isolated
	// errors.db); the admin dashboard is served by the web client, which reads
	// that file. A failure to open it is non-fatal — capture degrades to a no-op.
	if home, herr := os.UserHomeDir(); herr == nil {
		if es, eerr := errsink.New(filepath.Join(home, ".fluxrt", "errors.db"), logger); eerr == nil {
			d.errsink = es
			// Route every recovered goroutine panic into the error store so the
			// admin dashboard sees them, not just the log. Capture is nil-safe
			// and non-blocking, so this never slows a goroutine.
			safego.Reporter = func(name string, recovered any, stack []byte) {
				es.Capture(errsink.Event{
					Kind:    "goroutine-panic",
					Source:  name,
					Message: fmt.Sprintf("%v", recovered),
					Stack:   string(stack),
				})
			}
		} else {
			logger.Warn("errsink: disabled (open failed, non-fatal)", "err", eerr.Error())
		}
	}
	bridge.BrainFor = d.brainFor
	bridge.SessionWindowBrain = d.sessionWindowBrain
	bridge.PreWarmContext = d.preWarmContext
	bridge.IsChannelMember = d.isChannelMemberSession
	bridge.WarmModelWindow = d.warmModelWindowFor
	bridge.CompactionThreshold = d.sessionCompactionThreshold
	bridge.TriggerCompaction = d.maybeTriggerCompaction
	bridge.UserOffline = func(userID string) {
		for _, hook := range userOfflineHooks {
			hook(d, userID)
		}
	}
	bridge.TurnActive = func(sid string) bool { return d.sessionRunner.IsRunning(sid) }
	bridge.PreviewValidator = d.checkPreviewToken
	bridge.AppVisible = func(ctx context.Context, userID, appID string) bool {
		if d.appMgr == nil {
			return true
		}
		app, err := d.appMgr.GetApp(ctx, appID)
		return err == nil && d.appVisible(ctx, app, userID)
	}
	if bd := d.provisioner.BinDir(); bd != "" {
		os.Setenv("PATH", bd+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	appdbmod.Setup(appdbmod.Resolvers{RunSQL: d.runAppSQL})
	phonemod.Setup(phoneBackend{d: d})
	for _, setupModules := range moduleSetups {
		setupModules(d)
	}
	connCatalog := newConnectorCatalog()
	catalogmod.Setup(catalogmod.Resolvers{
		SearchConnectors: connCatalog.search,
		ListModels:       d.listGatewayModels,
		TestModel:        d.testModelForAgent,
		UserPlan:         d.userPlanID,
	})
	// Source-control tools for the coding agent (branch/commit/push/open PR).
	// Reuses the workspace's EXISTING persisted GitHub auth: the same per-user,
	// refresh-on-read resolution as the github/* HTTP endpoints. Nothing here
	// changes those endpoints, gitrepo, or the auth store — it only calls them.
	vcsmod.Setup(vcsmod.Resolvers{
		Token: func(ctx context.Context, userID string) (string, error) {
			// Same resolution as the github/* HTTP endpoints: Connector Hub first,
			// legacy stores as fallback — so the coding agent clones/pushes with the
			// exact GitHub token the user connected in the new connectors panel.
			return d.githubTokenFor(ctx, userID), nil // "" = not connected
		},
		RepoLink: func(wd string) (vcsmod.RepoInfo, bool) {
			st := readGithubLink(wd)
			if st == nil || st.FullName == "" {
				return vcsmod.RepoInfo{}, false
			}
			return vcsmod.RepoInfo{FullName: st.FullName, URL: st.URL, Branch: st.Branch}, true
		},
		OpenPR: d.githubOpenPR,
		LinkRepo: func(ctx context.Context, wd, userID, repo string, create, private bool) (vcsmod.RepoInfo, error) {
			st, err := d.linkRepoToWorkspace(ctx, wd, userID, repo, create, private)
			if err != nil {
				return vcsmod.RepoInfo{}, err
			}
			return vcsmod.RepoInfo{FullName: st.FullName, URL: st.URL, Branch: st.Branch}, nil
		},
	})
	// Refresh-on-read: register how to renew each OAuth provider's token so
	// GetToken never hands back a silently-expired one (the "connected but 401"
	// class of bug). Dormant when a token doesn't expire (ExpiresAt==0).
	if d.mcpOAuth != nil {
		d.mcpOAuth.RegisterRefresher(githubProviderKey, func(ctx context.Context, refreshToken string) (*mcpoauth.Token, error) {
			cid, csec := d.githubOAuthCredsCtx(ctx)
			if cid == "" || csec == "" {
				return nil, fmt.Errorf("github oauth creds not configured")
			}
			return githubRefreshToken(ctx, cid, csec, refreshToken)
		})
	}
	if v, ok := authVal.(*JWTAuthValidator); ok && cfg.PublicAPI.Enabled && gdb != nil {
		v.EndUser = d.exchangeCredential
	}
	d.MountAPI()
	MountAuthProxy(httpSrv.Router(), cfg.Auth.ServiceURL)
	return d, nil
}

func buildSessionStore(cfg *config.Config, logger *slog.Logger) (*sessionstore.DiskFlusher, *sessionstore.Bus, sessionstore.Paths, error) {
	root := cfg.Sessions.Root
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, nil, sessionstore.Paths{}, fmt.Errorf("resolve session root: %w", err)
		}
		root = filepath.Join(home, ".fluxrt", "sessions")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, nil, sessionstore.Paths{}, fmt.Errorf("mkdir session root: %w", err)
	}

	paths := sessionstore.NewPaths(root)
	flusher, err := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths:            paths,
		NumShards:        cfg.Sessions.NumShards,
		QueueCapPerShard: cfg.Sessions.QueueCapPerShard,
		BatchMax:         cfg.Sessions.BatchMax,
		FlushInterval:    cfg.Sessions.FlushInterval,
		Fsync:            cfg.Sessions.Fsync,
		FDCachePerShard:  cfg.Sessions.FDCachePerShard,
		PerSidQuotaPct:   cfg.Sessions.PerSidQuotaPct,
		OnWriteError: func(err error, sid string) {
			logger.Error("sessionstore: write failed",
				slog.String("sid", sid), slog.String("err", err.Error()))
		},
	})
	if err != nil {
		return nil, nil, sessionstore.Paths{}, err
	}

	bus, err := sessionstore.NewBus(sessionstore.BusConfig{
		Paths:                  paths,
		Flusher:                flusher,
		Logger:                 logger,
		SubscriberQueueSize:    cfg.Sessions.SubscriberQueueSize,
		SubscriberMaxSlowDrops: cfg.Sessions.SubscriberMaxSlowDrops,
		MaxStatesInMemory:      cfg.Sessions.MaxStatesInMemory,
		StateIdleEvictAfter:    cfg.Sessions.StateIdleEvictAfter,
		EvictionInterval:       cfg.Sessions.EvictionInterval,
	})
	if err != nil {
		return nil, nil, sessionstore.Paths{}, err
	}
	return flusher, bus, paths, nil
}

func manifestDirsFor() []string {
	out := []string{}
	if v := os.Getenv("FLUXRT_MANIFESTS"); v != "" {
		out = append(out, v)
	}
	if exe, err := os.Executable(); err == nil {
		out = append(out, filepath.Join(filepath.Dir(exe), "manifests"))
	}
	if wd, err := os.Getwd(); err == nil {
		out = append(out, filepath.Join(wd, "manifests"))
	}
	return out
}

type busAdapter struct{ bus ports.ServiceBus }

func (a busAdapter) Register(m domainmodule.Module) error { return a.bus.Register(m) }
func (a busAdapter) Unregister(id string) error           { return a.bus.Unregister(id) }

func (d *Daemon) Logger() *slog.Logger                           { return d.logger }
func (d *Daemon) ServiceBus() ports.ServiceBus                   { return d.bus }
func (d *Daemon) Realtime() ports.RealtimeServer                 { return d.rt }
func (d *Daemon) Modules() *module.Registry                      { return d.modules }
func (d *Daemon) DB() *gorm.DB                                   { return d.gdb }
func (d *Daemon) SessionStore() *sessionstore.Bus                { return d.sessionStore }
func (d *Daemon) SessionFlusher() *sessionstore.DiskFlusher      { return d.sessionFlusher }
func (d *Daemon) EnvelopeBuilder() *sessionstore.EnvelopeBuilder { return d.envelopeBuilder }
func (d *Daemon) SocketIOBridge() *SocketIOBridge                { return d.bridge }
func (d *Daemon) SessionPaths() sessionstore.Paths               { return d.sessionPaths }
func (d *Daemon) WorkerManager() *worker.Manager                 { return d.workerMgr }
func (d *Daemon) LLM() *llm.Client                               { return d.llmClient }
func (d *Daemon) Engine() agentrun.Runner                        { return d.engine }
func (d *Daemon) EventBus() ports.EventBus                       { return d.eventBus }

func (d *Daemon) buildEngine() {
	if d.llmClient == nil {
		d.logger.Info("daemon: runtime engine disabled (no LLM client)")
		return
	}
	eng, err := runtime.New(d.appMgr, d.sessionStore, d.llmClient, d.logger)
	if err != nil {
		d.logger.Error("daemon: runtime engine build failed",
			slog.String("err", err.Error()))
		return
	}
	eng.Pool = turn.NewPool(turn.PoolConfig{
		GlobalCap:  d.cfg.Runtime.MaxConcurrentTurnsGlobal,
		PerAppCap:  d.cfg.Runtime.MaxConcurrentTurnsPerApp,
		PerUserCap: d.cfg.Runtime.MaxConcurrentTurnsPerUser,
		AppCap:     d.appConcurrencyCap,
	})

	eng.Streaming = d.cfg.Runtime.Streaming
	eng.ContextTouch = d.touchContext
	eng.DrainMidTurnInject = d.drainMidTurnInject
	eng.ApprovalSummary = func(userID, toolName string, params map[string]any) string {
		summary, _ := humanApproval(toolName, params, UserLocale(userID))
		return summary
	}
	eng.ContextRecordParts = d.recordContextParts
	if d.contextTracker == nil {
		d.contextTracker = contextsvc.NewTracker()
	}
	eng.ContextLookup = d.contextTracker.Get
	eng.ConnectorScopes = d.connectorScopesForSession
	if f := sessionHooks.TaskContext; f != nil {
		eng.TaskContext = func(sessionID string) map[string]any { return f(d, sessionID) }
	}
	if f := sessionHooks.Modules; f != nil {
		eng.SessionModules = func(sessionID string) []string { return f(d, sessionID) }
	}
	if f := sessionHooks.ToolGuard; f != nil {
		eng.SessionToolGuard = func(sessionID, toolName string) string { return f(d, sessionID, toolName) }
	}
	eng.IdentityGuard = d.identityGuard
	eng.ChannelBriefing = d.channelBriefingForSession
	eng.IdentityVars = d.identityVarsForSession
	eng.AccountProfile = func(userID string) map[string]any {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return d.endUserProfile(ctx, userID)
	}
	if f := sessionHooks.LocalizeNames; f != nil {
		eng.LocalizeNames = func(sessionID, text string) string { return f(d, sessionID, text) }
	}
	if f := sessionHooks.LanguageNote; f != nil {
		eng.LanguageNote = func(sessionID string) string { return f(d, sessionID) }
	}
	eng.UserTimezone = func(userID string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return d.userTimezone(ctx, userID)
	}
	onUserTimezone = d.browserTimezone
	onUserLocale = d.rememberUserLocale
	lookupUserLocale = d.storedUserLocale
	lookupUserTimezone = func(userID string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return d.cachedUserTZ(ctx, userID).tz
	}
	eng.ModelWindowLookup = d.gatewayModelWindow
	eng.ModelWindowWarm = d.warmModelWindow
	eng.ToolTimeout = d.cfg.Runtime.ToolTimeout
	eng.ResponseNormalizer = llm.NormalizeTextToolCalls
	d.approvalRegistry = approval.NewRegistry()
	eng.ApprovalRegistry = d.approvalRegistry

	mcpCat := newMCPCatalog(d.modules, d.appMgr, d.mcpOAuth, d.managedMCP)
	d.mcpCatalog = mcpCat
	var connectorCat *hubToolCatalog
	if hubClient, ok := connector.NewClient(); ok {
		connectorCat = newHubToolCatalog(hubClient)
	}
	d.hubToolCat = connectorCat
	if d.mcpOAuth != nil {
		d.mcpOAuth.SetServerAuthLookup(d.mcpServerAuthLookup)
		d.mcpOAuth.SetServerURLLookup(d.mcpServerURLLookup)
		d.mcpOAuth.SetRedirectBase(d.previewBaseURL())
		d.mcpOAuth.SetPieceRedirectURL(d.cfg.OAuth.PieceRedirectURL)
	}
	eng.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{
		Lookup: registryToolSpecs{Registry: d.modules, MCP: mcpCat, Connector: connectorCat},
		// Per-user connector authorization: the gate resolves through the exact
		// same effectiveAllowed the tool catalog uses, so what the agent can CALL
		// always matches what it can SEE.
		SessionModules: eng.SessionModules,
	}

	eng.PathPolicies = sessionPathPolicies{store: d.sessionStore, apps: d.appMgr}

	eng.MiddlewareCustomFactory = func(name string, cfg map[string]any) (ports.AppMiddleware, error) {
		moduleID, _ := cfg["module"].(string)
		kind, _ := cfg["kind"].(string)
		if moduleID == "" || kind == "" {
			return nil, fmt.Errorf("custom middleware requires `module` and `kind`")
		}
		var timeout time.Duration
		switch v := cfg["timeout"].(type) {
		case int:
			timeout = time.Duration(v) * time.Second
		case int64:
			timeout = time.Duration(v) * time.Second
		case float64:
			timeout = time.Duration(v * float64(time.Second))
		}
		failOpen := true
		if b, ok := cfg["fail_open"].(bool); ok {
			failOpen = b
		}
		return middlewareplugin.New(middlewareplugin.Options{
			Name:     "custom:" + moduleID,
			ModuleID: moduleID,
			Kind:     worker.Kind(kind),
			Picker:   d.workerMgr,
			Timeout:  timeout,
			FailOpen: failOpen,
			Logger:   d.logger,
		})
	}

	actions := registryActions{Registry: d.modules, Apps: d.appMgr, MCP: mcpCat, Connector: connectorCat}
	contextBuilder := wiring.New(actions)
	if d.embeddingsClient != nil {
		contextBuilder = contextBuilder.WithEmbeddings(d.embeddingsClient)
	}
	contextBuilder = contextBuilder.WithCloud(d.cfg.Server.Cloud)
	contextBuilder = contextBuilder.WithKnowledge(knowledgeGrants{d: d})
	contextBuilder = contextBuilder.WithContributors(registryContributors{Registry: d.modules})
	// Single runtime source of connector tools: the Connector Hub, resolved live
	// per (user, app). When wired, the context builder merges connector tools and
	// emits the connectors prompt section from it.
	if connectorCat != nil {
		contextBuilder = contextBuilder.WithConnectors(connectorCat)
	}
	d.functions = newAppFunctions()
	contextBuilder.AppFunctions = d.appFunctionTools
	eng.Context = contextBuilder
	d.promptBuilder = contextBuilder
	mcpCat.onChange = func(appID string) { contextBuilder.Invalidate(appID, "", "") }

	busAdapter := dispatch.NewBusAdapter(d.bus)
	if d.mcpOAuth != nil {
		busAdapter.UserAuth = d.mcpOAuth
	}
	busAdapter.ModuleConfigs = appModuleConfigSource{apps: d.appMgr, deltas: d.moduleSettings, secrets: d.ensureSecretStore()}
	busAdapter.EventBus = d.eventBus
	busAdapter.AppsRoot = d.cfg.Apps.Root
	if d.appMgr != nil {
		busAdapter.AppReloader = appReloaderAdapter{mgr: d.appMgr, forget: d.forgetApp}
	}
	busAdapter.Embedder = daemonEmbedder{d: d}
	busAdapter.Reranker = daemonReranker{d: d}
	if busAdapter != nil {
		busAdapter.ConnectorAppFor = d.connectorAppForCall
		busAdapter.Pipelines = newToolPipelineSource(
			d.appMgr, d.embeddingsClient, newToolResolver(d.modules), d.logger)
	}

	blobStore := blobstore.New(filepath.Join(d.cfg.Sessions.Root, "blobs"))
	if objects, err := objstore.Open(filepath.Join(d.cfg.Sessions.Root, "objects")); err != nil {
		d.logger.Error("object store not opened: files stay on this server", "err", err)
	} else {
		d.objects = objects
		if objects.Private.Remote() {
			blobStore.WithRemote(objects.Private)
			d.logger.Info("files kept in the object store", "public_url", objects.PublicURL)
		}
	}
	if busAdapter != nil {
		busAdapter.Blobs = blobStore
	}
	eng.Blobs = blobStore
	d.blobStore = blobStore

	d.officeConverter = newOfficeConverter(filepath.Join(d.cfg.Sessions.Root, "pdfcache"), d.logger)

	if d.credResolver != nil {
		eng.CredResolver = d.credResolver
	}
	eng.AppSecrets = daemonAppSecrets{store: d.ensureSecretStore()}

	if gw := strings.TrimSpace(d.cfg.Workers.LLM.GatewayURL); gw != "" {
		eng.MediaGen = mediagen.New(gw)
	}
	decide.Configure(d.cfg.Workers.LLM.GatewayURL, d.cfg.Workers.LLM.DecisionModel, d.cfg.Workers.LLM.DecisionTimeout)

	if busAdapter != nil {
		if wl := d.newWorkspaceLive(); wl != nil {
			busAdapter.FileChangeNotifier = authoringNotifier{d: d, next: wl}
			busAdapter.AfterSuccess = d.afterToolSuccess
			d.workspaceLive = wl
		}
	}

	bgMgr := bgtask.New()
	bgMgr.AttachDispatcher(busAdapter)
	bgMgr.AttachSink(d.sessionStore)
	bgMgr.WorkspaceTouched = func(sessionID string) {
		if d.workspaceLive == nil || d.sessionStore == nil {
			return
		}
		st, err := d.sessionStore.State(sessionID)
		if err != nil || st == nil {
			return
		}
		st.RLock()
		wd := st.Workdir
		st.RUnlock()
		if wd != "" {
			d.workspaceLive.FileChanged(sessionID, wd)
		}
	}
	if d.cfg.Apps.Channel != "server" {
		bgMgr.DevServerDetected = func(sessionID, rawURL string) {
			if d.rt == nil {
				return
			}
			if u, err := neturl.Parse(rawURL); err == nil && u.Port() == strconv.Itoa(d.cfg.Server.Port) {
				return
			}
			_ = d.rt.Emit(context.Background(), bridgeNamespace, "session:"+sessionID, "web_preview:attached", map[string]any{
				"session_id": sessionID,
				"name":       "default",
				"url":        rawURL,
				"type":       "devserver",
			})
			// Opportunistically capture a gallery thumbnail while the dev server
			// is live — these apps ship no static build, so this is the only
			// moment they can be shot. Non-blocking; the render runs in the worker.
			d.enqueueDevServerThumb(sessionID, rawURL)
		}
	}
	d.background = bgMgr

	idleWindow := d.cfg.Runtime.TurnIdleTimeout
	if idleWindow <= 0 {
		idleWindow = turnSafetyCutoff
	}
	if tt := d.cfg.Runtime.ToolTimeout; tt > 0 && tt >= idleWindow {
		d.logger.Warn("daemon: tool_timeout >= turn_idle_timeout; a single slow tool may trip the turn watchdog",
			slog.Duration("tool_timeout", tt),
			slog.Duration("turn_idle_timeout", idleWindow))
	}
	d.sessionRunner = newSessionRunner(func(ctx context.Context, in agentrun.TurnInput) error {
		_, err := eng.Run(ctx, in)
		return err
	}, idleWindow, d.logger)
	d.sessionRunner.queuedHook = d.onTurnQueued
	d.sessionRunner.dequeuedHook = d.onTurnDequeued
	d.sessionRunner.midTurnRefire = d.midTurnRefire
	d.sessionRunner.turnEndedHook = d.onSessionTurnEnded
	d.sessionRunner.turnChainedHook = d.onSessionTurnChained
	bgMgr.AttachWaker(d.sessionRunner)
	eng.BackgroundNotifications = &bgNotifierAdapter{mgr: bgMgr}

	agentMgr := subagent.New(d.logger)
	agentMgr.AttachRunner(eng)
	agentMgr.AttachSink(d.sessionStore)
	agentKV := subagent.NewKV()
	agentMgr.MaxDepth = d.cfg.Runtime.MaxAgentDepth
	agentMgr.MaxAgentsPerRoot = d.cfg.Runtime.MaxAgentsPerSession
	eng.MaxCallAppDepth = d.cfg.Runtime.MaxCallAppDepth
	d.agents = agentMgr
	if n := d.cfg.Runtime.MaxConcurrentLLMCalls; n > 0 {
		eng.LLMSem = runtime.NewPrioritySemaphore(n)
	}

	userSkills := d.userSkills
	skillLoader := skills.NewLayered(
		skills.UserLoaderFunc(func(ctx context.Context, appID, userID, command string) (agentrun.SkillEntry, bool, error) {
			sk, found, err := userSkills.GetByName(ctx, userID, appID, command)
			if err != nil || !found {
				return agentrun.SkillEntry{}, found, err
			}
			return agentrun.SkillEntry{
				Command:     "/" + sk.Name,
				Description: sk.Description,
				Content:     sk.Instructions,
			}, true, nil
		}),
		skills.New(d.appMgr),
	)

	eng.SkillLoader = skillContentAdapter{inner: skillLoader}

	eng.Dispatcher = &meta.MetaDispatcher{
		LocalizeNames: eng.LocalizeNames,
		IndexLookup: func(appID, agentID string) *index.ToolIndex {
			return contextBuilder.IndexFor(appID, agentID)
		},
		Inner:                 busAdapter,
		Background:            bgMgr,
		SkillLoader:           skillLoader,
		Agents:                agentManagerAdapter{m: agentMgr},
		KV:                    agentKV,
		CoordinatorLookup:     newCoordinatorLookup(d.appMgr),
		DelegateAllowedLookup: newDelegateAllowedLookup(d.appMgr),
		Memory:                eng,
		Progress: func(ctx context.Context, ev sessionstore.Event) {
			_, _ = d.sessionStore.AppendDurable(ctx, ev)
		},
		Gate:   eng,
		Logger: d.logger,
		AskUser: &askUserBridge{store: d.sessionStore, reg: d.approvalRegistry, logger: d.logger, paths: d.sessionPaths,
			hasSecret: func(user, app, key string) bool {
				v, ok := d.ensureSecretStore().get(user, app, key)
				return ok && v != ""
			}},
		ClientTools:      &clientToolBridge{store: d.sessionStore, reg: d.approvalRegistry, apps: d.appMgr},
		Functions:        functionBridge{d: d},
		ModeSwitch:       &modeSwitchBridge{apps: d.appMgr, store: d.sessionStore, reg: d.approvalRegistry},
		SessionEvents:    busEventWaiter{store: d.sessionStore},
		AppCaller:        runtime.NewAppCaller(eng),
		AgentMessenger:   agentMessengerBridge{d: d},
		WebBaseURL:       d.cfg.Server.WebBaseURL,
		KnowledgeSearch:  d.knowledgeSearch,
		KnowledgeScopes:  d.connectorScopesForSession,
		IdentityResolver: d.resolveIdentityTarget,
	}

	compactor := newContextCompactor(d.sessionStore, d.appMgr, d.llmClient, d.logger)
	compactor.pin = contextPinInstruction()
	compactor.userReserve = envPositiveInt("FLUXRT_CONTEXT_USER_RESERVE", 0)
	compactor.touch = d.touchContext
	compactor.touchSync = d.touchContextSync
	compactor.credResolver = d.credResolver
	compactor.modelWindow = d.gatewayModelWindow
	compactor.customerOf = d.customerOwner
	compactor.recount = func(sid string) {
		if bg := d.contextBG.Load(); bg != nil {
			bg.Recompute(sid)
		}
	}
	d.compactor = compactor
	if !contextBGSummaryDisabled() {
		workers := 8
		sm := newSummaryMaintainer(d.sessionStore, compactor, d.llmClient, d.logger)
		sm.Start(workers)
		d.summaryMaintainer = sm
		compactor.nonBlocking = true
		compactor.hotPathTruncate = contextHotPathTruncate()
		compactor.prepare = sm.Touch
		eng.PrepareSummary = sm.Touch
		eng.MicroCompactView = true
		if contextHotPathSlide() {
			slider := newSummarySlider(d.sessionStore, compactor, d.llmClient, d.logger, workers)
			d.summarySlider = slider
			compactor.slide = true
			compactor.slideKeep = envFloat("FLUXRT_CONTEXT_SLIDE_KEEP", 0.75)
			compactor.prepare = slider.Touch
			eng.PrepareSummary = slider.Touch
		}
		d.logger.Info("context: background summary maintainer started",
			slog.Int("workers", workers))
	}
	eng.Compactor = compactor
	d.hookSrc = newHookSource(d.appMgr, hooks.ActionDeps{
		Logger:    d.logger,
		Sink:      d.sessionStore,
		Caller:    dispatchCaller{d: eng.Dispatcher},
		Compactor: compactor,
	})
	eng.Hooks = d.hookSrc

	eng.Dispatcher = bgtask.NewPromotingDispatcher(eng.Dispatcher, bgMgr, bgtask.DefaultPromoteThreshold)

	d.engine = eng
	d.grantOnce = eng.GrantOnce
	d.oneShot = eng
	d.lifecycle = eng
	d.logger.Info("daemon: runtime engine ready",
		slog.Int("turn_pool_global", d.cfg.Runtime.MaxConcurrentTurnsGlobal),
		slog.Int("turn_pool_per_app", d.cfg.Runtime.MaxConcurrentTurnsPerApp),
		slog.Int("turn_pool_per_user", d.cfg.Runtime.MaxConcurrentTurnsPerUser),
		slog.Bool("dispatcher_wired", busAdapter != nil),
		slog.Bool("hooks_wired", eng.Hooks != nil),
	)
}

type bgNotifierAdapter struct{ mgr *bgtask.Manager }

func (a *bgNotifierAdapter) DrainNotifications(sessionID string) []agentrun.BackgroundNotification {
	pending := a.mgr.DrainNotifications(sessionID)
	if len(pending) == 0 {
		return nil
	}
	out := make([]agentrun.BackgroundNotification, len(pending))
	for i, p := range pending {
		out[i] = p
	}
	return out
}

func (d *Daemon) HTTPRouter() interface {
	Handle(pattern string, h nethttp.Handler)
} {
	return d.httpSrv.Router()
}

// appVersionRefreshInterval is how often the daemon re-checks hub-sourced
// installed apps against the Hub for a newer version. Version-check data
// doesn't need to be fresher than this - GET /api/apps only ever reads the
// cached column this writes, never the Hub live.
const appVersionRefreshInterval = 6 * time.Hour

func (d *Daemon) startAppVersionRefresh(ctx context.Context) {
	ctx = persistdb.Background(ctx)
	if d.appMgr == nil {
		return
	}
	go func() {
		select {
		case <-time.After(requirementsSettleDelay):
		case <-ctx.Done():
			return
		}
		d.appMgr.RefreshVersionCache(ctx)
		ticker := time.NewTicker(appVersionRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				d.appMgr.RefreshVersionCache(ctx)
			}
		}
	}()
}

func (d *Daemon) Start(ctx context.Context) error {
	d.logger.Info("daemon: starting",
		slog.String("addr", d.httpSrv.HTTPServer().Addr),
		slog.String("db_driver", d.cfg.Database.Driver),
		slog.String("sessions_root", d.cfg.Sessions.Root),
	)

	if err := d.sessionFlusher.Start(); err != nil {
		return fmt.Errorf("daemon: session flusher: %w", err)
	}
	if err := d.sessionStore.Start(ctx); err != nil {
		return fmt.Errorf("daemon: session bus: %w", err)
	}
	d.mirrorAttachments()
	for _, keys := range d.keySets {
		if err := keys.Start(ctx); err != nil {
			return fmt.Errorf("daemon: jwks of %s: %w", keys.cfg.Issuer, err)
		}
	}
	if err := d.workerMgr.Start(); err != nil {
		return fmt.Errorf("daemon: worker manager: %w", err)
	}
	d.startWorkers(ctx)
	d.buildEngine()
	go d.runSignInPrune(ctx)
	d.subscribeToEventBus()
	d.subscribeBrowserFrames()
	if d.agents != nil {
		d.agents.Start(ctx)
	}

	workerisedIDs := d.startWorkerPools(ctx)

	d.reconcileStuckKBDocuments()
	d.startKBRecrawlScheduler(ctx)

	if err := d.appMgr.Bootstrap(ctx); errors.Is(err, appmgr.ErrDeclaredApp) {
		return fmt.Errorf("daemon: %w", err)
	} else if err != nil {
		d.logger.Error("daemon: app manager bootstrap", slog.String("err", err.Error()))
	}
	if err := d.bridge.Start(ctx); err != nil {
		return fmt.Errorf("daemon: bridge: %w", err)
	}
	d.startAgentMsgGC(ctx)
	d.startBackgroundSupervisor(ctx)
	d.startVoiceSupervisor(ctx)
	// Each vertical's jobs (vertical.go); before the task orchestrator, which
	// relies on the task guard a vertical may install.
	d.startVerticals(ctx)
	for _, start := range startupHooks {
		start(d, ctx)
	}
	d.startMemoryRelease(ctx)
	if d.appMgr != nil {
		go d.appMgr.ReconcileHubApps(persistdb.Background(ctx))
		d.startAppVersionRefresh(ctx)
		go func() {
			select {
			case <-time.After(requirementsSettleDelay):
			case <-ctx.Done():
				return
			}
			d.provisionInstalledApps(persistdb.Background(ctx))
		}()
	}

	if errs := d.modules.StartExcept(ctx, workerisedIDs); len(errs) > 0 {
		for _, e := range errs {
			d.logger.Error("daemon: module start error", slog.String("err", e.Error()))
		}
	}

	httpErr := make(chan error, 1)
	go func() {
		if err := d.httpSrv.Start(); err != nil {
			httpErr <- err
		}
		close(httpErr)
	}()

	select {
	case <-ctx.Done():
		return d.Shutdown()
	case err := <-httpErr:
		if err != nil {
			return fmt.Errorf("daemon: http: %w", err)
		}
		return nil
	}
}

func (d *Daemon) Shutdown() error {
	var shutdownErr error
	d.once.Do(func() {
		d.logger.Info("daemon: shutting down")
		d.drainTurns(d.cfg.Server.TurnDrainTimeout)
		ctx, cancel := context.WithTimeout(context.Background(), d.cfg.Server.ShutdownTimeout)
		defer cancel()
		step := d.shutdownStep()

		if err := d.httpSrv.Shutdown(ctx); err != nil {
			d.logger.Warn("daemon: http shutdown error", slog.String("err", err.Error()))
			shutdownErr = err
		}
		step("http")
		d.ipLimiter.Stop()
		d.userLimiter.Stop()
		d.embedSessionLimiter.Stop()
		diskguard.Default.Stop()
		if err := d.rt.Close(ctx); err != nil {
			d.logger.Warn("daemon: socketio close error", slog.String("err", err.Error()))
		}
		step("socketio")
		if errs := d.modules.StopAll(ctx); len(errs) > 0 {
			for _, e := range errs {
				d.logger.Warn("daemon: module stop error", slog.String("err", e.Error()))
			}
		}
		step("modules")
		if d.bridge != nil {
			_ = d.bridge.Stop(ctx)
		}
		if bg := d.contextBG.Load(); bg != nil {
			bg.Stop()
		}
		if d.summaryMaintainer != nil {
			d.summaryMaintainer.Stop()
		}
		if d.summarySlider != nil {
			d.summarySlider.Stop()
		}
		if d.agents != nil {
			d.agents.Stop()
		}
		step("background")
		if d.workerMgr != nil {
			if d.llmService != nil {
				d.llmService.Shutdown()
			}
			if err := d.workerMgr.Stop(ctx); err != nil {
				d.logger.Warn("daemon: worker manager stop error", slog.String("err", err.Error()))
			}
		}
		step("workers")
		if d.serviceGateway != nil {
			d.serviceGateway.Stop()
		}
		d.errsink.Stop()
		if d.eventBus != nil {
			_ = d.eventBus.Close(ctx)
		}
		for _, keys := range d.keySets {
			_ = keys.Stop(ctx)
		}
		step("services")
		flushCtx, cancelFlush := context.WithTimeout(context.Background(), d.cfg.Server.ShutdownTimeout)
		defer cancelFlush()
		if err := d.sessionStore.Stop(flushCtx); err != nil {
			d.logger.Warn("daemon: session bus stop error", slog.String("err", err.Error()))
		}
		if err := d.sessionFlusher.Stop(flushCtx); err != nil {
			d.logger.Warn("daemon: session flusher stop error", slog.String("err", err.Error()))
		}
		step("sessions")
		if sqlDB, err := d.gdb.DB(); err == nil {
			_ = sqlDB.Close()
		}
		if d.logFile != nil {
			_ = d.logFile.Close()
		}
	})
	return shutdownErr
}

func (d *Daemon) shutdownStep() func(string) {
	last := time.Now()
	return func(name string) {
		if took := time.Since(last); took > time.Second {
			d.logger.Warn("daemon: slow shutdown step", slog.String("step", name), slog.Duration("took", took))
		}
		last = time.Now()
	}
}

func logStateDir(cfg *config.Config) string {
	if cfg.Database.Driver == "sqlite" && cfg.Database.DSN != "" {
		if dir := filepath.Dir(cfg.Database.DSN); dir != "" && dir != "." {
			return dir
		}
	}
	if cfg.Apps.Root != "" {
		return cfg.Apps.Root
	}
	return "."
}

func newLogger(cfg *config.Config) (*slog.Logger, *os.File) {
	level := slog.LevelInfo
	switch cfg.Logging.Level {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	var w io.Writer = os.Stderr
	var logFile *os.File
	if dir := logStateDir(cfg); dir != "" {
		if f, err := os.OpenFile(filepath.Join(dir, "daemon.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			logFile = f
			w = io.MultiWriter(f, os.Stderr)
		}
	}
	if cfg.Logging.Format == "json" {
		return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level})), logFile
	}
	return slog.New(tint.NewHandler(w, &tint.Options{Level: level, TimeFormat: time.RFC3339})), logFile
}
