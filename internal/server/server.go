// Package server wires the HTTP server: native /api/v1, wire-compat
// surfaces, /metrics, /healthz/readyz/livez, and (when built with the
// embed tag) the React app. Routing uses go-chi/chi/v5 with a standard
// middleware chain (request-ID, structured access log, panic recovery,
// gzip, ETag for system status, CORS).
package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/go-chi/httprate"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/ebenderooock/loom/internal/alttitles"
	"github.com/ebenderooock/loom/internal/analytics"
	"github.com/ebenderooock/loom/internal/anime"
	"github.com/ebenderooock/loom/internal/apikeys"
	"github.com/ebenderooock/loom/internal/appconfig"
	"github.com/ebenderooock/loom/internal/appearance"
	"github.com/ebenderooock/loom/internal/auditlog"
	"github.com/ebenderooock/loom/internal/auth"
	"github.com/ebenderooock/loom/internal/autosearch"
	"github.com/ebenderooock/loom/internal/buildinfo"
	"github.com/ebenderooock/loom/internal/cleanup"
	"github.com/ebenderooock/loom/internal/commands"
	"github.com/ebenderooock/loom/internal/compat/prowlarrv1"
	"github.com/ebenderooock/loom/internal/compat/radarrv3"
	"github.com/ebenderooock/loom/internal/compat/sonarrv3"
	"github.com/ebenderooock/loom/internal/compat/syncprofiles"
	"github.com/ebenderooock/loom/internal/connect"
	"github.com/ebenderooock/loom/internal/customformats"
	"github.com/ebenderooock/loom/internal/downloads"
	"github.com/ebenderooock/loom/internal/episodeorder"
	"github.com/ebenderooock/loom/internal/featureflags"
	"github.com/ebenderooock/loom/internal/healthmonitor"
	"github.com/ebenderooock/loom/internal/importlists"
	"github.com/ebenderooock/loom/internal/imports"
	"github.com/ebenderooock/loom/internal/indexers"
	"github.com/ebenderooock/loom/internal/indexers/newznabserver"
	"github.com/ebenderooock/loom/internal/kernel/config"
	"github.com/ebenderooock/loom/internal/kernel/eventbus"
	"github.com/ebenderooock/loom/internal/kernel/telemetry"
	"github.com/ebenderooock/loom/internal/languages"
	"github.com/ebenderooock/loom/internal/libraries"
	"github.com/ebenderooock/loom/internal/mediainfo"
	"github.com/ebenderooock/loom/internal/movies"
	"github.com/ebenderooock/loom/internal/music"
	"github.com/ebenderooock/loom/internal/musicsearch"
	"github.com/ebenderooock/loom/internal/notifications"
	"github.com/ebenderooock/loom/internal/organizer"
	"github.com/ebenderooock/loom/internal/packs"
	"github.com/ebenderooock/loom/internal/plugins"
	"github.com/ebenderooock/loom/internal/qualityprofiles"
	"github.com/ebenderooock/loom/internal/requests"
	"github.com/ebenderooock/loom/internal/rss"
	"github.com/ebenderooock/loom/internal/safety"
	"github.com/ebenderooock/loom/internal/scanner"
	"github.com/ebenderooock/loom/internal/scheduler"
	"github.com/ebenderooock/loom/internal/searchdebug"
	"github.com/ebenderooock/loom/internal/series"
	"github.com/ebenderooock/loom/internal/storage"
	"github.com/ebenderooock/loom/internal/systemlogs"
	"github.com/ebenderooock/loom/internal/titlefiles"
	"github.com/ebenderooock/loom/internal/updater"
	"github.com/ebenderooock/loom/internal/updates"
	"github.com/ebenderooock/loom/internal/validation"
	"github.com/ebenderooock/loom/internal/workflows"
)

// Server holds wired dependencies for the HTTP listener.
type Server struct {
	updateSvc              *updates.Service
	cfg                    *config.Config
	appCfg                 *appconfig.Config
	logger                 *slog.Logger
	httpSrv                *http.Server
	tel                    *telemetry.Telemetry
	db                     storage.DB
	bus                    eventbus.Bus
	authSvc                *auth.Service
	indexerSvc             *indexers.Service
	downloadSvc            *downloads.Service
	blocklistStore         *downloads.BlocklistStore
	moviesSvc              movies.Service
	rssSvc                 *rss.SourcesService
	scannerSvc             *scanner.Scanner
	seriesScannerSvc       *scanner.SeriesScanner
	musicScannerSvc        *scanner.MusicScanner
	musicSearch            *musicsearch.Engine
	organizerSvc           *organizer.Organizer
	seriesSvc              series.Service
	musicSvc               music.Service
	musicMetadataSrc       *music.MetadataSourceService
	musicArtworkCfg        *music.ArtworkSettingsService
	playlistImport         http.Handler
	playlistImportShutdown interface {
		Shutdown(context.Context) error
	}
	notifSvc          notifications.Service
	connectSvc        connect.Service
	analyticsSvc      *analytics.Service
	pluginStore       *plugins.Store
	pluginTester      plugins.Tester
	reviewStore       *safety.ReviewStore
	cleanupSvc        *cleanup.Service
	requestsSvc       *requests.Service
	botsRouter        http.Handler
	importPipeline    *imports.ImportPipeline
	langStore         *languages.Store
	customFormatStore *customformats.Store
	rollingSearch     *scheduler.RollingSearcher
	aggSvc            *newznabserver.Server
	altTitleStore     *alttitles.Store
	animeStore        *anime.Store
	validator         *validation.Validator
	indexerRuleStore  *indexers.RuleStore
	importListStore   *importlists.Store
	importListSync    *importlists.SyncManager
	mediaInfoStore    *mediainfo.Store
	packsStore        *packs.Store
	episodeOrderStore *episodeorder.Store
	libStore          *libraries.Store
	libScanner        *libraries.Scanner
	apiKeyStore       *apikeys.Store
	cmdQueue          *commands.Queue
	qpStore           *qualityprofiles.Store
	calendarHandler   http.Handler
	compatRadarr      *radarrv3.Handler
	compatSonarr      *sonarrv3.Handler
	compatProwlarr    *prowlarrv1.Handler
	healthMonitor     *healthmonitor.Monitor
	auditLog          *auditlog.Logger
	autoSearchEngine  *autosearch.Engine
	searchDebugStore  *searchdebug.Store
	searchDebugHub    *searchdebug.Hub
	featureFlags      *featureflags.Service
	systemLogsDeps    *systemlogs.HandlerDeps
	wfEngine          *workflows.Engine
	orchestrator      *workflows.Orchestrator
	periodicScanner   *scheduler.PeriodicScanner
	syncProfileStore  *syncprofiles.Store
	discoverRouter    http.Handler
	collectionsRouter http.Handler
	httpMetrics       *telemetry.HTTPMetrics
	ready             atomic.Bool
}

