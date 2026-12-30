package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/abook"
	"github.com/jeeftor/nzb-scout/internal/api"
	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/engines"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/nzb"
	"github.com/jeeftor/nzb-scout/internal/prowlarr"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func runServer(ctx context.Context, options config.Options, stdout io.Writer) error {
	cfg, err := config.Load(options)
	if err != nil {
		return err
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.Log.Level)); err != nil {
		return fmt.Errorf("configure log level: %w", err)
	}
	logger := newServeLogger(stdout, cfg.Log.Format, level)
	logStartup(logger, cfg)

	database, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("open state at %s as UID %d GID %d; adjust the mount ownership or container user: %w", cfg.DataDir, os.Getuid(), os.Getgid(), err)
		}
		return fmt.Errorf("open state at %s: %w", cfg.DataDir, err)
	}
	defer database.Close()
	if err := database.RecoverJobs(ctx); err != nil {
		return fmt.Errorf("recover interrupted jobs: %w", err)
	}
	if err := database.RecoverChecks(ctx); err != nil {
		return fmt.Errorf("recover interrupted completeness checks: %w", err)
	}
	cache := nzb.OpenCache(cfg.DataDir)
	downloader, err := sab.New(cfg.SABnzbd.URL, cfg.SABnzbd.APIKey, cfg.SABnzbd.Timeout)
	if err != nil {
		return err
	}
	var archive *headerarchive.Pilot
	var index *headerarchive.IndexPilot
	if cfg.HeaderArchiveDir != "" {
		archive = headerarchive.NewPilot(ctx, cfg.HeaderArchiveDir, cfg.DataDir, logger)
		index = headerarchive.NewIndexPilot(ctx, cfg.HeaderArchiveDir, cfg.DataDir, logger)
		index.CoordinateArchive(archive)
	}
	var adapters []search.Registration
	var directGroups []string
	userAgent := "nzb-scout/" + version
	providers := make(map[string]*nntp.Provider, len(cfg.Providers))
	providerNames := make(map[string]string, len(cfg.Providers))
	for _, provider := range cfg.Providers {
		var connection *nntp.Provider
		if provider.DisabledReason == "" {
			connection = nntp.New(provider)
		}
		providers[provider.Name] = connection
		providerNames[strings.ToLower(provider.Name)] = provider.Name
	}
	for _, item := range cfg.Engines {
		if item.Name == "directsearch" {
			directGroups = item.Groups
		}
		if !item.Enabled || item.DisabledReason != "" {
			continue
		}
		registration := search.Registration{Timeout: item.Timeout, Stage: item.StageOrder()}
		switch item.Name {
		case "nzbindex":
			registration.Engine = engines.NewNZBIndex(userAgent)
		case "binsearch":
			registration.Engine = engines.NewBinSearch(userAgent)
		case "nzbking":
			registration.Engine = engines.NewNZBKing(userAgent, cfg.NZBKing.Username, cfg.NZBKing.Password)
		case "easynews":
			registration.Engine = engines.NewEasynews(userAgent, cfg.Easynews.Username, cfg.Easynews.Password)
		case "directsearch":
			item.Provider = providerNames[strings.ToLower(item.Provider)]
			registration.Engine = engines.NewDirect(providers[item.Provider], item, cache, index)
		default:
			continue
		}
		adapters = append(adapters, registration)
	}
	jobs := search.New(database, adapters, downloader, search.Options{
		DataDir: cfg.DataDir, Category: cfg.SABnzbd.Category, Priority: cfg.SABnzbd.Priority,
		Limit: cfg.Search.Concurrency, Logger: logger,
		Check: cfg.Check, CheckProviders: providers, DefaultGroups: directGroups,
	})

	syncer, err := newProwlarrSyncer(cfg, jobs, userAgent, logger)
	if err != nil {
		return err
	}
	var syncProwlarr func(context.Context) (int, error)
	if syncer != nil {
		// Sync before listening so that a search link can use the indexers at once.
		_, _ = syncer.Sync(ctx)
		go syncer.Run(ctx)
		syncProwlarr = syncer.Sync
	}

	if _, err := jobs.MaintainHistory(ctx, cfg.History.Retention); err != nil {
		logger.Warn("Could not maintain history and NZB cache", "error", err)
	}

	listener, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Server.Listen, err)
	}
	maintenanceCtx, stopMaintenance := context.WithCancel(ctx)
	maintenanceDone := make(chan struct{})
	go func() {
		defer close(maintenanceDone)
		jobs.RunHistoryMaintenance(maintenanceCtx, cfg.History.Retention)
	}()
	defer func() {
		stopMaintenance()
		<-maintenanceDone
	}()
	startAutomaticHeaderIndex(cfg, archive, index, logger)
	startArchiveSchedule(cfg, archive, providers, logger)
	restart := make(chan struct{}, 1)
	server := &http.Server{
		Handler: api.NewHandler(database, api.Options{
			Logger: logger, Version: buildInfo(), Abook: abook.New(cfg.Abook.APIKey),
			ProwlarrSync: syncProwlarr,
			Search:       jobs, BaseURL: cfg.Server.BaseURL, TrustedUserHeaders: cfg.Server.TrustedUserHeaders, FirstHit: cfg.Search.FirstHit,
			Config: cfg, ConfigEditor: config.NewEditor(cfg, options), Providers: providers, HeaderArchive: archive, HeaderIndex: index,
			Restart: func() {
				select {
				case restart <- struct{}{}:
				default:
				}
			},
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	logger.Info("Server listening", "address", listener.Addr().String())
	serveError := make(chan error, 1)
	go func() {
		serveError <- server.Serve(listener)
	}()

	var serverErr error
	select {
	case err := <-serveError:
		serverErr = fmt.Errorf("serve HTTP: %w", err)
	case <-restart:
		logger.Info("Restart requested through the API; shutting down")
	case <-ctx.Done():
	}
	stopMaintenance()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	jobShutdown := make(chan error, 1)
	go func() { jobShutdown <- jobs.Shutdown(shutdownCtx) }()
	if err := server.Shutdown(shutdownCtx); err != nil {
		serverErr = errors.Join(serverErr, fmt.Errorf("shut down HTTP server: %w", errors.Join(err, server.Close())))
	}
	return errors.Join(serverErr, <-jobShutdown)
}

func startAutomaticHeaderIndex(cfg *config.Config, archive *headerarchive.Pilot, index *headerarchive.IndexPilot, logger *slog.Logger) {
	if index == nil || !cfg.HeaderIndexAutoImport {
		return
	}
	for _, engine := range cfg.Engines {
		if engine.Name == "directsearch" && len(engine.Groups) > 0 {
			var providers []string
			for _, provider := range cfg.Providers {
				providers = append(providers, provider.Name)
			}
			index.EnableAutomaticImport(archive, providers, engine.Groups)
			return
		}
	}
	logger.Warn("Automatic SQLite header import needs saved Direct search groups")
}

func startArchiveSchedule(cfg *config.Config, archive *headerarchive.Pilot, providers map[string]*nntp.Provider, logger *slog.Logger) {
	schedule, err := cfg.ArchiveSchedule()
	if err != nil {
		logger.Warn("Scheduled header archiving has invalid settings", "error", err)
		return
	}
	if schedule.Cadence == "off" {
		return
	}
	if archive == nil {
		logger.Warn("Scheduled header archiving needs an archive directory")
		return
	}
	for _, engine := range cfg.Engines {
		if engine.Name != "directsearch" || len(engine.Groups) == 0 {
			continue
		}
		for name, provider := range providers {
			if provider != nil && strings.EqualFold(name, engine.Provider) {
				go archive.RunSchedule(schedule, name, engine.Groups, provider)
				return
			}
		}
	}
	logger.Warn("Scheduled header archiving needs a Direct search provider and saved groups")
}

func newServeLogger(stdout io.Writer, format string, level slog.Level) *slog.Logger {
	var filter slog.LevelVar // Start at Info so the build is always reported first.
	options := &slog.HandlerOptions{Level: &filter}
	var handler slog.Handler = slog.NewJSONHandler(stdout, options)
	if format == "text" {
		handler = slog.NewTextHandler(stdout, options)
	}
	logger := slog.New(handler)
	build := buildInfo()
	logger.Info("VERSION "+build.Version+" | Starting nzb-scout",
		"version", build.Version, "commit", build.Commit, "buildDate", build.BuildDate)
	filter.Set(level)
	return logger
}

func logStartup(logger *slog.Logger, cfg *config.Config) {
	engines := make([]string, 0, len(cfg.Engines))
	for _, engine := range cfg.Engines {
		if engine.Enabled && engine.DisabledReason == "" {
			engines = append(engines, engine.Name)
		}
	}
	logger.Info("Configuration loaded", "config", cfg.FilePath,
		"search_engines", engines, "sabnzbd_key_set", cfg.SABnzbd.APIKey != "", "setup_enabled", cfg.Server.SetupKey != "",
		"browser_origin_configured", cfg.Server.BaseURL != "")
	if cfg.SABnzbd.APIKey == "" {
		logger.Warn("SABnzbd downloads are disabled until you set the full API key",
			"env", "NZBSCOUT_SABNZBD_API_KEY", "secret_file_env", "NZBSCOUT_SABNZBD_API_KEY_FILE", "yaml", "sabnzbd.api_key")
	}
	for _, warning := range cfg.Warnings {
		logger.Warn(warning)
	}
}

func newProwlarrSyncer(cfg *config.Config, target prowlarr.Target, userAgent string, logger *slog.Logger) (*prowlarr.Syncer, error) {
	if !cfg.Prowlarr.Enabled() {
		return nil, nil
	}
	client, err := engines.NewProwlarr(cfg.Prowlarr.URL, cfg.Prowlarr.APIKey, userAgent)
	if err != nil {
		return nil, err
	}
	return &prowlarr.Syncer{
		Client: client, Target: target, Stage: config.Engine{Stage: cfg.Prowlarr.Stage}.StageOrder(),
		Timeout: cfg.Prowlarr.Timeout, Interval: cfg.Prowlarr.SyncInterval, Logger: logger,
	}, nil
}
