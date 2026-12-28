// Package web is birdy's embedded UI and JSON API: login, the live session
// dashboard, per-peer detail, the on-demand looking glass, the event
// timeline, and settings/snapshot management. No frontend build step:
// server-rendered html/template pages plus a little vanilla JS for polling.
package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/lookup"
	"github.com/valcryst/birdy-ng/internal/poller"
	"github.com/valcryst/birdy-ng/internal/snapshot"
	"github.com/valcryst/birdy-ng/internal/store"
	"github.com/valcryst/birdy-ng/internal/updatecheck"
)

// birdClient is the subset of *birdc.Client the web layer calls directly
// (session detail and looking-glass queries; the dashboard instead reads
// from the poller's cached snapshot). Kept as an interface so handlers can
// be tested against a fake instead of a live BIRD socket.
//
// Route listings always go through the paginated Page methods, even from
// the looking glass, a peer carrying a full table could otherwise mean
// loading millions of routes into memory to answer one query.
type birdClient interface {
	ProtocolDetail(ctx context.Context, name string) (birdc.ProtocolDetail, error)
	RoutesForPage(ctx context.Context, prefixOrIP string, query birdc.RoutePageQuery) (birdc.RoutePage, error)
	RoutesForTablePage(ctx context.Context, prefixOrIP, table string, query birdc.RoutePageQuery) (birdc.RoutePage, error)
	RoutingTables(ctx context.Context) ([]string, error)
	RoutesByOriginASNPage(ctx context.Context, origin, transit uint32, table string, query birdc.RoutePageQuery) (birdc.RoutePage, error)
	RoutesByTransitASNPage(ctx context.Context, transit uint32, query birdc.RoutePageQuery) (birdc.RoutePage, error)
	RoutesByProtocolPage(ctx context.Context, name string, query birdc.RoutePageQuery) (birdc.RoutePage, error)
	RoutesExportPage(ctx context.Context, name string, query birdc.RoutePageQuery) (birdc.RoutePage, error)
	RoutesNoExportPage(ctx context.Context, name string, query birdc.RoutePageQuery) (birdc.RoutePage, error)
	RoutesRPKIInvalidPage(ctx context.Context, localASN int64, offset, limit int) (birdc.RoutePage, error)
	// RoutesRPKIInvalidCount is how many there are in total, BIRD counts them, so
	// the dry run can answer "how many would I drop" without listing them all.
	RoutesRPKIInvalidCount(ctx context.Context, localASN int64) ([]birdc.RouteCountEntry, error)

	// The apply pipeline. These act on BIRD's own configured config file, which
	// birdy writes before calling them. ConfigureCheck never changes the running
	// config; ConfigureTimeout applies with an armed auto-revert.
	ConfigureCheck(ctx context.Context) (birdc.ConfigureResult, error)
	ConfigureTimeout(ctx context.Context, seconds int, soft bool) (birdc.ConfigureResult, error)
	ConfigureConfirm(ctx context.Context) (birdc.ConfigureResult, error)
	ConfigureUndo(ctx context.Context) (birdc.ConfigureResult, error)
	// Reload re-runs filters on existing routes without restarting protocols;
	// birdy pairs it with a soft reconfigure so a filter change actually applies.
	Reload(ctx context.Context) (birdc.ConfigureResult, error)
	// RestartProtocol bounces one protocol without touching the config, used to
	// give an RTR session a fresh connection to its cache.
	RestartProtocol(ctx context.Context, name string) error
	// SetProtocolEnabled switches one running protocol without touching the
	// config, and reports whether BIRD changed its state.
	SetProtocolEnabled(ctx context.Context, name string, enabled bool) (bool, error)
	// ReloadBGP refreshes the routes of one running session in one direction, or in
	// both when direction is empty, and returns what BIRD skipped.
	ReloadBGP(ctx context.Context, name, direction string) ([]string, error)
}

