package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/ebenderooock/loom/internal/alttitles"
	"github.com/ebenderooock/loom/internal/anime"
	"github.com/ebenderooock/loom/internal/auditlog"
	"github.com/ebenderooock/loom/internal/collections"
	"github.com/ebenderooock/loom/internal/devmode"
	"github.com/ebenderooock/loom/internal/discover"
	"github.com/ebenderooock/loom/internal/featureflags"
	"github.com/ebenderooock/loom/internal/importlists"
	"github.com/ebenderooock/loom/internal/kernel/config"
	"github.com/ebenderooock/loom/internal/languages"
	"github.com/ebenderooock/loom/internal/libraries"
	"github.com/ebenderooock/loom/internal/mediainfo"
	"github.com/ebenderooock/loom/internal/metadata"
	"github.com/ebenderooock/loom/internal/metadata/artwork"
	"github.com/ebenderooock/loom/internal/metadata/musicbrainz"
	"github.com/ebenderooock/loom/internal/metadata/tmdb"
	"github.com/ebenderooock/loom/internal/metadata/tvdb"
	"github.com/ebenderooock/loom/internal/movies"
	"github.com/ebenderooock/loom/internal/music"
	"github.com/ebenderooock/loom/internal/notifications"
	"github.com/ebenderooock/loom/internal/playlistimport"
	"github.com/ebenderooock/loom/internal/qualityprofiles"
	"github.com/ebenderooock/loom/internal/scanner"
	"github.com/ebenderooock/loom/internal/scheduler"
	"github.com/ebenderooock/loom/internal/series"
	"github.com/ebenderooock/loom/internal/server"
	"github.com/ebenderooock/loom/internal/storage"
)

// mediaWiring holds services produced by wireMedia that downstream
// wire functions need.
type mediaWiring struct {
	libStore          *libraries.Store
	seriesSvc         series.Service
	qpStore           *qualityprofiles.Store
	notifSvc          notifications.Service
	importListSyncMgr *importlists.SyncManager
	musicRepo         music.Repository
	musicSvc          music.Service
	collectionsSvc    *collections.Service
	tmdbClient        *tmdb.Client
}

