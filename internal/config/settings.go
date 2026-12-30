package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/download"
)

// ErrLocked means the deployment, environment, or command line controls a setting.
var ErrLocked = errors.New("configuration is locked")

// abookMappingsPath is the board mapping setting of the active download client.
func (editor *Editor) abookMappingsPath() string {
	return string(editor.active.Downloads().Kind) + ".abook_category_mappings"
}

// SettingsField describes the active value and any saved replacement for a setting.
type SettingsField struct {
	Value      any    `json:"value,omitempty"`
	Source     string `json:"source"`
	Editable   bool   `json:"editable"`
	Set        *bool  `json:"set,omitempty"`
	Pending    any    `json:"pending,omitempty"`
	PendingSet *bool  `json:"pendingSet,omitempty"`
	Reason     string `json:"reason,omitempty"`
	EnvVar     string `json:"envVar,omitempty"`
	EnvFileVar string `json:"envFileVar,omitempty"`
}

// SettingsView is the browser-safe view of active and saved configuration.
type SettingsView struct {
	Fields          map[string]SettingsField `json:"fields"`
	RestartRequired bool                     `json:"restartRequired"`
	SetupEnabled    bool                     `json:"setupEnabled,omitempty"`
	ReadOnly        bool                     `json:"readOnly,omitempty"`
}

// Editor validates and saves settings. Board mappings apply immediately.
type Editor struct {
	active  *Config
	options Options
	mu      sync.Mutex
}

// NewEditor creates a settings editor for the configuration currently in use.
func NewEditor(active *Config, options Options) *Editor {
	return &Editor{active: active, options: options}
}

// View returns the active settings and any changes saved for the next restart.
func (editor *Editor) View() (SettingsView, error) {
	return editor.view(false)
}

// SetupView returns the write-only connection setup fields for an authenticated caller.
func (editor *Editor) SetupView() (SettingsView, error) {
	return editor.view(true)
}

func (editor *Editor) view(forSetup bool) (SettingsView, error) {
	editor.mu.Lock()
	defer editor.mu.Unlock()
	_, saved, info, err := editor.readSaved()
	if err != nil {
		return SettingsView{}, err
	}
	inPlace := info.Mode().IsRegular() && isFileMount(editor.active.FilePath)
	return viewSettings(editor.active, saved, editor.readOnly(info, inPlace), forSetup), nil
}

// Patch modifies only the supplied editable fields and atomically replaces the saved YAML.
func (editor *Editor) Patch(patch map[string]any) (SettingsView, error) {
	return editor.patch(patch, false)
}

// PatchSetup saves settings submitted by an authenticated connection setup caller.
func (editor *Editor) PatchSetup(patch map[string]any) (SettingsView, error) {
	return editor.patch(patch, true)
}

// SavedSABnzbd loads the validated SABnzbd connection as it will be used after restart.
func (editor *Editor) SavedSABnzbd() (SABnzbd, error) {
	return editor.PreviewSABnzbd(nil, nil)
}

// PreviewSABnzbd overlays draft connection values without saving them.
func (editor *Editor) PreviewSABnzbd(address, apiKey *string) (SABnzbd, error) {
	editor.mu.Lock()
	defer editor.mu.Unlock()
	_, saved, info, err := editor.readSaved()
	if err != nil {
		return SABnzbd{}, err
	}
	connection := saved.SABnzbd
	changedAddress := address != nil && *address != connection.URL
	if !changedAddress && apiKey == nil {
		return connection, nil
	}
	inPlace := info.Mode().IsRegular() && isFileMount(editor.active.FilePath)
	view := viewSettings(editor.active, saved, editor.readOnly(info, inPlace), true)
	if (changedAddress && !view.Fields["sabnzbd.url"].Editable) ||
		(apiKey != nil && !view.Fields["sabnzbd.api_key"].Editable) {
		return SABnzbd{}, ErrLocked
	}
	if changedAddress {
		if !isHTTPURL(*address) {
			return SABnzbd{}, settingError("", "Enter a valid HTTP or HTTPS SABnzbd address.")
		}
		connection.URL = *address
		// The saved credential belongs to the saved endpoint.
		connection.APIKey = ""
	}
	if apiKey != nil {
		connection.APIKey = *apiKey
	}
	return connection, nil
}