type Server struct {
	store    *store.Store
	client   birdClient
	poller   *poller.Poller
	snap     *snapshot.Manager
	log      *slog.Logger
	readOnly bool

	// Where the running config lives, where its backups go, how to invoke
	// `bird -p`, and how long an armed reconfigure has before it auto-reverts.
	birdConfPath    string
	birdBackupDir   string
	birdBinary      string
	applyTimeout    int
	collectionFlags poller.Collection

	// notifier delivers apply/rollback events to alert destinations. nil in
	// tests. metrics gates the unauthenticated Prometheus endpoint; peeringDB
	// gates the PeeringDB lookup that dials out to a third party.
	notifier  alertNotifier
	metrics   bool
	peeringDB bool
	bgpq4Bin  string // non-empty enables IRR expansion via bgpq4
	rdap      *lookup.RDAP
	// peeringDBURL is empty outside tests.
	peeringDBURL string
	lookupCache  lookupCache
	netdiag      bool // enables ping/traceroute reachability diagnostics
	updates      updateChecker
	listenAddr   string
	tls          bool

	// instanceHTTP is the HTTP client remote Birdy instances are read with. nil
	// everywhere but in tests, which means the federation package's guarded
	// default. Tests set it because their stand-in remotes are httptest servers
	// on 127.0.0.1, an address that client refuses to connect to.
	instanceHTTP *http.Client

	// applyMu serialises everything that touches bird.conf and the pending-apply
	// record. HTTP handlers run concurrently, and two applies at once could both
	// pass the no-pending check, both back up and overwrite the file, and leave
	// two pending versions. One writer at a time.
	applyMu sync.Mutex

	// refreshMu serialises remote-instance health refreshes so the background
	// loop and an operator-triggered refresh cannot overlap and both fire a
	// duplicate up/down alert for a single state transition.
	refreshMu sync.Mutex

	login *loginLimiter

	// drafts is the pending model changes adaptive mode writes into the operator's
	// files. Nil means no draft store is wired yet; see ConfigDraftSource.
	drafts ConfigDraftSource

	// accessMu guards accessList, the parsed access whitelist cached from
	// settings so the per-request gate never hits the database, and
	// allowedHosts, the host names the browser UI answers to (host_check.go).
	accessMu     sync.RWMutex
	accessList   []netip.Prefix
	allowedHosts map[string]bool
	// accessLoaded is set by the first reloadAccess, which is how a later one
	// knows there is a previously loaded list to keep when a reload fails.
	accessLoaded bool

	mux *http.ServeMux
}

// StartBackground starts work that is independent of browser request latency.
// The command owns the context, so the worker stops cleanly with the service.
func (s *Server) StartBackground(ctx context.Context) {
	go func() {
		interval := 30 * time.Second
		s.refreshInstanceHealth(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.refreshInstanceHealth(ctx)
			}
		}
	}()
}

// alertNotifier is the slice of the dispatcher the web layer needs: fire an
// event out to the configured destinations, and mail a copy of an applied config
// off the box.
type alertNotifier interface {
	Notify(kind, protocol, message string)
	MailConfig(maskedConfig string)
}

type Config struct {
	Store         *store.Store
	Client        birdClient
	Poller        *poller.Poller
	Snapshot      *snapshot.Manager
	Log           *slog.Logger
	ReadOnly      bool
	BirdConfPath  string
	BirdBackupDir string
	BirdBinary    string
	ApplyTimeout  int
	Notifier      alertNotifier
	Metrics       bool
	PeeringDB     bool
	Bgpq4Bin      string
	NetDiag       bool
	UpdateChecker updateChecker
	// ListenAddr is the address birdy is actually bound to. The UI needs it to
	// tell "reachable from anywhere with an allow-all access list" (the fresh
	// install default, worth warning about) from "loopback only" (nothing off-box
	// can reach it regardless).
	ListenAddr string
	// DraftSource supplies the pending model changes an adaptive apply writes into
	// the operator's own files (see ConfigDraftSource). Nil wires this install's own
	// draft row: the apply and the peer editor must read the same source.
	DraftSource ConfigDraftSource
	// TLS reports whether the outer HTTP server is serving native HTTPS.
	TLS bool
	// CollectionFlags is what the server flags ask for where Settings holds no value.
	CollectionFlags poller.Collection
}