// wireMedia constructs all media-related services (scanner, organizer,
// series, libraries, languages, quality profiles, etc.) and records
// them into wiring. It returns shared references that other wire
// functions depend on.
func wireMedia(
	ctx context.Context,
	cfg *config.Config,
	db storage.DB,
	wiring *server.Wiring,
	moviesSvc movies.Service,
	auditLogger *auditlog.Logger,
	logger *slog.Logger,
	stubs *devmode.Stubs,
) (*mediaWiring, error) {
	// Libraries store — needed by scanner, organizer, imports, health monitor.
	libStore := libraries.NewStore(db.DB())

	// Library scanner
	scannerSvc := buildScanner(moviesSvc, cfg, auditLogger, logger, stubs)
	wiring.ScannerService = scannerSvc

	// File organizer
	organizerSvc := buildOrganizer(moviesSvc, libStore, db, logger)
	if mode := cfg.MediaManagement.ImportMode; mode != "" {
		organizerSvc.SetImportMode(mode)
	}
	wiring.OrganizerService = organizerSvc

	// TV series
	seriesSvc := buildSeriesService(db, stubs)
	wiring.SeriesService = seriesSvc

	seriesScannerSvc := buildSeriesScanner(seriesSvc, logger)
	wiring.SeriesScanner = seriesScannerSvc

	// Music (artists/albums/tracks) — MusicBrainz metadata provider.
	mbCfg := musicbrainz.DefaultConfig()
	if stubs != nil {
		mbCfg.BaseURL = stubs.MusicBrainzURL
	}
	mbProvider := musicbrainz.NewProvider(musicbrainz.NewClient(mbCfg))
	mbApplier := &musicMetadataSourceApplier{provider: mbProvider, publicCfg: mbCfg, pinned: stubs != nil}
	metadataSourceSvc := music.NewMetadataSourceService(
		music.NewMetadataSourceStore(db.DB(), string(db.Engine())), mbApplier)
	if src, err := metadataSourceSvc.ApplyStored(ctx); err != nil {
		logger.Warn("music: failed to load metadata source; using public MusicBrainz", "error", err)
	} else if src.Mode == music.MetadataSourceCustom {
		logger.Info("music: using custom MusicBrainz metadata source", "base_url", src.BaseURL, "search_on_public", src.SearchOnPublic)
	}
	wiring.MusicMetadataSrc = metadataSourceSvc
	musicRepo := music.NewRepository(db.DB(), string(db.Engine()))
	musicSvc := music.NewService(musicRepo, mbProvider, logger)
	wiring.MusicService = musicSvc
	playlistImportSvc := playlistimport.NewSpotifyService(
		db.DB(), string(db.Engine()), cfg.Auth.SessionSecret, mbProvider, musicSvc, libStore, nil,
	)
	wiring.PlaylistImport = playlistimport.Router(playlistImportSvc)
	wiring.PlaylistImportShutdown = playlistImportSvc
	// Artwork (fanart.tv / TheAudioDB) is skipped in dev-stub mode so the
	// stack makes no outbound requests.
	if stubs == nil {
		artworkProvider := artwork.New(artwork.Config{})
		artworkCfg := music.NewArtworkSettingsService(
			music.NewArtworkSettingsStore(db.DB(), string(db.Engine())), artworkProvider,
			os.Getenv("LOOM_FANART_API_KEY"), os.Getenv("LOOM_THEAUDIODB_API_KEY"))
		if _, err := artworkCfg.ApplyStored(ctx); err != nil {
			logger.Warn("music: failed to load artwork settings; using environment keys", "error", err)
		}
		if setter, ok := musicSvc.(interface {
			SetArtwork(metadata.MusicArtworkProvider)
		}); ok {
			setter.SetArtwork(artworkProvider)
		}
		wiring.MusicArtworkCfg = artworkCfg
	}

	musicScannerSvc := scanner.NewMusicScanner(musicSvc, logger)
	wiring.MusicScanner = musicScannerSvc

	// After a refresh re-creates a series' episodes (new IDs), re-link on-disk
	// files by triggering a per-series scan. Best-effort; never fails refresh.
	// Use a detached, bounded context so a client disconnect mid-refresh can't
	// leave the re-link half-applied (which would re-orphan episode files).
	seriesSvc.SetPostRefreshHook(func(ctx context.Context, seriesID string) {
		rescanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		sr, err := seriesSvc.GetSeries(rescanCtx, seriesID)
		if err != nil || sr.LibraryID == "" {
			return
		}
		lib, err := libStore.Get(rescanCtx, sr.LibraryID)
		if err != nil {
			return
		}
		if _, err := seriesScannerSvc.RescanSeries(rescanCtx, seriesID, lib.Path); err != nil {
			logger.Debug("post-refresh rescan failed", "series", seriesID, "error", err)
		}
	})

	// Periodic library scan (every 6 hours)
	periodicScanner := scheduler.NewPeriodicScanner(
		seriesScannerSvc,
		&libStoreProvider{store: libStore},
		6*time.Hour,
		logger,
	)
	wiring.PeriodicScanner = periodicScanner
	periodicScanner.Start(ctx)

	// Notifications
	notifSvc := buildNotificationsService(db)
	wiring.NotificationSvc = notifSvc

	// Language profiles
	langStore := languages.NewStore(db.DB())
	if err := langStore.EnsureDefault(ctx); err != nil {
		return nil, fmt.Errorf("init language profiles: %w", err)
	}
	wiring.LanguageStore = langStore

	// Anime
	wiring.AnimeStore = anime.NewStore(db.DB(), logger)

	// Import lists
	importListStore := importlists.NewStore(db.DB())
	importListSyncMgr := importlists.NewSyncManager(importListStore, logger)
	importListSyncMgr.SetTMDBAPIKey(func() string {
		k := os.Getenv("LOOM_TMDB_API_KEY")
		if k == "" {
			k = defaultTMDBKey
		}
		return k
	}())
	importListSyncMgr.SetMoviesService(moviesSvc)
	importListSyncMgr.SetSeriesService(seriesSvc)
	importListSyncMgr.SetMusicService(musicSvc)
	importListSyncMgr.SetLibraryService(libStore)
	importListSyncMgr.SetTMDBClient(buildTMDBClient(stubs))
	wiring.ImportListStore = importListStore
	wiring.ImportListSync = importListSyncMgr

	// Libraries scanner
	libScanner := libraries.NewScanner(libStore, logger)
	wiring.LibraryStore = libStore
	wiring.LibraryScanner = libScanner

	// Media info
	wiring.MediaInfoStore = mediainfo.NewStore(db.DB(), logger)

	// Alt titles
	wiring.AltTitleStore = alttitles.NewStore(db.DB())

	// Quality profiles
	qpStore := qualityprofiles.NewStore(db.DB())
	wiring.QualityProfile = qpStore
	qualityprofiles.SeedDefaults(ctx, qpStore, moviesSvc)

	// Read-only library growth and person discovery (TMDB-backed).
	discoverTMDB := buildTMDBClient(stubs)
	discoverSvc := discover.NewService(discoverTMDB, moviesSvc, seriesSvc, discover.NewStore(db.DB()))
	tvdbKey := os.Getenv("LOOM_METADATA_TVDB_APIKEY")
	if tvdbKey == "" {
		tvdbKey = defaultTVDBKey
	}
	tvdbConfig := tvdb.Config{APIKey: tvdbKey, PIN: os.Getenv("LOOM_METADATA_TVDB_PIN")}
	if stubs != nil {
		tvdbConfig.BaseURL = stubs.TVDbURL
		if tvdbConfig.APIKey == "" {
			tvdbConfig.APIKey = "dev-key"
		}
	}
	collectionsSvc := collections.NewService(
		collections.NewStore(db.DB()), discoverTMDB, tvdb.NewClient(tvdbConfig), moviesSvc, seriesSvc,
		func() string { return os.Getenv("LOOM_TMDB_READ_TOKEN") },
	)
	wiring.CollectionsRouter = collections.Router(collectionsSvc)
	wiring.DiscoverRouter = discover.RouterWithMusic(discoverTMDB, discoverSvc, discover.MusicDetails{
		Provider: mbProvider,
		Enabled:  wiring.FeatureFlags.EnabledFunc(featureflags.KeyMusic),
	})

	return &mediaWiring{
		libStore:          libStore,
		seriesSvc:         seriesSvc,
		qpStore:           qpStore,
		notifSvc:          notifSvc,
		importListSyncMgr: importListSyncMgr,
		musicRepo:         musicRepo,
		musicSvc:          musicSvc,
		collectionsSvc:    collectionsSvc,
		tmdbClient:        discoverTMDB,
	}, nil
}