// SavedNZBGet loads the validated NZBGet connection as it will be used after restart.
func (editor *Editor) SavedNZBGet() (NZBGet, error) {
	return editor.PreviewNZBGet(nil, nil, nil)
}

// PreviewNZBGet overlays draft connection values without saving them.
func (editor *Editor) PreviewNZBGet(address, username, password *string) (NZBGet, error) {
	editor.mu.Lock()
	defer editor.mu.Unlock()
	_, saved, info, err := editor.readSaved()
	if err != nil {
		return NZBGet{}, err
	}
	connection := saved.NZBGet
	changedAddress := address != nil && *address != connection.URL
	if !changedAddress && username == nil && password == nil {
		return connection, nil
	}
	inPlace := info.Mode().IsRegular() && isFileMount(editor.active.FilePath)
	view := viewSettings(editor.active, saved, editor.readOnly(info, inPlace), true)
	if (changedAddress && !view.Fields["nzbget.url"].Editable) ||
		(username != nil && !view.Fields["nzbget.username"].Editable) ||
		(password != nil && !view.Fields["nzbget.password"].Editable) {
		return NZBGet{}, ErrLocked
	}
	if changedAddress {
		if !isHTTPURL(*address) {
			return NZBGet{}, settingError("", "Enter a valid HTTP or HTTPS NZBGet address.")
		}
		connection.URL = *address
		// The saved credentials belong to the saved endpoint.
		connection.Username, connection.Password = "", ""
	}
	if username != nil {
		connection.Username = *username
	}
	if password != nil {
		connection.Password = *password
	}
	return connection, nil
}

// RememberAbookCategory updates one board mapping while preserving rules for other boards.
func (editor *Editor) RememberAbookCategory(board, category string) error {
	path := editor.abookMappingsPath()
	if !domain.ValidSourceBoard(board) || !validSABCategory(category) {
		return settingError(path, "choose a valid board and category")
	}
	_, err := editor.edit(false, func(saved *Config) map[string]any {
		section := string(editor.active.Downloads().Kind)
		current := saved.SABnzbd.AbookCategoryMappings
		if editor.active.Downloads().Kind == download.NZBGet {
			current = saved.NZBGet.AbookCategoryMappings
		}
		mappings := slices.Clone(current)
		prefix := board + "="
		rule := prefix + category
		index := slices.IndexFunc(mappings, func(mapping string) bool {
			return strings.HasPrefix(mapping, prefix)
		})
		if index < 0 {
			mappings = append(mappings, rule)
		} else {
			mappings[index] = rule
		}
		return map[string]any{section: map[string]any{"abook_category_mappings": mappings}}
	})
	return err
}

// AbookCategoryMappings returns the current rules and whether settings can edit them.
func (editor *Editor) AbookCategoryMappings() ([]string, bool, error) {
	view, err := editor.View()
	if err != nil {
		return nil, false, err
	}
	field := view.Fields[editor.abookMappingsPath()]
	mappings, _ := field.Value.([]string)
	return mappings, field.Editable, nil
}

func (editor *Editor) patch(patch map[string]any, forSetup bool) (SettingsView, error) {
	return editor.edit(forSetup, func(*Config) map[string]any { return patch })
}