// Wiring defines all dependencies that can be mounted on Server.
// Required fields are validated in New; optional fields can be nil.
type Wiring struct {
	AppConfig              *appconfig.Config
	Logger                 *slog.Logger
	Telemetry              *telemetry.Telemetry
	DB                     storage.DB
	Bus                    eventbus.Bus
	AuthService            *auth.Service
	IndexerService         *indexers.Service
	DownloadService        *downloads.Service
	BlocklistStore         *downloads.BlocklistStore
	MoviesService          movies.Service
	RSSService             *rss.SourcesService
	ScannerService         *scanner.Scanner
	SeriesScanner          *scanner.SeriesScanner
	MusicScanner           *scanner.MusicScanner
	MusicSearch            *musicsearch.Engine
	OrganizerService       *organizer.Organizer
	SeriesService          series.Service
	MusicService           music.Service
	MusicMetadataSrc       *music.MetadataSourceService  // admin-only MusicBrainz endpoint settings
	MusicArtworkCfg        *music.ArtworkSettingsService // admin-only fanart.tv / TheAudioDB keys
	PlaylistImport         http.Handler                  // admin-only Spotify playlist import API
	PlaylistImportShutdown interface {
		Shutdown(context.Context) error
	}
	NotificationSvc   notifications.Service
	ConnectService    connect.Service
	AnalyticsService  *analytics.Service
	PluginStore       *plugins.Store
	PluginTester      plugins.Tester
	ReviewStore       *safety.ReviewStore
	CleanupService    *cleanup.Service
	RequestsService   *requests.Service
	BotsRouter        http.Handler
	ImportPipeline    *imports.ImportPipeline
	LanguageStore     *languages.Store
	CustomFormatStore *customformats.Store
	RollingSearcher   *scheduler.RollingSearcher
	Aggregator        *newznabserver.Server
	AltTitleStore     *alttitles.Store
	AnimeStore        *anime.Store
	Validator         *validation.Validator
	IndexerRuleStore  *indexers.RuleStore
	ImportListStore   *importlists.Store
	ImportListSync    *importlists.SyncManager
	MediaInfoStore    *mediainfo.Store
	PacksStore        *packs.Store
	EpisodeOrderStore *episodeorder.Store
	LibraryStore      *libraries.Store
	LibraryScanner    *libraries.Scanner
	APIKeyStore       *apikeys.Store
	CommandQueue      *commands.Queue
	QualityProfile    *qualityprofiles.Store
	CalendarHandler   http.Handler
	CompatRadarr      *radarrv3.Handler
	CompatSonarr      *sonarrv3.Handler
	CompatProwlarr    *prowlarrv1.Handler
	HealthMonitor     *healthmonitor.Monitor
	AuditLog          *auditlog.Logger
	AutoSearchEngine  *autosearch.Engine
	SearchDebugStore  *searchdebug.Store
	SearchDebugHub    *searchdebug.Hub
	FeatureFlags      *featureflags.Service
	SystemLogsDeps    *systemlogs.HandlerDeps
	WorkflowEngine    *workflows.Engine
	Orchestrator      *workflows.Orchestrator
	PeriodicScanner   *scheduler.PeriodicScanner
	SyncProfileStore  *syncprofiles.Store
	DiscoverRouter    http.Handler
	CollectionsRouter http.Handler
	HTTPMetrics       *telemetry.HTTPMetrics
}

