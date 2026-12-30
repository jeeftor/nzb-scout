package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // The scratch image does not ship zoneinfo files.

	"github.com/jeeftor/nzb-scout/internal/api"
	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/spf13/cobra"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

// Run runs the nzb-scout CLI and returns its process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	command := newCommand(stdout)
	command.SetArgs(args)
	command.SetOut(stdout)
	command.SetErr(stderr)
	err := command.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	fmt.Fprintln(stderr, err)
	var validationError *config.ValidationError
	if errors.As(err, &validationError) {
		return 2
	}
	return 1
}

func newCommand(stdout io.Writer) *cobra.Command {
	var options config.Options
	serve := func(cmd *cobra.Command, _ []string) error {
		serveOptions := options
		serveOptions.Create = true
		return runServer(cmd.Context(), serveOptions, stdout)
	}
	root := &cobra.Command{
		Use:           "nzb-scout",
		Short:         "Find Usenet posts and hand NZBs to SABnzbd or NZBGet",
		Args:          cobra.NoArgs,
		RunE:          serve,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().StringVar(&options.ConfigPath, "config", "", "configuration file")
	root.PersistentFlags().StringVar(&options.Listen, "listen", "", "HTTP listen address")
	root.PersistentFlags().StringVar(&options.LogLevel, "log-level", "", "minimum log level")
	root.AddCommand(&cobra.Command{Use: "serve", Short: "Run the HTTP server", Args: cobra.NoArgs, RunE: serve})

	configuration := &cobra.Command{Use: "config", Short: "Inspect configuration"}
	configuration.AddCommand(
		&cobra.Command{Use: "validate", Short: "Validate configuration", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := config.Load(options); err != nil {
				return err
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "Configuration is valid.")
			return err
		}},
		&cobra.Command{Use: "print", Short: "Print redacted configuration with sources", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(options)
			if err != nil {
				return err
			}
			content, err := cfg.Print()
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(content)
			return err
		}},
		&cobra.Command{Use: "example", Short: "Print the example configuration", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := cmd.OutOrStdout().Write(config.Example())
			return err
		}},
	)
	root.AddCommand(configuration)

	var healthURL string
	healthcheck := &cobra.Command{Use: "healthcheck", Short: "Check HTTP liveness", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return checkHealth(cmd.Context(), healthURL)
	}}
	healthcheck.Flags().StringVar(&healthURL, "url", "http://127.0.0.1:8080/healthz", "liveness URL")
	root.AddCommand(healthcheck)
	root.AddCommand(&cobra.Command{Use: "version", Short: "Print version information", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		info := buildInfo()
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "nzb-scout %s (commit %s, built %s)\n", info.Version, info.Commit, info.BuildDate)
		return err
	}})
	return root
}

func buildInfo() api.VersionInfo {
	return api.VersionInfo{Version: version, Commit: commit, BuildDate: buildDate}
}

func checkHealth(ctx context.Context, healthURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return errors.New("healthcheck URL is invalid")
	}
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Do(req)
	if err != nil {
		return errors.New("healthcheck could not reach the liveness endpoint")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck received HTTP %d", response.StatusCode)
	}
	return nil
}