func (editor *Editor) edit(forSetup bool, change func(*Config) map[string]any) (SettingsView, error) {
	editor.mu.Lock()
	defer editor.mu.Unlock()
	original, saved, info, err := editor.readSaved()
	if err != nil {
		return SettingsView{}, err
	}
	path := editor.active.FilePath
	inPlace := info.Mode().IsRegular() && isFileMount(path)
	if editor.readOnly(info, inPlace) {
		return SettingsView{}, fmt.Errorf("%w: the config file is read-only", ErrLocked)
	}

	patch := change(saved)
	patchJSON, err := json.Marshal(patch)
	if err != nil || patch == nil {
		return SettingsView{}, settingError("", "expected a settings object")
	}
	var changes yaml.Node
	if err := yaml.Unmarshal(patchJSON, &changes); err != nil {
		return SettingsView{}, settingError("", "could not read the settings object")
	}
	var file yaml.Node
	if err := yaml.Unmarshal(original, &file); err != nil {
		return SettingsView{}, settingError("", "could not read the config file")
	}
	if len(file.Content) == 0 {
		file = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}

	fields := settingFields(saved, forSetup)
	activeFields := settingFields(editor.active, forSetup)
	for path, current := range fields {
		if active, exists := activeFields[path]; exists && current.reason == "" {
			current.reason = active.reason
			fields[path] = current
		}
	}
	// Disconnect YAML aliases so editing an anchor cannot change another setting.
	copy := detachAliases(file.Content[0])
	file.Content[0] = &copy
	edited := false
	if err := applySettings(file.Content[0], changes.Content[0], "", fields, forSetup, &edited); err != nil {
		return SettingsView{}, err
	}
	if !edited {
		return viewSettings(editor.active, saved, false, forSetup), nil
	}
	var output bytes.Buffer
	encoder := yaml.NewEncoder(&output)
	encoder.SetIndent(2)
	if err := errors.Join(encoder.Encode(&file), encoder.Close()); err != nil {
		return SettingsView{}, errors.New("could not encode the settings file")
	}
	candidate, err := loadValues(output.Bytes(), editor.active.FilePath, editor.options)
	if err != nil {
		return SettingsView{}, err
	}
	if forSetup && saved.SABnzbd.APIKey != "" && candidate.SABnzbd.URL != saved.SABnzbd.URL {
		sabChange := mappingValue(changes.Content[0], "sabnzbd")
		if sabChange == nil || mappingValue(sabChange, "api_key") == nil {
			return SettingsView{}, settingError("", "Enter the API key for the new SABnzbd address or explicitly clear the saved key.")
		}
	}
	if forSetup && saved.NZBGet.Password != "" && candidate.NZBGet.URL != saved.NZBGet.URL {
		change := mappingValue(changes.Content[0], "nzbget")
		if change == nil || mappingValue(change, "password") == nil {
			return SettingsView{}, settingError("", "Enter the password for the new NZBGet address or explicitly clear the saved password.")
		}
	}
	mode := info.Mode().Perm()
	if forSetup && writesCredential(fields, candidate) {
		mode &= 0o700
	}
	save := saveSettings
	if inPlace {
		save = saveMountedSettings
	}
	if err := save(path, info, original, output.Bytes(), mode); err != nil {
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
			return SettingsView{}, fmt.Errorf("%w: the config file is read-only", ErrLocked)
		}
		return SettingsView{}, fmt.Errorf("save settings: %w", err)
	}
	return viewSettings(editor.active, candidate, false, forSetup), nil
}

func writesCredential(previous map[string]setting, candidate *Config) bool {
	written := false
	walkFields(reflect.ValueOf(candidate).Elem(), "", func(item field) {
		if !item.secret || candidate.sources[item.path] != "file" || item.value.IsZero() {
			return
		}
		before, exists := previous[item.path]
		written = written || !exists || item.value.String() != before.value.String()
	})
	return written
}

func (editor *Editor) readSaved() ([]byte, *Config, fs.FileInfo, error) {
	path := editor.active.FilePath
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("inspect config file: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("read config file: %w", err)
	}
	saved, err := loadValues(data, path, editor.options)
	return data, saved, info, err
}

func (editor *Editor) readOnly(info fs.FileInfo, inPlace bool) bool {
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o222 == 0 {
		return true
	}
	if !inPlace {
		dir, err := os.Stat(filepath.Dir(editor.active.FilePath))
		if err != nil || dir.Mode().Perm()&0o222 == 0 {
			return true
		}
	}
	// Opening without truncation detects read-only mounts with writable mode bits.
	file, err := os.OpenFile(editor.active.FilePath, os.O_WRONLY, 0)
	if err != nil {
		return true
	}
	return file.Close() != nil
}