// New constructs a Server but does not start listening. The caller must
// have already constructed *telemetry.Telemetry (typically via telemetry.Init
// in serve.go) and an open storage.DB (with migrations applied). The server
// takes ownership of DB and closes it on Shutdown.
//
// Required wiring fields:
//   - AppConfig
//   - Logger
//   - Telemetry
//   - DB
//
// Optional services can be nil to disable their API surfaces.
func New(cfg *config.Config, wiring Wiring) (*Server, error) {
	if cfg == nil {
		return nil, errors.New("server: cfg must not be nil")
	}
	if wiring.Telemetry == nil {
		return nil, errors.New("server: telemetry must not be nil")
	}
	if wiring.DB == nil {
		return nil, errors.New("server: db must not be nil")
	}
	if wiring.AppConfig == nil {
		return nil, errors.New("server: appCfg must not be nil")
	}
	if wiring.Logger == nil {
		return nil, errors.New("server: logger must not be nil")
	}

	if wiring.Bus == nil {
		wiring.Bus = eventbus.NewInProc()
	}
	if wiring.ReviewStore == nil {
		wiring.ReviewStore = safety.NewReviewStore(wiring.DB.DB())
	}
	if wiring.SearchDebugStore == nil {
		wiring.SearchDebugStore = searchdebug.NewStore(wiring.DB.DB())
	}
	if wiring.SearchDebugHub == nil {
		wiring.SearchDebugHub = searchdebug.NewHub()
	}
	if wiring.FeatureFlags == nil {
		wiring.FeatureFlags = featureflags.NewService(featureflags.NewStore(wiring.DB.DB()), wiring.Logger)
	}
	if wiring.HTTPMetrics == nil {
		wiring.HTTPMetrics = telemetry.NewHTTPMetrics(wiring.Telemetry.Registry())
	}

	updateSvc := updates.NewService(wiring.DB, buildinfo.Version, buildinfo.Commit)
	updateSvc.ConfigureInstallation(func() (bool, string) { return updater.Capability(nativeBinding(cfg)) })
	ackCtx, cancelAck := context.WithTimeout(context.Background(), 10*time.Second)
	err := updateSvc.InitializePostgresAcknowledgement(ackCtx)
	cancelAck()
	if err != nil {
		return nil, fmt.Errorf("server: initialize PostgreSQL update acknowledgement: %w", err)
	}
	if wiring.NotificationSvc != nil {
		updateSvc.ConfigureAlerts(updates.NewAlerts(wiring.DB, wiring.Bus))
	}
	s := &Server{
		updateSvc:              updateSvc,
		cfg:                    cfg,
		appCfg:                 wiring.AppConfig,
		logger:                 wiring.Logger,
		tel:                    wiring.Telemetry,
		db:                     wiring.DB,
		bus:                    wiring.Bus,
		authSvc:                wiring.AuthService,
		indexerSvc:             wiring.IndexerService,
		downloadSvc:            wiring.DownloadService,
		blocklistStore:         wiring.BlocklistStore,
		moviesSvc:              wiring.MoviesService,
		rssSvc:                 wiring.RSSService,
		scannerSvc:             wiring.ScannerService,
		seriesScannerSvc:       wiring.SeriesScanner,
		musicScannerSvc:        wiring.MusicScanner,
		musicSearch:            wiring.MusicSearch,
		organizerSvc:           wiring.OrganizerService,
		seriesSvc:              wiring.SeriesService,
		musicSvc:               wiring.MusicService,
		musicMetadataSrc:       wiring.MusicMetadataSrc,
		musicArtworkCfg:        wiring.MusicArtworkCfg,
		playlistImport:         wiring.PlaylistImport,
		playlistImportShutdown: wiring.PlaylistImportShutdown,
		notifSvc:               wiring.NotificationSvc,
		connectSvc:             wiring.ConnectService,
		analyticsSvc:           wiring.AnalyticsService,
		pluginStore:            wiring.PluginStore,
		pluginTester:           wiring.PluginTester,
		reviewStore:            wiring.ReviewStore,
		cleanupSvc:             wiring.CleanupService,
		requestsSvc:            wiring.RequestsService,
		botsRouter:             wiring.BotsRouter,
		importPipeline:         wiring.ImportPipeline,
		langStore:              wiring.LanguageStore,
		customFormatStore:      wiring.CustomFormatStore,
		rollingSearch:          wiring.RollingSearcher,
		aggSvc:                 wiring.Aggregator,
		altTitleStore:          wiring.AltTitleStore,
		animeStore:             wiring.AnimeStore,
		validator:              wiring.Validator,
		indexerRuleStore:       wiring.IndexerRuleStore,
		importListStore:        wiring.ImportListStore,
		importListSync:         wiring.ImportListSync,
		mediaInfoStore:         wiring.MediaInfoStore,
		packsStore:             wiring.PacksStore,
		episodeOrderStore:      wiring.EpisodeOrderStore,
		libStore:               wiring.LibraryStore,
		libScanner:             wiring.LibraryScanner,
		apiKeyStore:            wiring.APIKeyStore,
		cmdQueue:               wiring.CommandQueue,
		qpStore:                wiring.QualityProfile,
		calendarHandler:        wiring.CalendarHandler,
		compatRadarr:           wiring.CompatRadarr,
		compatSonarr:           wiring.CompatSonarr,
		compatProwlarr:         wiring.CompatProwlarr,
		healthMonitor:          wiring.HealthMonitor,
		auditLog:               wiring.AuditLog,
		autoSearchEngine:       wiring.AutoSearchEngine,
		searchDebugStore:       wiring.SearchDebugStore,
		searchDebugHub:         wiring.SearchDebugHub,
		featureFlags:           wiring.FeatureFlags,
		systemLogsDeps:         wiring.SystemLogsDeps,
		wfEngine:               wiring.WorkflowEngine,
		orchestrator:           wiring.Orchestrator,
		periodicScanner:        wiring.PeriodicScanner,
		syncProfileStore:       wiring.SyncProfileStore,
		discoverRouter:         wiring.DiscoverRouter,
		collectionsRouter:      wiring.CollectionsRouter,
		httpMetrics:            wiring.HTTPMetrics,
	}

	telemetry.InitAppMetrics(wiring.Telemetry.Registry())

	mux := s.newMux()

	s.httpSrv = &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           mux,
		ReadHeaderTimeout: time.Duration(cfg.HTTP.ReadTimeout) * time.Second,
		WriteTimeout:      time.Duration(cfg.HTTP.WriteTimeout) * time.Second,
		ErrorLog:          slog.NewLogLogger(wiring.Logger.Handler(), slog.LevelError),
	}
	return s, nil
}

