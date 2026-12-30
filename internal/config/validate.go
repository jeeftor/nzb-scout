package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/download"
)

func validSABCategory(category string) bool {
	return category != "*" && strings.TrimSpace(category) != "" && len(category) <= 128 &&
		utf8.ValidString(category) && !strings.ContainsFunc(category, unicode.IsControl)
}

func validProviderName(name string) bool {
	if name == "" {
		return false
	}
	for _, letter := range name {
		if !(letter >= 'a' && letter <= 'z' || letter >= 'A' && letter <= 'Z' ||
			letter >= '0' && letter <= '9' || letter == '-' || letter == '_') {
			return false
		}
	}
	return true
}

func portInRange(port string) bool {
	_, err := strconv.ParseUint(port, 10, 16)
	return err == nil
}

func isHTTPURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	if port := parsed.Port(); port != "" && (!portInRange(port) || port == "0") {
		return false
	}
	return parsed.User == nil && !parsed.ForceQuery && parsed.RawQuery == "" && !strings.Contains(raw, "#")
}

func (cfg *Config) validate() error {
	var problems []error
	check := func(valid bool, message string, args ...any) {
		if !valid {
			problems = append(problems, fmt.Errorf(message, args...))
		}
	}
	_, port, listenErr := net.SplitHostPort(cfg.Server.Listen)
	check(listenErr == nil && portInRange(port), "server.listen must be a host and port, such as :8080")
	check(cfg.Server.BaseURL == "" || isHTTPURL(cfg.Server.BaseURL), "server.base_url must be an HTTP or HTTPS URL")
	check(strings.TrimSpace(cfg.DataDir) != "", "data_dir must not be empty")
	check(cfg.HeaderArchiveDir == "" || filepath.IsAbs(cfg.HeaderArchiveDir), "header_archive_dir must be an absolute path")
	if _, err := cfg.ArchiveSchedule(); err != nil {
		problems = append(problems, err)
	}
	switch cfg.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		check(false, "log.level must be debug, info, warn or error")
	}
	check(cfg.Log.Format == "json" || cfg.Log.Format == "text", "log.format must be json or text")
	switch download.Kind(cfg.DownloadClient) {
	case download.SABnzbd, download.NZBGet:
	default:
		check(false, "download_client must be sabnzbd or nzbget")
	}
	downloader := func(name, address string, timeout time.Duration, visible, mappings []string, priority int) {
		check(isHTTPURL(address), "%s.url must be an HTTP or HTTPS URL", name)
		check(timeout > 0, "%s.timeout must be positive", name)
		for i, category := range visible {
			check(validSABCategory(category),
				"%s.visible_categories[%d] must be a category name of up to 128 bytes, excluding the default wildcard", name, i)
		}
		boardSlugs := make(map[string]bool)
		for i, mapping := range mappings {
			slug, category, found := strings.Cut(mapping, "=")
			check(found && domain.ValidSourceBoard(slug) && validSABCategory(category),
				"%s.abook_category_mappings[%d] must be a forum board slug and a category joined by '='", name, i)
			check(!boardSlugs[slug], "%s.abook_category_mappings[%d] repeats a board slug", name, i)
			boardSlugs[slug] = true
		}
		switch priority {
		case -100, -2, -1, 0, 1, 2:
		default:
			check(false, "%s.priority must be -100, -2, -1, 0, 1 or 2", name)
		}
	}
	downloader("sabnzbd", cfg.SABnzbd.URL, cfg.SABnzbd.Timeout, cfg.SABnzbd.VisibleCategories,
		cfg.SABnzbd.AbookCategoryMappings, cfg.SABnzbd.Priority)
	downloader("nzbget", cfg.NZBGet.URL, cfg.NZBGet.Timeout, cfg.NZBGet.VisibleCategories,
		cfg.NZBGet.AbookCategoryMappings, cfg.NZBGet.Priority)
	check(cfg.Search.Concurrency > 0, "search.concurrency must be positive")
	check(!math.IsNaN(cfg.Check.SamplePct) && cfg.Check.SamplePct >= 0 && cfg.Check.SamplePct <= 100, "check.sample_pct must be between 0 and 100")
	check(cfg.Check.SampleMin >= 0, "check.sample_min must be zero or greater")
	check(cfg.History.Retention > 0, "history.retention must be positive")

	providers := make(map[string]*Provider)
	for i := range cfg.Providers {
		provider := &cfg.Providers[i]
		name := strings.ToLower(provider.Name)
		check(validProviderName(provider.Name), "providers[%d].name must use letters, digits, underscores or hyphens", i)
		check(providers[name] == nil, "duplicate provider name %q", provider.Name)
		providers[name] = provider
		check(provider.Port >= 1 && provider.Port <= 65535, "provider %q port must be between 1 and 65535", provider.Name)
		check(provider.Connections > 0, "provider %q connections must be positive", provider.Name)
		var hint string
		envPrefix := envName(fieldPath("providers", provider.Name))
		switch {
		case strings.TrimSpace(provider.Host) == "":
			provider.DisabledReason = "missing NNTP host"
			hint = " Set " + envPrefix + "_HOST to enable it."
		case provider.Username == "" || provider.Password == "":
			provider.DisabledReason = "missing NNTP credentials"
			hint = " Set " + envPrefix + "_USERNAME and " + envPrefix + "_PASSWORD to enable it."
		}
		if provider.DisabledReason != "" {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("provider %q disabled: %s.%s", provider.Name, provider.DisabledReason, hint))
		}
	}
	checked := make(map[string]bool)
	for _, provider := range cfg.Check.Providers {
		name := strings.ToLower(provider)
		check(providers[name] != nil, "check.providers references unknown provider %q", provider)
		check(!checked[name], "check.providers lists provider %q more than once", provider)
		checked[name] = true
	}

	seen := make(map[string]bool)
	enabled := 0
	for i := range cfg.Engines {
		engine := &cfg.Engines[i]
		check(!seen[engine.Name], "duplicate engine name %q", engine.Name)
		seen[engine.Name] = true
		check(engine.Timeout > 0, "engine %q timeout must be positive", engine.Name)
		check(engine.Stage == "first" || engine.Stage == "next" || engine.Stage == "last", "engines.%s.stage must be first, next, or last", engine.Name)
		var hint string
		switch engine.Name {
		case "nzbindex", "binsearch":
		case "nzbking":
			if cfg.NZBKing.Username == "" || cfg.NZBKing.Password == "" {
				engine.DisabledReason = "missing NZBKing credentials"
				hint = " Set NZBSCOUT_NZBKING_USERNAME and NZBSCOUT_NZBKING_PASSWORD to enable it."
			}
		case "easynews":
			if cfg.Easynews.Username == "" || cfg.Easynews.Password == "" {
				engine.DisabledReason = "missing Easynews credentials"
				hint = " Set NZBSCOUT_EASYNEWS_USERNAME and NZBSCOUT_EASYNEWS_PASSWORD to enable it."
			}
		case "directsearch":
			provider := providers[strings.ToLower(engine.Provider)]
			check(provider != nil, "directsearch references unknown provider %q", engine.Provider)
			check(len(engine.Groups) <= 32, "engines.directsearch.groups can contain at most 32 newsgroups")
			for index, group := range engine.Groups {
				check(group != "" && len(group) <= 255 && utf8.ValidString(group) && !strings.ContainsFunc(group, func(r rune) bool {
					return unicode.IsSpace(r) || unicode.IsControl(r)
				}), "engines.directsearch.groups[%d] must be a valid newsgroup name up to 255 bytes without whitespace or control characters", index)
			}
			check(engine.HoursBack >= 0 && engine.HoursForward >= 0, "directsearch hours_back and hours_forward must be zero or greater")
			check(engine.Step > 0 && engine.Connections > 0, "directsearch step and connections must be positive")
			if provider == nil || provider.DisabledReason != "" {
				engine.DisabledReason = "missing an enabled NNTP provider"
			}
		default:
			check(false, "unknown engine name %q", engine.Name)
			continue
		}
		if engine.Enabled {
			if engine.DisabledReason == "" {
				enabled++
			} else {
				cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("engine %q disabled: %s.%s", engine.Name, engine.DisabledReason, hint))
			}
		}
	}
	if enabled == 0 {
		problems = append(problems, errors.New("at least one search engine must be enabled"))
	}
	return errors.Join(problems...)
}