// libStoreProvider adapts libraries.Store to scheduler.LibraryProvider.
type libStoreProvider struct {
	store *libraries.Store
}

func (p *libStoreProvider) ListAll(ctx context.Context) ([]scheduler.LibraryInfo, error) {
	libs, err := p.store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]scheduler.LibraryInfo, len(libs))
	for i, l := range libs {
		out[i] = scheduler.LibraryInfo{
			ID:        l.ID,
			Path:      l.Path,
			MediaType: l.MediaType,
		}
	}
	return out, nil
}

// musicMetadataSourceApplier points the shared MusicBrainz provider at the
// configured metadata source. When dev stubs are active the provider stays
// pinned to the stub server.
type musicMetadataSourceApplier struct {
	provider  *musicbrainz.Provider
	publicCfg *musicbrainz.Config
	pinned    bool
}

func (a *musicMetadataSourceApplier) configs(src music.MetadataSource) (lookup, search *musicbrainz.Config) {
	if src.Mode != music.MetadataSourceCustom {
		cfg := *a.publicCfg
		return &cfg, nil
	}
	lookup = &musicbrainz.Config{
		BaseURL:         src.BaseURL,
		Timeout:         a.publicCfg.Timeout,
		RequestInterval: time.Duration(src.RateLimitMS) * time.Millisecond,
		AuthHeaderName:  src.AuthHeaderName,
		AuthHeaderValue: src.AuthHeaderValue,
	}
	if src.SearchOnPublic {
		cfg := *a.publicCfg
		search = &cfg
	}
	return lookup, search
}

func (a *musicMetadataSourceApplier) Apply(src music.MetadataSource) {
	if a.pinned {
		return
	}
	a.provider.Configure(a.configs(src))
}

func (a *musicMetadataSourceApplier) Test(ctx context.Context, src music.MetadataSource) music.MetadataSourceTestResult {
	lookup, search := a.configs(src)
	checkSearch := src.Mode == music.MetadataSourceCustom && search == nil
	lookupErr, searchErr := musicbrainz.TestEndpoint(ctx, lookup, checkSearch)
	res := music.MetadataSourceTestResult{
		LookupOK:     lookupErr == nil,
		SearchTested: checkSearch,
		SearchOK:     checkSearch && searchErr == nil,
	}
	if lookupErr != nil {
		res.LookupError = lookupErr.Error()
	}
	if searchErr != nil {
		res.SearchError = searchErr.Error()
	}
	res.OK = res.LookupOK && (!checkSearch || res.SearchOK)
	return res
}
