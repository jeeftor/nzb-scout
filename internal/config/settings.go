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
)

// ErrLocked means the deployment, environment, or command line controls a setting.
var ErrLocked = errors.New("configuration is locked")

// SettingsField describes the active value and any saved replacement for a setting.
type SettingsField struct {
	Value    any    `json:"value,omitempty"`
	Source   string `json:"source"`
	Editable bool   `json:"editable"`
	Set      *bool  `json:"set,omitempty"`
	Pending  any    `json:"pending,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// SettingsView is the browser-safe view of active and saved configuration.
type SettingsView struct {
	Fields          map[string]SettingsField `json:"fields"`
	RestartRequired bool                     `json:"restartRequired"`
}

// Editor validates and saves changes without reloading the active configuration.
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
	editor.mu.Lock()
	defer editor.mu.Unlock()
	_, saved, info, err := editor.readSaved()
	if err != nil {
		return SettingsView{}, err
	}
	return viewSettings(editor.active, saved, editor.readOnly(info)), nil
}

// Patch modifies only the supplied editable fields and atomically replaces the saved YAML.
func (editor *Editor) Patch(patch map[string]any) (SettingsView, error) {
	editor.mu.Lock()
	defer editor.mu.Unlock()
	original, saved, info, err := editor.readSaved()
	if err != nil {
		return SettingsView{}, err
	}
	if editor.readOnly(info) {
		return SettingsView{}, fmt.Errorf("%w: the config file is read-only", ErrLocked)
	}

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

	fields := settingFields(saved)
	activeFields := settingFields(editor.active)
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
	if err := applySettings(file.Content[0], changes.Content[0], "", fields, &edited); err != nil {
		return SettingsView{}, err
	}
	if !edited {
		return viewSettings(editor.active, saved, false), nil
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
	if err := saveSettings(editor.active.FilePath, info, original, output.Bytes()); err != nil {
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
			return SettingsView{}, fmt.Errorf("%w: the config file is read-only", ErrLocked)
		}
		return SettingsView{}, fmt.Errorf("save settings: %w", err)
	}
	return viewSettings(editor.active, candidate, false), nil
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

func (editor *Editor) readOnly(info fs.FileInfo) bool {
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o222 == 0 {
		return true
	}
	dir, err := os.Stat(filepath.Dir(editor.active.FilePath))
	if err != nil || dir.Mode().Perm()&0o222 == 0 {
		return true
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

func settingFields(cfg *Config) map[string]setting {
	fields := make(map[string]setting)
	walkFields(reflect.ValueOf(cfg).Elem(), "", func(item field) {
		source := cfg.sources[item.path]
		if source == "" {
			source = "default"
		}
		fields[item.path] = setting{field: item, source: source, reason: lockReason(item, source)}
	})
	return fields
}

func lockReason(item field, source string) string {
	switch {
	case source == "flag":
		return "Set by a command-line flag."
	case source == "env" || source == "env-file":
		return "Set by the deployment environment."
	case item.secret:
		return "Manage credentials through the deployment environment or YAML."
	case strings.HasSuffix(item.path, ".name"):
		return "This name identifies the configuration entry."
	case item.path == "data_dir" || item.path == "sabnzbd.url" || strings.HasPrefix(item.path, "server."):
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

func viewSettings(active, saved *Config, readOnly bool) SettingsView {
	activeFields, savedFields := settingFields(active), settingFields(saved)
	view := SettingsView{
		Fields: make(map[string]SettingsField, len(activeFields)),
		RestartRequired: !slices.EqualFunc(active.Engines, saved.Engines, func(left, right Engine) bool { return left.Name == right.Name }) ||
			!slices.EqualFunc(active.Providers, saved.Providers, func(left, right Provider) bool { return left.Name == right.Name }),
	}
	for path, current := range activeFields {
		field := SettingsField{Source: current.source, Reason: current.reason}
		if readOnly {
			field.Reason = "The config file is read-only."
		}
		field.Editable = field.Reason == ""
		pending, exists := savedFields[path]
		changed := !exists || !reflect.DeepEqual(current.value.Interface(), pending.value.Interface())
		view.RestartRequired = view.RestartRequired || changed
		if current.secret {
			set := !current.value.IsZero()
			field.Set = &set
		} else {
			field.Value = publicSettingValue(current.value)
			if exists && changed {
				field.Pending = publicSettingValue(pending.value)
			}
		}
		view.Fields[path] = field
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

func applySettings(file, patch *yaml.Node, path string, fields map[string]setting, edited *bool) error {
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
			if err := applyNamedSettings(file, value, key, fields, edited); err != nil {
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
		if err := applySettings(saved, value, nested, fields, edited); err != nil {
			return err
		}
	}
	return nil
}

func applyNamedSettings(file, patch *yaml.Node, name string, fields map[string]setting, edited *bool) error {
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
			return settingError(path, "unknown named setting")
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
		if err := applySettings(entry, item, path, fields, edited); err != nil {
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

func saveSettings(path string, info fs.FileInfo, original, output []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".nzb-scout-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(output)
	if err := errors.Join(writeErr, file.Chmod(info.Mode().Perm()), file.Close()); err != nil {
		return err
	}
	currentInfo, statErr := os.Lstat(path)
	current, readErr := os.ReadFile(path)
	if statErr != nil || readErr != nil || !os.SameFile(info, currentInfo) ||
		info.Mode() != currentInfo.Mode() || !bytes.Equal(original, current) {
		return fmt.Errorf("%w: the config file changed while saving. Reload Settings and try again.", ErrLocked)
	}
	return os.Rename(file.Name(), path)
}