type setting struct {
	field
	source string
	reason string
}

func settingFields(cfg *Config, forSetup bool) map[string]setting {
	fields := make(map[string]setting)
	walkFields(reflect.ValueOf(cfg).Elem(), "", func(item field) {
		fields[item.path] = newSetting(item, cfg.sources[item.path], forSetup)
	})
	if forSetup {
		lockDestination(fields, "sabnzbd", []string{"api_key"}, "url")
		lockDestination(fields, "nzbget", []string{"username", "password"}, "url")
		for _, provider := range cfg.Providers {
			lockDestination(fields, fieldPath("providers", provider.Name), []string{"username", "password"}, "host", "port", "tls")
		}
	}
	return fields
}

func newSetting(item field, source string, forSetup bool) setting {
	if source == "" {
		source = "default"
	}
	return setting{field: item, source: source, reason: lockReason(item, source, forSetup)}
}

func lockDestination(fields map[string]setting, path string, credentials []string, destinations ...string) {
	for _, credential := range credentials {
		source := fields[fieldPath(path, credential)].source
		if source != "env" && source != "env-file" && source != "flag" {
			continue
		}
		for _, destination := range destinations {
			key := fieldPath(path, destination)
			setting := fields[key]
			if setting.reason == "" {
				setting.reason = "The deployment controls credentials for this connection."
				fields[key] = setting
			}
		}
		return
	}
}

func lockReason(item field, source string, forSetup bool) string {
	switch {
	case source == "flag":
		return "Set by a command-line flag."
	case source == "env" || source == "env-file":
		return "Set by the deployment environment."
	case forSetup && setupEditable(item.path):
		return ""
	case item.secret:
		return "Manage credentials through the deployment environment or YAML."
	case strings.HasSuffix(item.path, ".name"):
		return "This name identifies the configuration entry."
	case item.path == "data_dir" || item.path == "header_archive_dir" || item.path == "sabnzbd.url" || item.path == "nzbget.url" || strings.HasPrefix(item.path, "server."):
		return "Manage this setting through the deployment environment or YAML."
	case strings.HasPrefix(item.path, "providers."):
		_, key, _ := strings.Cut(strings.TrimPrefix(item.path, "providers."), ".")
		switch key {
		case "host", "port", "tls":
			return "Manage provider destinations through the deployment environment or YAML."
		}
	}
	return ""
}

func setupEditable(path string) bool {
	switch path {
	case "sabnzbd.url", "sabnzbd.api_key", "nzbget.url", "nzbget.username", "nzbget.password", "easynews.username", "easynews.password", "nzbking.username", "nzbking.password", "abook.api_key":
		return true
	}
	if fields, ok := strings.CutPrefix(path, "providers."); ok {
		_, key, _ := strings.Cut(fields, ".")
		switch key {
		case "host", "port", "tls", "connections", "username", "password":
			return true
		}
	}
	return false
}

func describeSetting(setting setting) SettingsField {
	field := SettingsField{Source: setting.source, Reason: setting.reason}
	if !strings.HasSuffix(setting.path, ".name") {
		field.EnvVar = envName(setting.path)
		if setting.secret {
			field.EnvFileVar = field.EnvVar + "_FILE"
		}
	}
	return field
}

