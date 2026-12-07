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
	"time"

	"github.com/jeeftor/nzb-scout/internal/api"
	"github.com/jeeftor/nzb-scout/internal/config"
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
	logOptions := &slog.HandlerOptions{Level: level}
	var logHandler slog.Handler = slog.NewJSONHandler(stdout, logOptions)
	if cfg.Log.Format == "text" {
		logHandler = slog.NewTextHandler(stdout, logOptions)
	}
	logger := slog.New(logHandler)
	for _, warning := range cfg.Warnings {
		logger.Warn(warning)
	}

	database, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("open state at %s as UID %d GID %d; adjust the mount ownership or container user: %w", cfg.DataDir, os.Getuid(), os.Getgid(), err)
		}
		return fmt.Errorf("open state at %s: %w", cfg.DataDir, err)
	}
	defer database.Close()

	listener, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Server.Listen, err)
	}
	server := &http.Server{
		Handler: api.NewHandler(database, api.Options{
			SABURL:     cfg.SABnzbd.URL,
			SABTimeout: cfg.SABnzbd.Timeout,
			Logger:     logger,
			Version:    buildInfo(),
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	logger.Info("Server listening", "address", listener.Addr().String())
	serveError := make(chan error, 1)
	go func() {
		serveError <- server.Serve(listener)
	}()

	select {
	case err := <-serveError:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shut down HTTP server: %w", errors.Join(err, server.Close()))
		}
		return nil
	}
}
