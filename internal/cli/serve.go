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
	expired, err := database.PruneHistory(ctx, time.Now().Add(-cfg.History.Retention))
	if err != nil {
		return fmt.Errorf("prune expired history: %w", err)
	}
	cache := nzb.OpenCache(cfg.DataDir)
	for _, hash := range expired {
		if err := cache.Remove(hash); err != nil {
			logger.Warn("Could not remove an expired NZB", "error", err)
		}
	}
	downloader, err := sab.New(cfg.SABnzbd.URL, cfg.SABnzbd.APIKey, cfg.SABnzbd.Timeout)
	if err != nil {
		return err
	}
	var archive *headerarchive.Pilot
	var index *headerarchive.IndexPilot
	if cfg.HeaderArchiveDir != "" {
		archive = headerarchive.NewPilot(ctx, cfg.HeaderArchiveDir, cfg.DataDir, logger)
		index = headerarchive.NewIndexPilot(ctx, cfg.HeaderArchiveDir, cfg.DataDir, logger)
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
		switch item.Name {
		case "nzbindex":
			adapters = append(adapters, search.Registration{Engine: engines.NewNZBIndex(userAgent), Timeout: item.Timeout, Stage: 0})
		case "binsearch":
			adapters = append(adapters, search.Registration{Engine: engines.NewBinSearch(userAgent), Timeout: item.Timeout, Stage: 0})
		case "nzbking":
			adapters = append(adapters, search.Registration{Engine: engines.NewNZBKing(userAgent), Timeout: item.Timeout, Stage: 0})
		case "easynews":
			adapter := engines.NewEasynews(userAgent, cfg.Easynews.Username, cfg.Easynews.Password)
			adapters = append(adapters, search.Registration{Engine: adapter, Timeout: item.Timeout, Stage: 1})
		case "directsearch":
			item.Provider = providerNames[strings.ToLower(item.Provider)]
			adapter := engines.NewDirect(providers[item.Provider], item, cache, index)
			adapters = append(adapters, search.Registration{Engine: adapter, Timeout: item.Timeout, Stage: 2})
		}
	}
	jobs := search.New(database, adapters, downloader, search.Options{
		DataDir: cfg.DataDir, Category: cfg.SABnzbd.Category, Priority: cfg.SABnzbd.Priority,
		Limit: cfg.Search.Concurrency, Logger: logger,
		Check: cfg.Check, CheckProviders: providers, DefaultGroups: directGroups,
	})

	listener, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Server.Listen, err)
	}
	startAutomaticHeaderIndex(cfg, archive, index, logger)
	startArchiveSchedule(cfg, archive, providers, logger)
	restart := make(chan struct{}, 1)
	server := &http.Server{
		Handler: api.NewHandler(database, api.Options{
			Logger: logger, Version: buildInfo(), Abook: abook.New(cfg.Abook.APIKey),
			Search: jobs, BaseURL: cfg.Server.BaseURL, TrustedUserHeaders: cfg.Server.TrustedUserHeaders, FirstHit: cfg.Search.FirstHit,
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