func viewSettings(active, saved *Config, readOnly, forSetup bool) SettingsView {
	activeFields, savedFields := settingFields(active, forSetup), settingFields(saved, forSetup)
	view := SettingsView{
		Fields:       make(map[string]SettingsField, len(activeFields)),
		SetupEnabled: active.Server.SetupKey != "",
		ReadOnly:     readOnly,
		RestartRequired: !slices.EqualFunc(active.Engines, saved.Engines, func(left, right Engine) bool { return left.Name == right.Name }) ||
			!slices.EqualFunc(active.Providers, saved.Providers, func(left, right Provider) bool { return left.Name == right.Name }),
	}
	for path, current := range activeFields {
		pending, exists := savedFields[path]
		if path == string(active.Downloads().Kind)+".abook_category_mappings" && exists && current.reason == "" {
			current = pending
		}
		field := describeSetting(current)
		if exists && field.Reason == "" {
			field.Reason = pending.reason
		}
		if readOnly {
			field.Reason = "The config file is read-only."
		}
		field.Editable = field.Reason == ""
		changed := !exists || !reflect.DeepEqual(current.value.Interface(), pending.value.Interface())
		view.RestartRequired = view.RestartRequired || changed
		if current.secret {
			set := !current.value.IsZero()
			field.Set = &set
			if forSetup && exists && changed {
				pendingSet := !pending.value.IsZero()
				field.PendingSet = &pendingSet
			}
		} else {
			field.Value = publicSettingValue(current.value)
			if exists && changed {
				field.Pending = publicSettingValue(pending.value)
			}
		}
		view.Fields[path] = field
	}
	if forSetup {
		for path, pending := range savedFields {
			if _, exists := activeFields[path]; exists {
				continue
			}
			field := describeSetting(pending)
			if readOnly {
				field.Reason = "The config file is read-only."
			}
			field.Editable = field.Reason == ""
			if pending.secret {
				set, pendingSet := false, !pending.value.IsZero()
				field.Set, field.PendingSet = &set, &pendingSet
			} else {
				field.Pending = publicSettingValue(pending.value)
			}
			view.Fields[path] = field
		}
	}
	return view
}

func publicSettingValue(value reflect.Value) any {
	switch item := value.Interface().(type) {
	case time.Duration:
		return item.String()
	case []string:
		return append([]string{}, item...)
	default:
		return item
	}
}

func settingError(path, problem string) error {
	if path != "" {
		problem = fmt.Sprintf("%s: %s", path, problem)
	}
	return &ValidationError{Err: errors.New(problem)}
}

