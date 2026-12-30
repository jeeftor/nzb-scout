// Package config loads and validates nzb-scout's configuration.
package config

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/jeeftor/nzb-scout/internal/download"
)

const defaultPath = "/config/config.yaml"

//go:embed config.example.yaml
var example []byte

// Options contains command-line overrides and the first-serve creation policy.
type Options struct {
	ConfigPath string
	Listen     string
	LogLevel   string
	Create     bool
}

// ValidationError reports invalid configuration without including secret values.
type ValidationError struct {
	Err error
}

func (e *ValidationError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the configuration problems.
func (e *ValidationError) Unwrap() error {
	return e.Err
}

// Config is the validated settings used by the application.
type Config struct {
	Server                Server     `yaml:"server"`
	DataDir               string     `yaml:"data_dir"`
	HeaderArchiveDir      string     `yaml:"header_archive_dir"`
	HeaderArchiveSchedule string     `yaml:"header_archive_schedule"`
	HeaderArchiveTime     string     `yaml:"header_archive_schedule_time"`
	HeaderArchiveTimezone string     `yaml:"header_archive_schedule_timezone"`
	HeaderArchiveWeekday  string     `yaml:"header_archive_schedule_weekday"`
	HeaderIndexAutoImport bool       `yaml:"header_index_auto_import"`
	Log                   Log        `yaml:"log"`
	DownloadClient        string     `yaml:"download_client"`
	SABnzbd               SABnzbd    `yaml:"sabnzbd"`
	NZBGet                NZBGet     `yaml:"nzbget"`
	Easynews              Easynews   `yaml:"easynews"`
	NZBKing               NZBKing    `yaml:"nzbking"`
	Abook                 Abook      `yaml:"abook"`
	Providers             []Provider `yaml:"providers"`
	Engines               []Engine   `yaml:"engines"`
	Search                Search     `yaml:"search"`
	Check                 Check      `yaml:"check"`
	History               History    `yaml:"history"`

	FilePath string   `yaml:"-"`
	Warnings []string `yaml:"-"`
	sources  map[string]string
}

// Server configures the HTTP listener and reverse proxy attribution.
type Server struct {
	Listen             string   `yaml:"listen"`
	BaseURL            string   `yaml:"base_url"`
	SetupKey           string   `yaml:"setup_key" secret:"true"`
	TrustedUserHeaders []string `yaml:"trusted_user_headers"`
}

// Log configures structured logging.
type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// SABnzbd configures the downstream downloader.
type SABnzbd struct {
	URL                   string        `yaml:"url"`
	APIKey                string        `yaml:"api_key" secret:"true"`
	Category              string        `yaml:"category"`
	VisibleCategories     []string      `yaml:"visible_categories"`
	AbookCategoryMappings []string      `yaml:"abook_category_mappings"`
	Priority              int           `yaml:"priority"`
	Timeout               time.Duration `yaml:"timeout"`
}

// NZBGet configures the alternative download client.
type NZBGet struct {
	URL                   string        `yaml:"url"`
	Username              string        `yaml:"username" secret:"true"`
	Password              string        `yaml:"password" secret:"true"`
	Category              string        `yaml:"category"`
	VisibleCategories     []string      `yaml:"visible_categories"`
	AbookCategoryMappings []string      `yaml:"abook_category_mappings"`
	Priority              int           `yaml:"priority"`
	Timeout               time.Duration `yaml:"timeout"`
}

// Downloads holds the send defaults of the active download client.
type Downloads struct {
	Kind                  download.Kind
	Category              string
	VisibleCategories     []string
	AbookCategoryMappings []string
	Priority              int
}

// Downloads returns the send defaults for the selected download client.
func (cfg *Config) Downloads() Downloads {
	if download.Kind(cfg.DownloadClient) == download.NZBGet {
		client := cfg.NZBGet
		return Downloads{download.NZBGet, client.Category, client.VisibleCategories, client.AbookCategoryMappings, client.Priority}
	}
	client := cfg.SABnzbd
	return Downloads{download.SABnzbd, client.Category, client.VisibleCategories, client.AbookCategoryMappings, client.Priority}
}

// Easynews configures the authenticated Easynews index.
type Easynews struct {
	Username string `yaml:"username" secret:"true"`
	Password string `yaml:"password" secret:"true"`
}

// NZBKing configures the authenticated NZBKing index.
type NZBKing struct {
	Username string `yaml:"username" secret:"true"`
	Password string `yaml:"password" secret:"true"`
}

// Abook configures the read-only abook.link catalogue.
type Abook struct {
	APIKey string `yaml:"api_key" secret:"true"`
}

// Provider configures an NNTP server.
type Provider struct {
	Name        string `yaml:"name"`
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	TLS         bool   `yaml:"tls"`
	Username    string `yaml:"username" secret:"true"`
	Password    string `yaml:"password" secret:"true"`
	Connections int    `yaml:"connections"`

	DisabledReason string `yaml:"-"`
}

// Engine configures a search adapter and its optional direct NNTP settings.
type Engine struct {
	Name           string        `yaml:"name"`
	Enabled        bool          `yaml:"enabled"`
	Stage          string        `yaml:"stage"`
	Timeout        time.Duration `yaml:"timeout"`
	Provider       string        `yaml:"provider,omitempty"`
	Groups         []string      `yaml:"groups"`
	HoursBack      int           `yaml:"hours_back,omitempty"`
	HoursForward   int           `yaml:"hours_forward,omitempty"`
	Step           int           `yaml:"step,omitempty"`
	Connections    int           `yaml:"connections,omitempty"`
	FirstGroupOnly bool          `yaml:"first_group_only"`

	DisabledReason string `yaml:"-"`
}

// StageOrder returns the engine's execution stage, with the original order for a zero-value Stage.
func (engine Engine) StageOrder() int {
	switch engine.Stage {
	case "first":
		return 0
	case "next":
		return 1
	case "last":
		return 2
	}
	switch engine.Name {
	case "easynews":
		return 1
	case "directsearch":
		return 2
	default:
		return 0
	}
}

// Search defines the concurrency and first-hit defaults.
type Search struct {
	Concurrency int  `yaml:"concurrency"`
	FirstHit    bool `yaml:"first_hit"`
}

// Check configures the article completeness check.
type Check struct {
	SamplePct float64  `yaml:"sample_pct"`
	SampleMin int      `yaml:"sample_min"`
	Providers []string `yaml:"providers"`
}

// History configures cleanup of old jobs and their cached NZBs.
type History struct {
	Retention time.Duration `yaml:"retention"`
}

// Example returns the embedded configuration template, without runtime overrides.
func Example() []byte {
	return bytes.Clone(example)
}

// Load applies defaults, file, environment and flag values and validates them.
func Load(options Options) (*Config, error) {
	path := options.ConfigPath
	if path == "" {
		path = os.Getenv("NZBSCOUT_CONFIG")
	}
	if path == "" {
		path = defaultPath
	}

	data, err := os.ReadFile(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	cfg, err := loadValues(data, path, options)
	if err != nil {
		return nil, err
	}
	if missing && options.Create {
		err = createExample(path)
		if err != nil {
			var linkError *os.LinkError
			if errors.As(err, &linkError) && errors.Is(err, fs.ErrExist) {
				if _, statErr := os.Stat(path); statErr == nil {
					// Another writer published its config first.
					options.Create = false
					return Load(options)
				}
			}
			return nil, fmt.Errorf("create config %q as UID %d/GID %d: %w (make its directory writable by this UID/GID or change the configured path)",
				path, os.Getuid(), os.Getgid(), err)
		}
	}
	return cfg, nil
}

func defaultConfig() (*Config, error) {
	cfg := &Config{sources: make(map[string]string)}
	if err := yaml.Unmarshal(example, cfg); err != nil {
		return nil, fmt.Errorf("decode embedded configuration: %w", err)
	}
	return cfg, nil
}

func loadValues(data []byte, path string, options Options) (*Config, error) {
	cfg, err := defaultConfig()
	if err != nil {
		return nil, err
	}
	cfg.FilePath = path
	if err := cfg.readFile(data); err != nil {
		return nil, &ValidationError{Err: err}
	}

	envErr := cfg.applyEnvironment()
	if options.Listen != "" {
		cfg.Server.Listen = options.Listen
		cfg.sources["server.listen"] = "flag"
	}
	if options.LogLevel != "" {
		cfg.Log.Level = options.LogLevel
		cfg.sources["log.level"] = "flag"
	}
	if invalid := errors.Join(envErr, cfg.validate()); invalid != nil {
		return nil, &ValidationError{Err: invalid}
	}
	return cfg, nil
}

func createExample(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".nzb-scout-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(example)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	// Linking publishes a complete file and fails if the destination already exists.
	return os.Link(file.Name(), path)
}

func (cfg *Config) readFile(data []byte) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return fmt.Errorf("line %d: expected one YAML document", extra.Line)
	}
	if len(document.Content) == 0 {
		return nil
	}
	return applyFile(document.Content[0], cfg, cfg.sources)
}