// SetDownloads installs the download-client service and rebuilds the
// HTTP handler so the new routes are reachable. Must be called before
// Start.
func (s *Server) SetDownloads(svc *downloads.Service) {
	s.downloadSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetBlocklistStore installs the blocklist store. Must be called before
// Start so the blocklist API routes are mounted.
func (s *Server) SetBlocklistStore(store *downloads.BlocklistStore) {
	s.blocklistStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetMovies installs the movies service and rebuilds the HTTP handler
// so the new routes are reachable. Must be called before Start.
func (s *Server) SetMovies(svc movies.Service) {
	s.moviesSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetScanner installs the scanner and rebuilds the HTTP handler.
func (s *Server) SetScanner(sc *scanner.Scanner) {
	s.scannerSvc = sc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetSeriesScanner installs the series scanner and rebuilds the HTTP handler.
func (s *Server) SetSeriesScanner(ss *scanner.SeriesScanner) {
	s.seriesScannerSvc = ss
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetOrganizer installs the file organizer and rebuilds the HTTP handler.
func (s *Server) SetOrganizer(org *organizer.Organizer) {
	s.organizerSvc = org
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetRSS installs the RSS sources service and rebuilds the HTTP handler
// so the new routes are reachable. Must be called before Start.
func (s *Server) SetRSS(svc *rss.SourcesService) {
	s.rssSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetSeries installs the TV series service and rebuilds the HTTP handler.
func (s *Server) SetSeries(svc series.Service) {
	s.seriesSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetMusic installs the music service and rebuilds the HTTP handler.
func (s *Server) SetMusic(svc music.Service) {
	s.musicSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetMusicScanner installs the music scanner and rebuilds the HTTP handler.
func (s *Server) SetMusicScanner(ms *scanner.MusicScanner) {
	s.musicScannerSvc = ms
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetMusicSearch installs the music acquisition engine and rebuilds the HTTP
// handler. It powers POST /api/v1/albums/{id}/search.
func (s *Server) SetMusicSearch(engine *musicsearch.Engine) {
	s.musicSearch = engine
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetNotifications installs the notification service and rebuilds the HTTP handler.
func (s *Server) SetNotifications(svc notifications.Service) {
	s.notifSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetConnect installs the connect service and rebuilds the HTTP handler.
func (s *Server) SetConnect(svc connect.Service) {
	s.connectSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetAnalytics installs the media-analytics service and rebuilds the handler.
func (s *Server) SetAnalytics(svc *analytics.Service) {
	s.analyticsSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetPlugins installs the plugins store + runner (tester) and rebuilds the handler.
func (s *Server) SetPlugins(store *plugins.Store, tester plugins.Tester) {
	s.pluginStore = store
	s.pluginTester = tester
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetCalendar installs the calendar handler and rebuilds the HTTP handler.
func (s *Server) SetCalendar(h http.Handler) {
	s.calendarHandler = h
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetRollingSearch installs the rolling-search scheduler and rebuilds the HTTP handler.
func (s *Server) SetRollingSearch(rs *scheduler.RollingSearcher) {
	s.rollingSearch = rs
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetPeriodicScanner installs the periodic library scanner.
func (s *Server) SetPeriodicScanner(ps *scheduler.PeriodicScanner) {
	s.periodicScanner = ps
}

// SetImportPipeline installs the import pipeline and rebuilds the HTTP handler.
func (s *Server) SetImportPipeline(p *imports.ImportPipeline) {
	s.importPipeline = p
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetCleanup installs the downloads-cleanup service and rebuilds the HTTP
// handler so the /api/v1/cleanup routes are reachable.
func (s *Server) SetCleanup(svc *cleanup.Service) {
	s.cleanupSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetRequests installs the media-requests service and rebuilds the HTTP
// handler so the /api/v1/requests routes are reachable.
func (s *Server) SetRequests(svc *requests.Service) {
	s.requestsSvc = svc
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetBots installs the request-bot HTTP router and rebuilds the HTTP handler so
// the /api/v1/bots routes are reachable. The router is built by the caller so
// the server package need not know the bot service's dependencies.
func (s *Server) SetBots(router http.Handler) {
	s.botsRouter = router
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetLanguages installs the language-profile store and rebuilds the HTTP handler.
func (s *Server) SetLanguages(store *languages.Store) {
	s.langStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetCustomFormats installs the custom formats store and rebuilds the HTTP handler.
func (s *Server) SetCustomFormats(store *customformats.Store) {
	s.customFormatStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetAltTitles installs the alt-title store and rebuilds the HTTP handler.
func (s *Server) SetAltTitles(store *alttitles.Store) {
	s.altTitleStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetAnime installs the anime store and rebuilds the HTTP handler.
func (s *Server) SetAnime(store *anime.Store) {
	s.animeStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetImportLists installs the import list store and sync manager and
// rebuilds the HTTP handler. Must be called before Start.
func (s *Server) SetImportLists(store *importlists.Store, syncMgr *importlists.SyncManager) {
	s.importListStore = store
	s.importListSync = syncMgr
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetMediaInfo installs the media-info store and rebuilds the HTTP handler.
func (s *Server) SetMediaInfo(store *mediainfo.Store) {
	s.mediaInfoStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetPacks installs the packs store and rebuilds the HTTP handler.
func (s *Server) SetPacks(store *packs.Store) {
	s.packsStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetEpisodeOrder installs the episode-order store and rebuilds the HTTP handler.
func (s *Server) SetEpisodeOrder(store *episodeorder.Store) {
	s.episodeOrderStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetValidator installs the file validator and rebuilds the HTTP handler.
func (s *Server) SetValidator(v *validation.Validator) {
	s.validator = v
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetIndexerRuleStore installs the indexer rule store and rebuilds the HTTP handler.
func (s *Server) SetIndexerRuleStore(store *indexers.RuleStore) {
	s.indexerRuleStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetLibraries installs the libraries store and scanner, then rebuilds the HTTP handler.
func (s *Server) SetLibraries(store *libraries.Store, scanner *libraries.Scanner) {
	s.libStore = store
	s.libScanner = scanner
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetAPIKeys installs the API key store and rebuilds the HTTP handler.
func (s *Server) SetAPIKeys(store *apikeys.Store) {
	s.apiKeyStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetCommands installs the command queue and rebuilds the HTTP handler.
func (s *Server) SetCommands(q *commands.Queue) {
	s.cmdQueue = q
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetQualityProfiles installs the quality profiles store and rebuilds the HTTP handler.
func (s *Server) SetQualityProfiles(store *qualityprofiles.Store) {
	s.qpStore = store
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetCompatRadarr installs the Radarr v3 API compatibility shim.
func (s *Server) SetCompatRadarr(h *radarrv3.Handler) {
	s.compatRadarr = h
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetCompatSonarr installs the Sonarr v3 API compatibility shim.
func (s *Server) SetCompatSonarr(h *sonarrv3.Handler) {
	s.compatSonarr = h
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetCompatProwlarr installs the Prowlarr v1 API compatibility shim.
func (s *Server) SetCompatProwlarr(h *prowlarrv1.Handler) {
	s.compatProwlarr = h
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetHealthMonitor installs the health monitor and rebuilds the HTTP
// handler so the /api/v1/system/health routes are reachable.
func (s *Server) SetHealthMonitor(m *healthmonitor.Monitor) {
	s.healthMonitor = m
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetAuditLog installs the audit log and rebuilds the HTTP handler so
// the /api/v1/system/audit-log route is reachable.
func (s *Server) SetAuditLog(al *auditlog.Logger) {
	s.auditLog = al
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetAutoSearchEngine installs the autosearch engine and rebuilds the HTTP
// handler so the /api/v1/autosearch route is reachable.
func (s *Server) SetAutoSearchEngine(e *autosearch.Engine) {
	s.autoSearchEngine = e
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SearchDebugStore returns the search debug log store for wiring into the
// autosearch engine.
func (s *Server) SearchDebugStore() *searchdebug.Store {
	return s.searchDebugStore
}

// SearchDebugHub returns the SSE broadcast hub for search queue updates.
func (s *Server) SearchDebugHub() *searchdebug.Hub {
	return s.searchDebugHub
}

// Features returns the feature flag service for wiring into other components.
func (s *Server) Features() *featureflags.Service {
	return s.featureFlags
}

// SetWorkflowEngine sets the workflow engine for tracking download→media linkage.
func (s *Server) SetWorkflowEngine(wf *workflows.Engine) {
	s.wfEngine = wf
}

// SetOrchestrator installs the workflow orchestrator.
func (s *Server) SetOrchestrator(o *workflows.Orchestrator) {
	s.orchestrator = o
}

// Orchestrator returns the workflow orchestrator (may be nil if not wired yet).
func (s *Server) Orchestrator() *workflows.Orchestrator {
	return s.orchestrator
}

// SetSyncProfileStore installs the sync profile store and rebuilds the
// HTTP handler so the /api/v1/sync-profiles routes are reachable.
func (s *Server) SetSyncProfileStore(st *syncprofiles.Store) {
	s.syncProfileStore = st
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetDiscoverRouter attaches the person-discovery router and rebuilds the
// HTTP handler so the /api/v1/discover routes are reachable.
func (s *Server) SetDiscoverRouter(h http.Handler) {
	s.discoverRouter = h
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// SetSystemLogs wires the system log viewer endpoints.
func (s *Server) SetSystemLogs(deps *systemlogs.HandlerDeps) {
	s.systemLogsDeps = deps
	if s.httpSrv != nil {
		s.httpSrv.Handler = s.newMux()
	}
}

// Bus returns the server's event bus for wiring pipelines.
func (s *Server) Bus() eventbus.Bus {
	return s.bus
}

// ReviewStore returns the safety review store.
func (s *Server) ReviewStore() *safety.ReviewStore {
	return s.reviewStore
}

func (s *Server) newMux() http.Handler {
	r := chi.NewRouter()

	// HTTP metrics middleware — registered early so it captures all requests.
	r.Use(s.httpMetrics.Handler)

	r.Use(middleware.RequestID)
	r.Use(auth.PairingPeer)
	r.Use(middleware.RealIP)
	r.Use(s.accessLog)
	r.Use(s.recoverer)
	r.Use(middleware.Compress(5))

	if origins := s.cfg.CORS.AllowedOrigins; len(origins) > 0 {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   origins,
			AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-Api-Key", "X-Request-Id", "X-Confirm-Delete"},
			ExposedHeaders:   []string{"X-Request-Id"},
			AllowCredentials: true,
			MaxAge:           300,
		}))
	}

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	// Backward-compatible API health alias used by some deploy probes.
	r.Get("/api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/livez", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "alive"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !s.ready.Load() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "starting"})
			return
		}
		if err := s.db.Ping(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db unreachable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})

	r.Handle("/metrics", s.tel.Handler())
	r.Get(updater.RuntimePath, updater.RuntimeHandler(nativeBinding(s.cfg), s.updateSvc.NativeSettings, func(ctx context.Context) error {
		if !s.ready.Load() {
			return errors.New("starting")
		}
		return s.db.Ping(ctx)
	}))

	if s.authSvc != nil {
		s.authSvc.Mount(r)
	}

	// All application routes require auth (except the auth endpoints mounted above).
	// Public health/metrics routes are exceptions.
	r.Group(func(r chi.Router) {
		// Apply auth to all routes in this group (RequireAuth is a no-op when auth is disabled)
		if s.authSvc != nil {
			r.Use(s.authSvc.RequireAuth)
		}

		// Per-IP rate limiting for the authenticated API surface.
		if s.cfg.RateLimit.Enabled {
			rpm := s.cfg.RateLimit.RequestsPerMinute
			if rpm <= 0 {
				rpm = 300
			}
			r.Use(httprate.LimitByIP(rpm, time.Minute))
		}

		// Indexer routes
		if s.indexerSvc != nil {
			s.indexerSvc.Mount(r)
		}

		// Download-client routes
		if s.downloadSvc != nil {
			s.downloadSvc.Mount(r)
		}

		// Blocklist routes
		if s.blocklistStore != nil {
			downloads.MountBlocklist(r, s.blocklistStore)
		}

		// RSS sources routes
		if s.rssSvc != nil {
			s.rssSvc.Mount(r)
		}

		warningClient := newWarningClient(os.Getenv("LOOM_DOESTHEDOGDIE_API_KEY"))
		r.Get("/api/v1/content-warnings/{mediaType}/{id}", s.contentWarnings(warningClient))
		r.With(s.contentWarningsAdmin).Get("/api/v1/content-warning-settings", s.getContentWarningSettings(warningClient.key))
		r.With(s.contentWarningsAdmin).Put("/api/v1/content-warning-settings", s.updateContentWarningSettings(warningClient.key))

		if s.libStore != nil {
			adminMW := func(next http.Handler) http.Handler { return next }
			if s.authSvc != nil {
				adminMW = s.authSvc.RequireRole("admin")
			}
			var reconcile func(context.Context) error
			if s.requestsSvc != nil {
				reconcile = s.requestsSvc.ReconcileAvailability
			}
			r.Mount("/api/v1/media-files", titlefiles.Router(
				titlefiles.New(s.db.DB(), s.libStore, s.appCfg, s.auditLog, reconcile), adminMW))
		}

		// Movies routes
		if s.moviesSvc != nil {
			var grabChk movies.GrabChecker
			if s.wfEngine != nil {
				grabChk = s.wfEngine.Store()
			}
			movieOpts := []movies.RouterOption{
				movies.WithUnmonitorChecker(s.libStore),
			}
			if s.libStore != nil && s.libScanner != nil {
				movieOpts = append(movieOpts, movies.WithLibraryRescan(s.libStore, s.libScanner))
			}
			moviesRouter := movies.RouterWithSearch(
				s.moviesSvc,
				s.indexerSvc,
				grabChk,
				movieOpts...,
			)
			if s.scannerSvc != nil {
				scanner.RegisterRoutes(moviesRouter, s.scannerSvc, s.libStore)
			}
			if s.organizerSvc != nil {
				organizer.RegisterRoutes(moviesRouter, s.organizerSvc)
			}
			s.registerTitleActions(moviesRouter, "movie")
			r.Mount("/api/v1/movies", moviesRouter)
		}

		// Series (TV Shows) routes
		if s.seriesSvc != nil {
			var seriesGrabChk series.GrabChecker
			if s.wfEngine != nil {
				seriesGrabChk = s.wfEngine.Store()
			}
			seriesOpts := []series.SeriesRouterOption{
				series.WithUnmonitorChecker(s.libStore),
			}
			if s.libStore != nil && s.libScanner != nil {
				seriesOpts = append(seriesOpts, series.WithLibraryRescan(s.libStore, s.libScanner))
			}
			seriesRouter := series.RouterWithSearch(
				s.seriesSvc,
				s.indexerSvc,
				seriesGrabChk,
				seriesOpts...,
			)
			if s.seriesScannerSvc != nil {
				scanner.RegisterSeriesRoutes(seriesRouter, s.seriesScannerSvc, s.libStore)
			}
			s.registerTitleActions(seriesRouter, "series")
			r.Mount("/api/v1/series", seriesRouter)
		}

		// Music (Artists/Albums/Tracks) routes — gated behind the "music"
		// feature flag (off by default while the capability is in development).
		// The flag is checked per request so toggling it takes effect without
		// a restart.
		if s.musicSvc != nil && s.featureFlags != nil {
			musicEnabled := requireFeature(s.featureFlags.EnabledFunc(featureflags.KeyMusic))
			artistOpts := []music.ArtistRouterOption{}
			if s.libStore != nil && s.libScanner != nil {
				artistOpts = append(artistOpts, music.WithLibraryRescan(s.libStore, s.libScanner))
			}
			artistsRouter := music.ArtistRouter(s.musicSvc, artistOpts...)
			if s.musicScannerSvc != nil {
				scanner.RegisterMusicRoutes(artistsRouter, s.musicScannerSvc, s.libStore)
			}
			r.With(musicEnabled).Mount("/api/v1/artists", artistsRouter)
			albumsRouter := music.AlbumRouter(s.musicSvc)
			if s.musicSearch != nil {
				musicsearch.RegisterRoutes(albumsRouter, s.musicSearch)
			}
			r.With(musicEnabled).Mount("/api/v1/albums", albumsRouter)
			profileRouter := music.ProfileRouter(s.musicSvc)
			adminMW := func(next http.Handler) http.Handler { return next }
			if s.authSvc != nil {
				adminMW = s.authSvc.RequireRole("admin")
			}
			if s.musicMetadataSrc != nil {
				profileRouter.With(adminMW).Mount("/metadata-source", music.MetadataSourceRouter(s.musicMetadataSrc))
			}
			if s.musicArtworkCfg != nil {
				profileRouter.With(adminMW).Mount("/artwork-settings", music.ArtworkSettingsRouter(s.musicArtworkCfg))
			}
			if s.playlistImport != nil {
				profileRouter.With(adminMW).Mount("/playlist-import", s.playlistImport)
			}
			r.With(musicEnabled).Mount("/api/v1/music", profileRouter)
		}

		// Notifications routes
		if s.notifSvc != nil {
			r.Mount("/api/v1/notifications", notifications.Router(s.notifSvc))
		}

		// Connect (media server integrations) routes
		if s.connectSvc != nil {
			var archiver connect.MediaArchiver
			if s.moviesSvc != nil && s.seriesSvc != nil && s.libStore != nil {
				archiver = &mediaArchiver{
					moviesSvc: s.moviesSvc,
					seriesSvc: s.seriesSvc,
					libStore:  s.libStore,
				}
			}
			r.Mount("/api/v1/connect", connect.Router(s.connectSvc, archiver))
		}

		// Media analytics routes (admin-only; expose other users' activity).
		if s.analyticsSvc != nil {
			adminMW := func(next http.Handler) http.Handler { return next }
			if s.authSvc != nil {
				adminMW = s.authSvc.RequireRole("admin")
			}
			r.Mount("/api/v1/analytics", analytics.Router(s.analyticsSvc, adminMW))
		}

		// Plugins (custom scripts) routes — admin-only; plugins run commands.
		if s.pluginStore != nil {
			adminMW := func(next http.Handler) http.Handler { return next }
			if s.authSvc != nil {
				adminMW = s.authSvc.RequireRole("admin")
			}
			r.Mount("/api/v1/plugins", plugins.Router(s.pluginStore, s.pluginTester, adminMW))
		}

		// Calendar routes
		if s.calendarHandler != nil {
			r.Mount("/api/v1/calendar", s.calendarHandler)
		}

		// Manual review routes (download safety)
		r.Mount("/api/v1/reviews", safety.Router(s.reviewStore))

		// Downloads cleanup routes
		if s.cleanupSvc != nil {
			r.Mount("/api/v1/cleanup", cleanup.Router(s.cleanupSvc))
		}

		// Media requests routes (user create/list-own; admin approve/reject).
		if s.requestsSvc != nil {
			adminMW := func(next http.Handler) http.Handler { return next }
			if s.authSvc != nil {
				adminMW = s.authSvc.RequireRole("admin")
			}
			r.Mount("/api/v1/requests", requests.Router(s.requestsSvc, adminMW))
		}

		// Request-bot routes (config + account linking).
		if s.botsRouter != nil {
			r.Mount("/api/v1/bots", s.botsRouter)
		}

		// Rolling search routes
		if s.rollingSearch != nil {
			r.Mount("/api/v1/rolling-search", scheduler.Router(s.rollingSearch))
		}

		// Import pipeline routes
		if s.importPipeline != nil {
			r.Mount("/api/v1/imports", imports.Router(s.importPipeline))
		}

		// Workflow routes
		if s.wfEngine != nil {
			r.Mount("/api/v1/workflows", workflows.Router(s.wfEngine, s.orchestrator))
		}

		// Custom formats routes
		if s.customFormatStore != nil {
			r.Mount("/api/v1/custom-formats", customformats.Router(s.customFormatStore, s.logger))
		}

		// Language profile routes
		if s.langStore != nil {
			languages.Mount(r, s.langStore)
		}

		// Alt-title routes
		if s.altTitleStore != nil {
			r.Mount("/api/v1/alt-titles", alttitles.Router(s.altTitleStore))
		}

		// Anime routes
		if s.animeStore != nil {
			r.Mount("/api/v1/anime", anime.Router(s.animeStore))
		}

		// Import lists routes
		if s.importListStore != nil && s.importListSync != nil {
			r.Mount("/api/v1/import-lists", importlists.Router(s.importListStore, s.importListSync, s.logger))
		}

		// Media info / preferences routes
		if s.mediaInfoStore != nil {
			r.Mount("/api/v1/media-info", mediainfo.Router(s.mediaInfoStore, s.logger))
		}

		// Packs routes
		if s.packsStore != nil {
			r.Mount("/api/v1/packs", packs.Router(s.packsStore))
		}

		// Episode ordering routes
		if s.episodeOrderStore != nil {
			r.Mount("/api/v1/episode-order", episodeorder.Router(s.episodeOrderStore))
		}

		// Validation rules routes
		if s.validator != nil {
			r.Mount("/api/v1/validation", validation.Router(s.validator))
		}

		// Indexer rules and Jackett import routes
		if s.indexerRuleStore != nil && s.indexerSvc != nil {
			indexers.MountRuleRoutes(r, s.indexerRuleStore, s.indexerSvc)
		}

		// Library routes
		if s.libStore != nil {
			r.Mount("/api/v1/libraries", libraries.Router(s.libStore, s.libScanner, s.logger))
		}

		// Person discovery routes
		if s.discoverRouter != nil {
			r.Mount("/api/v1/discover", s.discoverRouter)
		}
		if s.collectionsRouter != nil {
			r.Mount("/api/v1/collections", s.collectionsRouter)
		}

		// API key management routes
		if s.apiKeyStore != nil {
			r.Mount("/api/v1/api-keys", apikeys.Router(s.apiKeyStore, s.logger))
		}

		// Command queue routes
		if s.cmdQueue != nil {
			r.Mount("/api/v1/command", commands.Router(s.cmdQueue, s.logger))
		}

		// Quality profile routes
		if s.qpStore != nil {
			r.Mount("/api/v1/quality-profiles", qualityprofiles.Router(s.qpStore, s.logger))
		}

		// Sync profile routes
		if s.syncProfileStore != nil {
			r.Mount("/api/v1/sync-profiles", syncprofiles.Router(s.syncProfileStore))
		}

		// System status (authenticated)
		r.Group(func(r chi.Router) {
			r.Use(etagMiddleware)
			r.Get("/api/v1/system/status", func(w http.ResponseWriter, _ *http.Request) {
				writeJSON(w, http.StatusOK, map[string]any{
					"version":   buildinfo.Version,
					"commit":    buildinfo.Commit,
					"buildDate": buildinfo.Date,
					"engine":    string(s.db.Engine()),
				})
			})
		})

		// System health monitoring (authenticated)
		if s.healthMonitor != nil {
			r.Mount("/api/v1/system/health", healthmonitor.Router(s.healthMonitor))
		}

		// System logs (authenticated)
		if s.systemLogsDeps != nil {
			adminMW := func(next http.Handler) http.Handler { return next }
			if s.authSvc != nil {
				adminMW = s.authSvc.RequireRole("admin")
			}
			r.Mount("/api/v1/system/logs", systemlogs.Router(*s.systemLogsDeps, adminMW))
		}

		// Audit log (authenticated)
		if s.auditLog != nil {
			adminMW := func(next http.Handler) http.Handler { return next }
			if s.authSvc != nil {
				adminMW = s.authSvc.RequireRole("admin")
			}
			s.auditLog.Mount(r, adminMW)
		}

		// Automated search + grab (authenticated)
		if s.autoSearchEngine != nil {
			asHandler := autosearch.NewHandler(s.autoSearchEngine, s.logger)
			r.Post("/api/v1/autosearch", asHandler.HandleAutoSearch)
			r.Post("/api/v1/autosearch/evaluate", asHandler.HandleEvaluate)
		}

		// Search debug log / search queue (authenticated)
		if s.searchDebugStore != nil {
			adminMW := func(next http.Handler) http.Handler { return next }
			if s.authSvc != nil {
				adminMW = s.authSvc.RequireRole("admin")
			}
			queueRouter := searchdebug.Router(s.searchDebugStore, s.searchDebugHub, adminMW)
			r.Mount("/api/v1/search-debug", queueRouter)
			r.Mount("/api/v1/search-queue", queueRouter)
		}

		// Feature flags (authenticated; mutations admin-only)
		if s.featureFlags != nil {
			var adminMW func(http.Handler) http.Handler
			if s.authSvc != nil {
				adminMW = s.authSvc.RequireRole("admin")
			}
			r.Mount("/api/v1/features", featureflags.Router(s.featureFlags, adminMW))
		}

		// Instance-wide appearance (authenticated; mutations admin-only).
		var appearanceAdminMW func(http.Handler) http.Handler
		if s.authSvc != nil {
			appearanceAdminMW = s.authSvc.RequireRole("admin")
		}
		r.Mount("/api/v1/appearance", appearance.Router(appearance.NewStore(s.db), s.logger, appearanceAdminMW))
		r.Mount("/api/v1/updates", s.updateSvc.Router(appearanceAdminMW))

		// Filesystem browsing (authenticated)
		r.Get("/api/v1/filesystem", handleFilesystemBrowse(s.cfg))

		// pprof debug endpoints (authenticated to prevent info leak / DoS)
		if s.cfg.Debug.Pprof {
			s.mountPprof(r)
		}
	})

	// Newznab/Torznab aggregator. Mounted OUTSIDE the auth group because clients
	// (Sonarr, Radarr, Prowlarr) supply credentials via the ?apikey= query param and
	// expect Newznab XML errors, not JSON.
	if s.aggSvc != nil {
		s.aggSvc.Mount(r)
	}

	// *arr compatibility shims — lets Overseerr, Ombi, etc. talk to Loom.
	// Wrapped in API-key auth: *arr apps send X-Api-Key / ?apikey=.
	if s.compatRadarr != nil || s.compatSonarr != nil || s.compatProwlarr != nil {
		r.Group(func(r chi.Router) {
			if s.apiKeyStore != nil {
				r.Use(requireAPIKey(s.apiKeyStore))
			}
			if s.compatRadarr != nil {
				r.Mount("/compat/radarr", radarrv3.Router(s.compatRadarr))
			}
			if s.compatSonarr != nil {
				r.Mount("/compat/sonarr", sonarrv3.Router(s.compatSonarr))
			}
			if s.compatProwlarr != nil {
				r.Mount("/compat/prowlarr", prowlarrv1.Router(s.compatProwlarr))
			}
		})
	}

	// Embedded SPA catch-all — serves the React frontend when built with
	// `-tags embed`. In dev mode spaHandler() returns nil and the Vite dev
	// server on :5173 handles the UI.
	if spa := spaHandler(); spa != nil {
		r.NotFound(func(w http.ResponseWriter, req *http.Request) {
			// Unknown API paths must not fall back to index.html, or clients
			// get a 200 HTML page where they expect JSON.
			if req.URL.Path == "/api" || strings.HasPrefix(req.URL.Path, "/api/") {
				writeJSONNotFound(w)
				return
			}
			spa.ServeHTTP(w, req)
		})
	}

	return otelhttp.NewHandler(r, "loom.http.server",
		otelhttp.WithFilter(func(req *http.Request) bool {
			return shouldTraceRoute(req.URL.Path)
		}),
	)
}

func shouldTraceRoute(path string) bool {
	switch path {
	case "/healthz", "/livez", "/readyz", "/metrics":
		return false
	default:
		return true
	}
}

func (s *Server) mountPprof(r chi.Router) {
	r.Route("/debug/pprof", func(r chi.Router) {
		r.Get("/", pprof.Index)
		r.Get("/cmdline", pprof.Cmdline)
		r.Get("/profile", pprof.Profile)
		r.Post("/symbol", pprof.Symbol)
		r.Get("/symbol", pprof.Symbol)
		r.Get("/trace", pprof.Trace)
		r.Get("/{name}", func(w http.ResponseWriter, req *http.Request) {
			pprof.Handler(chi.URLParam(req, "name")).ServeHTTP(w, req)
		})
	})
}

// accessLog emits a structured slog record per request and propagates the
// chi-generated X-Request-Id back to the client.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		reqID := middleware.GetReqID(r.Context())
		if reqID != "" {
			ww.Header().Set("X-Request-Id", reqID)
		}
		next.ServeHTTP(ww, r)
		s.logger.LogAttrs(r.Context(), slog.LevelInfo, "http",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", ww.Status()),
			slog.Int("bytes", ww.BytesWritten()),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("remote", r.RemoteAddr),
			slog.String("request_id", reqID),
		)
	})
}

// recoverer turns panics into a structured 500 JSON response and a stack
// trace logged at error level.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rv := recover(); rv != nil {
				//nolint:errorlint // rv is the recovered value (interface{}), not an error; a direct identity comparison is correct here
				if rv == http.ErrAbortHandler {
					panic(rv)
				}
				stack := debug.Stack()
				s.logger.Error("panic",
					"error", fmt.Sprintf("%v", rv),
					"path", r.URL.Path,
					"method", r.Method,
					"request_id", middleware.GetReqID(r.Context()),
					"stack", string(stack),
				)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error": "internal server error",
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// etagMiddleware buffers the response, hashes it, sets ETag, and replies
// with 304 if the client's If-None-Match matches. Designed for tiny GET
// endpoints (e.g. system status); not appropriate for large or streaming
// responses.
func etagMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		buf := &etagWriter{ResponseWriter: w, body: &bytes.Buffer{}, status: http.StatusOK}
		next.ServeHTTP(buf, r)

		sum := sha256.Sum256(buf.body.Bytes())
		etag := `"` + hex.EncodeToString(sum[:16]) + `"`
		w.Header().Set("ETag", etag)
		if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(buf.status)
		_, _ = w.Write(buf.body.Bytes())
	})
}

type etagWriter struct {
	http.ResponseWriter
	body        *bytes.Buffer
	status      int
	wroteHeader bool
}

func (e *etagWriter) WriteHeader(code int) {
	if !e.wroteHeader {
		e.status = code
		e.wroteHeader = true
	}
}

func (e *etagWriter) Write(b []byte) (int, error) {
	if !e.wroteHeader {
		e.WriteHeader(http.StatusOK)
	}
	return e.body.Write(b)
}

// Start begins serving and blocks until ListenAndServe returns.
func (s *Server) Start() error {
	// Clean up stale search entries from any previous crash/restart.
	if s.searchDebugStore != nil {
		if n, err := s.searchDebugStore.MarkStale(context.Background(), 10*time.Minute); err != nil {
			s.logger.Warn("failed to mark stale search entries", "error", err)
		} else if n > 0 {
			s.logger.Info("marked stale search entries", "count", n)
		}
	}

	s.ready.Store(true)
	s.logger.Info("listening", "addr", s.cfg.HTTP.Addr)
	if err := s.httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Handler exposes the fully wired HTTP handler for in-process integration tests.
func (s *Server) Handler() http.Handler {
	if s == nil || s.httpSrv == nil {
		return nil
	}
	return s.httpSrv.Handler
}

// Shutdown stops the listener. The DB and Telemetry are owned by the
// caller (serve.go) and shut down separately.
func (s *Server) Shutdown(ctx context.Context) error {
	s.ready.Store(false)
	httpErr := s.httpSrv.Shutdown(ctx)
	if s.playlistImportShutdown != nil {
		return errors.Join(httpErr, s.playlistImportShutdown.Shutdown(ctx))
	}
	return httpErr
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// requireAPIKey returns middleware that enforces a valid API key via
// X-Api-Key header or ?apikey= query param. Unlike apikeys.Middleware
// (which passes through when no key is present), this rejects keyless
// requests with 401, matching *arr client expectations.
func requireAPIKey(store *apikeys.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := strings.TrimSpace(r.Header.Get("X-Api-Key"))
			if key == "" {
				key = strings.TrimSpace(r.URL.Query().Get("apikey"))
			}
			if key == "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"message": "api key required"},
				})
				return
			}
			ak, err := store.ValidateKey(r.Context(), key)
			if err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"message": "invalid or expired api key"},
				})
				return
			}
			ctx := context.WithValue(r.Context(), apiKeyContextKey{}, ak)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// apiKeyContextKey is used by requireAPIKey to stash the validated key.
type apiKeyContextKey struct{}

// sensitiveRoots are directories that must never be browsable regardless
// of the configured allowed roots.
var sensitiveRoots = []string{"/etc", "/proc", "/sys", "/dev"}

// handleFilesystemBrowse returns directories at a given path for the
// folder-picker dialog. Query params: ?path=/some/dir
// Returns { parent, directories[] } where each directory has name + path.
//
// Browsing is restricted to the paths listed in
// cfg.Filesystem.AllowedBrowseRoots. If none are configured the endpoint
// returns an error.
func handleFilesystemBrowse(cfg *config.Config) http.HandlerFunc {
	type dirEntry struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}

	// Pre-resolve allowed roots at handler construction time.
	allowed := cfg.Filesystem.AllowedBrowseRoots
	roots := make([]string, 0, len(allowed))
	for _, r := range allowed {
		if abs, err := filepath.Abs(r); err == nil {
			roots = append(roots, abs)
		}
	}

	// isUnderRoots checks that absPath is equal to or a child of one of
	// the allowed roots.
	isUnderRoots := func(absPath string) bool {
		for _, root := range roots {
			if absPath == root || strings.HasPrefix(absPath, root+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}

	// isSensitive returns true for OS-internal directories that should
	// never be exposed.
	isSensitive := func(absPath string) bool {
		for _, s := range sensitiveRoots {
			if absPath == s || strings.HasPrefix(absPath, s+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}

	return func(w http.ResponseWriter, r *http.Request) {
		// When no roots are configured, refuse to browse entirely.
		if len(roots) == 0 {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "filesystem browsing is disabled — no allowed_browse_roots configured",
			})
			return
		}

		reqPath := r.URL.Query().Get("path")

		// When no path is requested, list the allowed roots themselves.
		if reqPath == "" {
			rootEntries := make([]dirEntry, 0, len(roots))
			for _, rp := range roots {
				rootEntries = append(rootEntries, dirEntry{Name: rp, Path: rp})
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"parent":      "",
				"current":     "",
				"directories": rootEntries,
			})
			return
		}

		// Resolve to absolute, follow symlinks, and validate containment.
		reqPath = filepath.Clean(reqPath)
		absPath, err := filepath.Abs(reqPath)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "invalid path",
			})
			return
		}

		// Resolve symlinks to prevent escaping via symlink chains.
		resolved, err := filepath.EvalSymlinks(absPath)
		if err == nil {
			absPath = resolved
		}

		if isSensitive(absPath) {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "access denied",
			})
			return
		}

		if !isUnderRoots(absPath) {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "path is outside allowed browse roots",
			})
			return
		}

		info, err := os.Stat(absPath)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "path does not exist: " + absPath,
			})
			return
		}
		if !info.IsDir() {
			absPath = filepath.Dir(absPath)
		}

		entries, err := os.ReadDir(absPath)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "cannot read directory: " + err.Error(),
			})
			return
		}

		dirs := make([]dirEntry, 0)
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			// Skip hidden directories
			if strings.HasPrefix(name, ".") {
				continue
			}
			dirs = append(dirs, dirEntry{
				Name: name,
				Path: filepath.Join(absPath, name),
			})
		}
		sort.Slice(dirs, func(i, j int) bool {
			return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
		})

		parent := filepath.Dir(absPath)
		if parent == absPath || !isUnderRoots(parent) {
			parent = "" // at root or would escape allowed roots
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"parent":      parent,
			"current":     absPath,
			"directories": dirs,
		})
	}
}