// New builds a Server from cfg, applying defaults for any unset paths and
// timeouts, and wiring up the routes.
func New(cfg Config) *Server {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	birdConfPath := cfg.BirdConfPath
	if birdConfPath == "" {
		birdConfPath = "/etc/bird/bird.conf"
	}
	birdBackupDir := cfg.BirdBackupDir
	if birdBackupDir == "" {
		birdBackupDir = "/var/lib/birdy/bird-backups"
	}
	birdBinary := cfg.BirdBinary
	if birdBinary == "" {
		birdBinary = "bird"
	}
	applyTimeout := cfg.ApplyTimeout
	if applyTimeout <= 0 {
		applyTimeout = 60
	}
	updates := cfg.UpdateChecker
	if updates == nil {
		updates = updatecheck.New()
	}
	s := &Server{
		store:           cfg.Store,
		client:          cfg.Client,
		poller:          cfg.Poller,
		snap:            cfg.Snapshot,
		log:             log,
		readOnly:        cfg.ReadOnly,
		birdConfPath:    birdConfPath,
		birdBackupDir:   birdBackupDir,
		birdBinary:      birdBinary,
		applyTimeout:    applyTimeout,
		collectionFlags: cfg.CollectionFlags,
		notifier:        cfg.Notifier,
		metrics:         cfg.Metrics,
		peeringDB:       cfg.PeeringDB,
		bgpq4Bin:        cfg.Bgpq4Bin,
		rdap:            lookup.NewRDAP(),
		netdiag:         cfg.NetDiag,
		updates:         updates,
		listenAddr:      cfg.ListenAddr,
		drafts:          defaultConfigDrafts(log, cfg.Store, cfg.DraftSource),
		tls:             cfg.TLS,
		login:           newLoginLimiter(),
		mux:             http.NewServeMux(),
	}
	s.routes()
	s.reloadAccess()
	return s
}