func applySettings(file, patch *yaml.Node, path string, fields map[string]setting, forSetup bool, edited *bool) error {
	if patch.Kind != yaml.MappingNode || file.Kind != yaml.MappingNode {
		return settingError(path, "expected a settings object")
	}
	for i := 0; i < len(patch.Content); i += 2 {
		key, value := patch.Content[i].Value, patch.Content[i+1]
		if path != "" && key == "name" && (strings.HasPrefix(path, "providers.") || strings.HasPrefix(path, "engines.")) {
			continue
		}
		nested := fieldPath(path, key)
		if strings.ContainsRune(key, '.') || key == "" {
			return settingError(nested, "unknown setting")
		}
		if path == "" && (key == "providers" || key == "engines") {
			if err := applyNamedSettings(file, value, key, fields, forSetup, edited); err != nil {
				return err
			}
			continue
		}
		if editable, exists := fields[nested]; exists {
			if editable.reason != "" {
				return fmt.Errorf("%w: %s: %s", ErrLocked, nested, editable.reason)
			}
			if !matchesSettingKind(editable.value, value) {
				return settingError(nested, "invalid setting value")
			}
			saved := ensureMappingValue(file, key, yaml.Node{})
			value.Style &^= yaml.FlowStyle
			value.LineComment, value.HeadComment, value.FootComment = saved.LineComment, saved.HeadComment, saved.FootComment
			*saved = *value
			*edited = true
			continue
		}
		known := false
		for field := range fields {
			if strings.HasPrefix(field, nested+".") {
				known = true
				break
			}
		}
		if !known {
			return settingError(nested, "unknown setting")
		}
		saved := ensureMappingValue(file, key, yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
		if err := applySettings(saved, value, nested, fields, forSetup, edited); err != nil {
			return err
		}
	}
	return nil
}

func applyNamedSettings(file, patch *yaml.Node, name string, fields map[string]setting, forSetup bool, edited *bool) error {
	if patch.Kind != yaml.SequenceNode {
		return settingError(name, "expected a list of named settings")
	}
	if len(patch.Content) == 0 {
		return nil
	}
	saved := mappingValue(file, name)
	if saved == nil {
		defaults, err := defaultConfig()
		if err != nil {
			return err
		}
		// Providing a named list replaces the default list, so keep other default
		// entries by name. Their individual values still inherit their defaults.
		saved = ensureMappingValue(file, name, yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"})
		if name == "providers" {
			for _, provider := range defaults.Providers {
				saved.Content = append(saved.Content, namedEntry(provider.Name))
			}
		} else {
			for _, engine := range defaults.Engines {
				saved.Content = append(saved.Content, namedEntry(engine.Name))
			}
		}
	}
	seen := make(map[string]bool)
	for _, item := range patch.Content {
		if item.Kind != yaml.MappingNode {
			return settingError(name, "expected a named settings object")
		}
		key := mappingValue(item, "name")
		if key == nil || key.Tag != "!!str" || key.Value == "" {
			return settingError(name, "each item requires a name")
		}
		path := fieldPath(name, key.Value)
		if _, exists := fields[path+".name"]; !exists {
			if !forSetup || name != "providers" {
				return settingError(path, "unknown named setting")
			}
			if !validProviderName(key.Value) {
				return settingError(name, "provider names must use letters, digits, underscores or hyphens")
			}
			walkFields(reflect.ValueOf(defaultProvider(key.Value)), path, func(item field) {
				fields[item.path] = newSetting(item, "", forSetup)
			})
		}
		if seen[key.Value] {
			return settingError(path, "repeated named setting")
		}
		seen[key.Value] = true
		var entry *yaml.Node
		for _, current := range saved.Content {
			if nodeValue(current, "name") == key.Value {
				entry = current
				break
			}
		}
		if entry == nil {
			// A provider may only exist through its environment overrides.
			entry = namedEntry(key.Value)
			saved.Content = append(saved.Content, entry)
		}
		if err := applySettings(entry, item, path, fields, forSetup, edited); err != nil {
			return err
		}
	}
	return nil
}

func matchesSettingKind(expected reflect.Value, value *yaml.Node) bool {
	if expected.Type() == durationType {
		return value.Tag == "!!str"
	}
	switch expected.Kind() {
	case reflect.String:
		return value.Tag == "!!str"
	case reflect.Bool:
		return value.Tag == "!!bool"
	case reflect.Int:
		return value.Tag == "!!int"
	case reflect.Float64:
		return value.Tag == "!!int" || value.Tag == "!!float"
	case reflect.Slice:
		if value.Kind != yaml.SequenceNode {
			return false
		}
		for _, item := range value.Content {
			if item.Tag != "!!str" {
				return false
			}
		}
		return true
	}
	return false
}

func namedEntry(name string) *yaml.Node {
	entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	ensureMappingValue(entry, "name", yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name})
	return entry
}

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func ensureMappingValue(mapping *yaml.Node, key string, value yaml.Node) *yaml.Node {
	if current := mappingValue(mapping, key); current != nil {
		return current
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &value)
	return &value
}

func detachAliases(node *yaml.Node) yaml.Node {
	if node.Kind == yaml.AliasNode {
		return detachAliases(node.Alias)
	}
	copy := *node
	copy.Anchor = ""
	copy.Content = make([]*yaml.Node, 0, len(node.Content))
	for _, child := range node.Content {
		detached := detachAliases(child)
		copy.Content = append(copy.Content, &detached)
	}
	return copy
}

func saveSettings(path string, info fs.FileInfo, original, output []byte, mode fs.FileMode) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".nzb-scout-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(output)
	if err := errors.Join(writeErr, file.Chmod(mode), file.Close()); err != nil {
		return err
	}
	currentInfo, statErr := os.Lstat(path)
	current, readErr := os.ReadFile(path)
	if statErr != nil || readErr != nil || !os.SameFile(info, currentInfo) ||
		info.Mode() != currentInfo.Mode() || !bytes.Equal(original, current) {
		return errConfigChanged
	}
	return os.Rename(file.Name(), path)
}