func (s *Server) routes() {
	// Public
	s.mux.HandleFunc("GET /login", s.handleLoginForm)
	s.mux.HandleFunc("POST /login", s.handleLoginSubmit)
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", staticHandler()))

	// Prometheus scrape target, unauthenticated and only when explicitly enabled.
	if s.metrics {
		s.mux.HandleFunc("GET /metrics", s.handleMetrics)
	}

	// Authenticated pages
	s.mux.Handle("GET /{$}", s.requireAuth(s.handleDashboard))

	// Peers (birdy's model) and their live sessions. A peer is what birdy says
	// should run; /peers/{name} shows what BIRD is actually running for it. The
	// literal routes below beat the {name} wildcard, whatever the order here.
	s.mux.Handle("GET /peers", s.requireAuth(s.handlePeersList))
	s.mux.Handle("GET /peers/new", s.requireAuth(s.handlePeerNew))
	s.mux.Handle("POST /peers/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePeerSave)))
	// Seed the model from the sessions BIRD is already running, the adoption
	// warm start. Model-only, so it is allowed in read-only mode.
	s.mux.Handle("GET /peers/seed", s.requireAuth(s.handleSeedPage))
	s.mux.Handle("POST /peers/seed", s.requireAuth(s.handleSeedSave))
	// Peer templates live under /peers/templates. Every one of these is a
	// literal path, which the mux ranks above the /peers/{name} wildcard below;
	// store.Peer refuses "templates" as a name so the two can never collide.
	s.mux.Handle("POST /peers/attach", s.requireAuth(s.handlePeersAttach))
	s.mux.Handle("GET /peers/templates", s.requireAuth(s.handlePeerTemplatesList))
	s.mux.Handle("GET /peers/templates/new", s.requireAuth(s.handlePeerTemplateNew))
	s.mux.Handle("POST /peers/templates/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePeerTemplateSave)))
	s.mux.Handle("POST /peers/templates/preview", s.requireAuth(s.handlePeerTemplatePreview))
	s.mux.Handle("GET /peers/templates/{name}/edit", s.requireAuth(s.handlePeerTemplateEdit))
	s.mux.Handle("POST /peers/templates/{name}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePeerTemplateSave)))
	s.mux.Handle("POST /peers/templates/{name}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePeerTemplateDelete)))
	s.mux.Handle("POST /peers/templates/new/preview", s.requireAuth(s.handleBGPTemplateBuilderPreview))
	s.mux.Handle("POST /peers/templates/{name}/edit/preview", s.requireAuth(s.handleBGPTemplateBuilderPreview))
	if s.peeringDB {
		s.mux.Handle("GET /api/peeringdb/{asn}", s.requireAuth(s.handlePeeringDBLookup))
	}
	if s.bgpq4Bin != "" {
		s.mux.Handle("GET /api/irr/prefixes", s.requireAuth(s.handleIRRPrefixes))
		s.mux.Handle("GET /api/irr/asns", s.requireAuth(s.handleIRRASNs))
	}
	s.mux.Handle("GET /peers/{name}", s.requireAuth(s.handlePeerDetail))
	// A session that BIRD reports but birdy does not model may be named like one
	// of the literal routes above ("new", "seed", "templates"); the remote peers
	// list links those through the singular path.
	s.mux.Handle("GET /peer/{name}", s.requireAuth(s.handlePeerDetail))
	s.mux.Handle("GET /peers/{name}/edit", s.requireAuth(s.handlePeerEdit))
	s.mux.Handle("POST /peers/{name}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePeerSave)))
	s.mux.Handle("POST /peers/{name}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePeerDelete)))
	s.mux.Handle("POST /peers/{name}/toggle", s.requireAuth(s.handlePeerToggle))
	// The enable/disable levers act on the running session, not on a model row or
	// a config file, so they are adaptive mode's answer to the model toggle above.
	s.mux.Handle("POST /peers/{name}/enable", s.requireAuth(s.handleAdaptivePeerEnable))
	s.mux.Handle("POST /peers/{name}/disable", s.requireAuth(s.handleAdaptivePeerDisable))
	s.mux.Handle("POST /peers/{name}/reload", s.requireAuth(s.handlePeerReload))
	// A clone copies one block of the operator's own files, so it is adaptive mode's
	// answer to the model's ?from= clone form. The handler refuses a native instance.
	s.mux.Handle("GET /peers/{name}/clone", s.requireAuth(s.handleAdaptivePeerClone))
	s.mux.Handle("POST /peers/{name}/clone", s.requireAuth(s.handleAdaptivePeerCloneSave))
	// The live view used to live under /sessions; keep old links alive.
	s.mux.Handle("GET /sessions/{name}", s.requireAuth(s.handleLegacySessionDetail))

	s.mux.Handle("GET /internal/{kind}", s.requireAuth(s.handleInternalList))
	s.mux.Handle("GET /internal/{kind}/{position}", s.requireAuth(s.handleInternalDetail))
	s.mux.Handle("GET /internal/{kind}/new", s.requireAuth(s.handleInternalEdit))
	s.mux.Handle("POST /internal/{kind}/new", s.requireAuth(s.handleInternalEdit))
	s.mux.Handle("POST /internal/{kind}/new/preview", s.requireAuth(s.handleInternalPreview))
	s.mux.Handle("GET /internal/{kind}/config/{id}", s.requireAuth(s.handleInternalEdit))
	s.mux.Handle("POST /internal/{kind}/config/{id}", s.requireAuth(s.handleInternalEdit))
	s.mux.Handle("POST /internal/{kind}/config/{id}/preview", s.requireAuth(s.handleInternalPreview))

	// Policies
	s.mux.Handle("GET /policies", s.requireAuth(s.handlePoliciesList))
	s.mux.Handle("GET /policies/pipes", s.requireAuth(s.handlePipes))
	s.mux.Handle("GET /policies/pipes/live/{name}", s.requireAuth(s.handlePipeLive))
	s.mux.Handle("GET /policies/pipes/new", s.requireAuth(s.handlePipeConfig))
	s.mux.Handle("POST /policies/pipes/new", s.requireAuth(s.handlePipeConfig))
	s.mux.Handle("POST /policies/pipes/new/preview", s.requireAuth(s.handlePipePreview))
	s.mux.Handle("GET /policies/pipes/config/{id}", s.requireAuth(s.handlePipeConfig))
	s.mux.Handle("POST /policies/pipes/config/{id}", s.requireAuth(s.handlePipeConfig))
	s.mux.Handle("POST /policies/pipes/config/{id}/preview", s.requireAuth(s.handlePipePreview))
	s.mux.Handle("POST /policies/pipes/config/{id}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePipeDelete)))
	s.mux.Handle("GET /policies/new", s.requireAuth(s.handlePolicyNew))
	s.mux.Handle("POST /policies/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePolicySave)))
	s.mux.Handle("POST /policies/new/preview", s.requireAuth(s.handleAdaptiveFilterNewPreview))
	s.mux.Handle("GET /policies/{name}/edit", s.requireAuth(s.handlePolicyEdit))
	s.mux.Handle("POST /policies/{name}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePolicySave)))
	s.mux.Handle("POST /policies/{name}/edit/preview", s.requireAuth(s.adaptivePolicyEditPreview(false)))
	s.mux.Handle("POST /policies/{name}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePolicyDelete)))
	// Functions exist only in the operator's config files, so these answer Adaptive mode alone.
	s.mux.Handle("GET /policies/functions/new", s.requireAuth(s.handleAdaptiveFunctionForm))
	s.mux.Handle("POST /policies/functions/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handleAdaptiveFunctionSave)))
	s.mux.Handle("GET /policies/functions/new/builder", s.requireAuth(s.handleAdaptiveFunctionBuilder))
	s.mux.Handle("POST /policies/functions/new/builder", s.requireAuth(s.guardAdaptiveObjectPost(s.handleAdaptiveFunctionBuilderSave)))
	s.mux.Handle("POST /policies/functions/new/builder/preview", s.requireAuth(s.adaptivePolicyEditPreview(true)))
	s.mux.Handle("GET /policies/functions/{name}/edit", s.requireAuth(s.handleAdaptiveFunctionForm))
	s.mux.Handle("POST /policies/functions/{name}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handleAdaptiveFunctionSave)))
	s.mux.Handle("POST /policies/functions/{name}/edit/preview", s.requireAuth(s.adaptivePolicyEditPreview(true)))
	s.mux.Handle("POST /policies/functions/{name}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handleAdaptiveFunctionDelete)))

	// Library
	s.mux.Handle("GET /library/prefix-sets", s.requireAuth(s.handlePrefixSetsList))
	s.mux.Handle("GET /library/prefix-sets/new", s.requireAuth(s.handlePrefixSetNew))
	s.mux.Handle("POST /library/prefix-sets/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePrefixSetSave)))
	s.mux.Handle("GET /library/prefix-sets/{name}/edit", s.requireAuth(s.handlePrefixSetEdit))
	s.mux.Handle("POST /library/prefix-sets/{name}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePrefixSetSave)))
	s.mux.Handle("POST /library/prefix-sets/{name}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handlePrefixSetDelete)))
	s.mux.Handle("POST /library/prefix-sets/{name}/toggle", s.requireAuth(s.handlePrefixSetToggle))
	s.mux.Handle("GET /library/as-sets", s.requireAuth(s.handleASSetsList))
	s.mux.Handle("GET /library/as-sets/new", s.requireAuth(s.handleASSetNew))
	s.mux.Handle("POST /library/as-sets/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handleASSetSave)))
	s.mux.Handle("GET /library/as-sets/{name}/edit", s.requireAuth(s.handleASSetEdit))
	s.mux.Handle("POST /library/as-sets/{name}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handleASSetSave)))
	s.mux.Handle("POST /library/as-sets/{name}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handleASSetDelete)))
	if s.bgpq4Bin != "" {
		s.mux.Handle("POST /library/as-sets/{name}/refresh", s.requireAuth(s.handleASSetRefresh))
	}
	s.mux.Handle("GET /library/communities", s.requireAuth(s.handleCommunitiesList))
	s.mux.Handle("GET /library/communities/new", s.requireAuth(s.handleCommunityNew))
	s.mux.Handle("POST /library/communities/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handleCommunitySave)))
	s.mux.Handle("GET /library/communities/{name}/edit", s.requireAuth(s.handleCommunityEdit))
	s.mux.Handle("POST /library/communities/{name}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handleCommunitySave)))
	s.mux.Handle("POST /library/communities/{name}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handleCommunityDelete)))
	s.mux.Handle("GET /library/static-routes", s.requireAuth(s.handleStaticRoutesList))
	s.mux.Handle("GET /library/static-routes/new", s.requireAuth(s.handleStaticRouteNew))
	s.mux.Handle("POST /library/static-routes/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handleStaticRouteSave)))
	s.mux.Handle("GET /library/static-routes/{id}/edit", s.requireAuth(s.handleStaticRouteEdit))
	s.mux.Handle("POST /library/static-routes/{id}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handleStaticRouteSave)))
	s.mux.Handle("POST /library/static-routes/{id}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handleStaticRouteDelete)))
	s.mux.Handle("POST /library/static-routes/new/preview", s.requireAuth(s.handleAdaptiveStaticBlockPreview))
	s.mux.Handle("POST /library/static-routes/{id}/edit/preview", s.requireAuth(s.handleAdaptiveStaticBlockPreview))

	// RPKI
	s.mux.Handle("GET /rpki", s.requireAuth(s.handleRPKIPage))
	s.mux.Handle("GET /rpki/new", s.requireAuth(s.handleRPKINew))
	s.mux.Handle("POST /rpki/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handleRPKISave)))
	s.mux.Handle("GET /rpki/seed", s.requireAuth(s.handleRPKISeedPage))
	s.mux.Handle("POST /rpki/seed", s.requireAuth(s.handleRPKISeedSave))
	s.mux.Handle("GET /rpki/{name}/edit", s.requireAuth(s.handleRPKIEdit))
	s.mux.Handle("POST /rpki/{name}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handleRPKISave)))
	s.mux.Handle("POST /rpki/{name}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handleRPKIDelete)))
	s.mux.Handle("POST /rpki/{name}/restart", s.requireAuth(s.handleRPKIRestart))

	// BMP monitoring stations
	s.mux.Handle("GET /bmp", s.requireAuth(s.handleBMPPage))
	s.mux.Handle("GET /bmp/new", s.requireAuth(s.handleBMPNew))
	s.mux.Handle("POST /bmp/new", s.requireAuth(s.guardAdaptiveObjectPost(s.handleBMPSave)))
	s.mux.Handle("GET /bmp/{name}/edit", s.requireAuth(s.handleBMPEdit))
	s.mux.Handle("POST /bmp/{name}/edit", s.requireAuth(s.guardAdaptiveObjectPost(s.handleBMPSave)))
	s.mux.Handle("POST /bmp/{name}/delete", s.requireAuth(s.guardAdaptiveObjectPost(s.handleBMPDelete)))

	s.mux.Handle("GET /changes", s.requireAuth(s.handleChanges))
	// Discarding a draft destroys only the operator's staged changes: no file is
	// written and BIRD is not asked anything. The write guard still applies.
	s.mux.Handle("POST /changes/draft/discard", s.requireAuth(s.handleDiscardConfigDraft))
	// A central Birdy applies on a remote router through these. They are
	// deliberately outside writeGuard: the local --read-only covers this node,
	// and the target answers with its own 403 when it is read-only.
	s.mux.Handle("POST /changes/remote/apply", s.requireAuth(s.handleRemoteApply))
	s.mux.Handle("POST /changes/remote/confirm", s.requireAuth(s.handleRemoteConfirm))
	s.mux.Handle("POST /changes/remote/rollback", s.requireAuth(s.handleRemoteRollback))
	s.mux.Handle("POST /apply", s.requireAuth(s.handleApply))
	s.mux.Handle("POST /apply/confirm", s.requireAuth(s.handleApplyConfirm))
	s.mux.Handle("POST /apply/rollback", s.requireAuth(s.handleApplyRollback))
	s.mux.Handle("POST /apply/adopt", s.requireAuth(s.handleAdopt))
	s.mux.Handle("GET /changes/history", s.requireAuth(s.handleHistory))
	s.mux.Handle("GET /changes/history/{id}", s.requireAuth(s.handleVersion))
	s.mux.Handle("POST /changes/history/{id}/reapply", s.requireAuth(s.handleReapply))

	s.mux.Handle("GET /timeline", s.requireAuth(s.handleTimeline))
	s.mux.Handle("GET /export/sessions", s.requireAuth(s.handleSessionExport))
	s.mux.Handle("GET /export/events", s.requireAuth(s.handleEventExport))
	s.mux.Handle("GET /export/config", s.requireAuth(s.handleConfigExport))
	s.mux.Handle("GET /lg", s.requireAuth(s.handleLookingGlass))
	s.mux.Handle("GET /diagnostics", s.requireAuth(s.handleDiagnostics))
	s.mux.Handle("GET /lookup", s.requireAuth(s.handleLookupPage))
	s.mux.Handle("GET /lookup/peeringdb", s.requireAuth(s.handleLookupPeeringDB))
	s.mux.Handle("GET /lookup/registration", s.requireAuth(s.handleLookupRegistration))
	s.mux.Handle("GET /lookup/irr", s.requireAuth(s.handleLookupIRR))
	s.mux.Handle("GET /settings", s.requireAuth(s.handleSettingsPage))
	s.mux.Handle("GET /instances", s.requireAuth(s.handleInstancesPage))
	s.mux.Handle("GET /instances/{id}", s.requireAuth(s.handleInstanceDetail))
	s.mux.Handle("POST /instances/add", s.requireAuth(s.handleInstanceAdd))
	s.mux.Handle("POST /instances/{id}/metadata", s.requireAuth(s.handleInstanceMetadata))
	s.mux.Handle("POST /instances/{id}/rename", s.requireAuth(s.handleInstanceRename))
	s.mux.Handle("POST /instances/local/rename", s.requireAuth(s.handleLocalInstanceRename))
	s.mux.Handle("POST /instances/{id}/delete", s.requireAuth(s.handleInstanceDelete))
	s.mux.Handle("GET /instances/select", s.requireAuth(s.handleInstanceSelect))
	s.mux.Handle("POST /settings/theme", s.requireAuth(s.handleThemeSave))
	s.mux.Handle("POST /settings/theme/mode", s.requireAuth(s.handleThemeMode))
	s.mux.Handle("POST /settings/identity", s.requireAuth(s.handleSettingsIdentity))
	s.mux.Handle("POST /settings/bogons", s.requireAuth(s.handleSettingsBogons))
	s.mux.Handle("POST /settings/raw", s.requireAuth(s.handleSettingsRaw))
	s.mux.Handle("POST /settings/access", s.requireAuth(s.handleSettingsAccess))
	s.mux.Handle("POST /settings/hosts", s.requireAuth(s.handleSettingsHosts))
	s.mux.Handle("POST /settings/monitoring", s.requireAuth(s.handleSettingsCollection))
	s.mux.Handle("POST /settings/lookups", s.requireAuth(s.handleSettingsLookups))
	s.mux.Handle("POST /settings/instance-token", s.requireAuth(s.handleSettingsInstanceToken))
	s.mux.Handle("POST /settings/instance-token/revoke", s.requireAuth(s.handleSettingsInstanceTokenRevoke))
	s.mux.Handle("POST /settings/instance-token/{id}/revoke", s.requireAuth(s.handleSettingsInstanceTokenRevokeOne))
	s.mux.Handle("GET /updates", s.requireAuth(s.handleUpdatesPage))
	s.mux.Handle("POST /updates/channel", s.requireAuth(s.handleUpdateChannel))

	// Alerts (destinations for session notifications).
	s.mux.Handle("GET /alerts", s.requireAuth(s.handleAlertsList))
	s.mux.Handle("GET /alerts/new", s.requireAuth(s.handleAlertNew))
	s.mux.Handle("POST /alerts/new", s.requireAuth(s.handleAlertSave))
	s.mux.Handle("GET /alerts/{id}/edit", s.requireAuth(s.handleAlertEdit))
	s.mux.Handle("POST /alerts/{id}/edit", s.requireAuth(s.handleAlertSave))
	s.mux.Handle("POST /alerts/{id}/delete", s.requireAuth(s.handleAlertDelete))
	s.mux.Handle("POST /alerts/{id}/test", s.requireAuth(s.handleAlertTest))

	// The logged-in operator's own account: username and password.
	s.mux.Handle("GET /profile", s.requireAuth(s.handleProfilePage))
	s.mux.Handle("POST /profile/identity", s.requireAuth(s.handleProfileIdentity))
	s.mux.Handle("POST /profile/password", s.requireAuth(s.handleProfilePassword))
	s.mux.Handle("POST /logout", s.requireAuth(s.handleLogout))

	// Live preview: render a form's BIRD code without saving. Read-only-safe.
	s.mux.Handle("POST /peers/preview", s.requireAuth(s.handlePeerPreview))
	s.mux.Handle("POST /peers/new/preview", s.requireAuth(s.handleAdaptivePeerPreview))
	s.mux.Handle("POST /peers/{name}/edit/preview", s.requireAuth(s.handleAdaptivePeerPreview))
	s.mux.Handle("POST /policies/preview", s.requireAuth(s.handlePolicyPreview))
	s.mux.Handle("POST /library/prefix-sets/preview", s.requireAuth(s.handlePrefixSetPreview))
	s.mux.Handle("POST /library/as-sets/preview", s.requireAuth(s.handleASSetPreview))
	s.mux.Handle("POST /library/static-routes/preview", s.requireAuth(s.handleStaticRoutePreview))

	// Authenticated JSON API
	s.mux.Handle("GET /api/dashboard", s.requireDashboardAuth(s.apiDashboard))
	s.mux.Handle("GET /confirm", s.requireAuth(s.handleConfirm))
	s.mux.Handle("GET /api/me", s.requireAuth(s.apiMe))
	s.mux.Handle("GET /api/instances", s.requireAuth(s.apiInstances))
	s.mux.Handle("POST /api/instances/refresh", s.requireAuth(s.apiInstancesRefresh))
	s.mux.Handle("POST /api/instances/test", s.requireAuth(s.apiInstanceTest))
	s.mux.Handle("GET /api/instances/activity", s.requireAuth(s.apiInstanceActivity))
	// The live detail, history and route pages of one session are the only session reads
	// an instance token reaches, so a central Birdy can show them for this one.
	s.mux.Handle("GET /api/peers/{name}", s.requireDashboardAuth(s.apiPeerDetail))
	s.mux.Handle("GET /api/peers/{name}/history", s.requireDashboardAuth(s.apiPeerHistory))
	s.mux.Handle("GET /api/peers/{name}/routes", s.requireDashboardAuth(s.apiPeerRoutes))
	s.mux.Handle("GET /api/events", s.requireDashboardAuth(s.apiEvents))
	// Model reads for a central Birdy: token reads that touch SQLite, never BIRD,
	// and one handler so the collection table stays the only inventory.
	s.mux.Handle("GET /api/model/policies", s.requireDashboardAuth(s.handleModelAPI))
	s.mux.Handle("GET /api/model/prefix-sets", s.requireDashboardAuth(s.handleModelAPI))
	s.mux.Handle("GET /api/model/as-sets", s.requireDashboardAuth(s.handleModelAPI))
	s.mux.Handle("GET /api/model/communities", s.requireDashboardAuth(s.handleModelAPI))
	s.mux.Handle("GET /api/model/static-routes", s.requireDashboardAuth(s.handleModelAPI))
	s.mux.Handle("GET /api/model/peer-templates", s.requireDashboardAuth(s.handleModelAPI))
	s.mux.Handle("GET /api/model/peers/{name}", s.requireDashboardAuth(s.apiModelPeer))
	s.mux.Handle("PUT /api/model/peers/{name}", s.requireDashboardAuth(s.apiModelPeerSave))
	// Read-only views of the config files an adaptive target edits; the native
	// /api/model collections keep their own store-backed contract.
	s.mux.Handle("GET /api/adaptive/model/{collection}", s.requireDashboardAuth(s.handleAdaptiveModelAPI))
	s.mux.Handle("GET /api/lg", s.requireDashboardAuth(s.apiLookingGlass))
	s.mux.Handle("GET /api/rpki", s.requireDashboardAuth(s.apiRPKI))
	s.mux.Handle("GET /api/bmp", s.requireDashboardAuth(s.apiBMP))
	// The apply side a central Birdy may observe: the candidate's state, never its
	// text.
	s.mux.Handle("GET /api/changes", s.requireDashboardAuth(s.apiChanges))
	s.mux.Handle("GET /api/changes/history", s.requireDashboardAuth(s.apiHistory))
	// The remote apply contract a central Birdy reads and writes through. The
	// target's own --read-only refuses the commands with a 403; the token only
	// authenticates the central, it is not a write grant.
	s.mux.Handle("GET /api/capabilities", s.requireDashboardAuth(s.apiCapabilities))
	s.mux.Handle("GET /api/changes/preview", s.requireDashboardAuth(s.apiChangesPreview))
	s.mux.Handle("POST /api/apply", s.requireDashboardAuth(s.apiApply))
	s.mux.Handle("POST /api/apply/confirm", s.requireDashboardAuth(s.apiApplyConfirm))
	s.mux.Handle("POST /api/apply/rollback", s.requireDashboardAuth(s.apiApplyRollback))
	s.mux.Handle("GET /api/snapshot/download", s.requireAuth(s.apiSnapshotDownload))
	s.mux.Handle("GET /api/backup/download", s.requireAuth(s.handleBackupDownload))
	s.mux.Handle("POST /api/snapshot/restore", s.requireAuth(s.apiSnapshotRestore))
	s.mux.Handle("GET /api/alerts/summary", s.requireAuth(s.apiAlertsSummary))
	s.mux.Handle("GET /api/changes/status", s.requireAuth(s.apiChangeStatus))
}
