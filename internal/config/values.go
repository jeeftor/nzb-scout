package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

var durationType = reflect.TypeFor[time.Duration]()

type field struct {
	value  reflect.Value
	path   string
	secret bool
}

func tagName(member reflect.StructField) string {
	name, _, _ := strings.Cut(member.Tag.Get("yaml"), ",")
	return name
}

func fieldPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func isNamedList(value reflect.Value) bool {
	return value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.Struct
}

func defaultProvider(name string) Provider {
	return Provider{Name: name, Port: 563, TLS: true, Connections: 20}
}

func walkFields(value reflect.Value, path string, visit func(field)) {
	for i := range value.NumField() {
		member := value.Type().Field(i)
		name := tagName(member)
		if name == "" || name == "-" {
			continue
		}
		value := value.Field(i)
		path := fieldPath(path, name)
		switch {
		case value.Kind() == reflect.Struct:
			walkFields(value, path, visit)
		case isNamedList(value):
			for j := range value.Len() {
				item := value.Index(j)
				walkFields(item, fieldPath(path, item.FieldByName("Name").String()), visit)
			}
		default:
			visit(field{value: value, path: path, secret: member.Tag.Get("secret") == "true"})
		}
	}
}

func applyFile(node *yaml.Node, cfg *Config, sources map[string]string) error {
	var problems []error
	applyMapping(node, reflect.ValueOf(cfg).Elem(), "", sources, &problems)
	return errors.Join(problems...)
}

func applyMapping(node *yaml.Node, value reflect.Value, path string, sources map[string]string, problems *[]error) {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	if node.Kind != yaml.MappingNode {
		*problems = append(*problems, fmt.Errorf("line %d, column %d: expected a mapping for %q", node.Line, node.Column, path))
		return
	}
	members := make(map[string]int)
	for i := range value.NumField() {
		if name := tagName(value.Type().Field(i)); name != "" && name != "-" {
			members[name] = i
		}
	}
	seen := make(map[string]bool)
	for i := 0; i < len(node.Content); i += 2 {
		key, child := node.Content[i], node.Content[i+1]
		name := key.Value
		fieldPath := fieldPath(path, name)
		index, exists := members[name]
		if key.Tag != "!!str" || !exists || seen[name] {
			issue := "unknown"
			if seen[name] {
				issue = "duplicate"
			}
			*problems = append(*problems, fmt.Errorf("line %d, column %d: %s config key %q", key.Line, key.Column, issue, fieldPath))
			continue
		}
		seen[name] = true
		target := value.Field(index)
		switch {
		case target.Kind() == reflect.Struct:
			applyMapping(child, target, fieldPath, sources, problems)
		case isNamedList(target):
			applyNamedList(child, target, fieldPath, sources, problems)
		case child.Tag == "!!null":
			*problems = append(*problems, fmt.Errorf("line %d, column %d: %q cannot be null", child.Line, child.Column, fieldPath))
		case fieldPath == "engines.directsearch.groups" && !isStringSequence(child):
			*problems = append(*problems, fmt.Errorf("line %d, column %d: expected a list of strings for %q", child.Line, child.Column, fieldPath))
		default:
			if err := child.Decode(target.Addr().Interface()); err != nil {
				// YAML's type errors can include the supplied scalar.
				*problems = append(*problems, fmt.Errorf("line %d, column %d: invalid value for %q", child.Line, child.Column, fieldPath))
				continue
			}
			sources[fieldPath] = "file"
		}
	}
}

func isStringSequence(node *yaml.Node) bool {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	return node.Kind == yaml.SequenceNode && !slices.ContainsFunc(node.Content, func(item *yaml.Node) bool {
		return item.ShortTag() != "!!str"
	})
}

func applyNamedList(node *yaml.Node, value reflect.Value, path string, sources map[string]string, problems *[]error) {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	if node.Kind != yaml.SequenceNode {
		*problems = append(*problems, fmt.Errorf("line %d, column %d: expected a list for %q", node.Line, node.Column, path))
		return
	}

	defaults := make(map[string]reflect.Value)
	for i := range value.Len() {
		item := value.Index(i)
		defaults[item.FieldByName("Name").String()] = item
	}
	items := reflect.MakeSlice(value.Type(), 0, len(node.Content))
	for _, entry := range node.Content {
		if entry.Kind == yaml.AliasNode {
			entry = entry.Alias
		}
		name := nodeValue(entry, "name")
		item := reflect.New(value.Type().Elem()).Elem()
		if original, ok := defaults[name]; ok {
			item.Set(original)
		} else if path == "providers" {
			item.Set(reflect.ValueOf(defaultProvider(name)))
		}
		applyMapping(entry, item, fieldPath(path, name), sources, problems)
		items = reflect.Append(items, item)
	}
	value.Set(items)
	sources[path] = "file"
}

func nodeValue(node *yaml.Node, key string) string {
	if node.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1].Value
		}
	}
	return ""
}

func envName(path string) string {
	return "NZBSCOUT_" + strings.ToUpper(strings.ReplaceAll(path, ".", "_"))
}

func (cfg *Config) applyEnvironment() error {
	env := make(map[string]bool)
	for _, assignment := range os.Environ() {
		name, _, _ := strings.Cut(assignment, "=")
		if strings.HasPrefix(name, "NZBSCOUT_") {
			env[name] = true
		}
	}
	delete(env, "NZBSCOUT_CONFIG")
	cfg.addEnvProviders(env)

	loader := viper.New()
	loader.AllowEmptyEnv(true)
	var problems []error
	walkFields(reflect.ValueOf(cfg).Elem(), "", func(item field) {
		if strings.HasSuffix(item.path, ".name") {
			return
		}
		name := envName(item.path)
		variable, source := name, "env"
		present := env[name]
		delete(env, name)
		file := name + "_FILE"
		if item.secret && env[file] {
			variable, source = file, "env-file"
			present = true
			delete(env, file)
		}
		if !present {
			return
		}
		if err := loader.BindEnv(item.path, variable); err != nil {
			problems = append(problems, fmt.Errorf("bind environment variable %s: %w", variable, err))
			return
		}
		raw := loader.GetString(item.path)
		if source == "env-file" {
			data, err := os.ReadFile(raw)
			if err != nil {
				problems = append(problems, fmt.Errorf("could not read secret for %s: %w", variable, err))
				return
			}
			raw = strings.TrimSpace(string(data))
		}
		if err := setEnvValue(item.value, raw); err != nil {
			problems = append(problems, fmt.Errorf("invalid value for %s: %s", variable, err))
			return
		}
		cfg.sources[item.path] = source
	})

	unknown := make([]string, 0, len(env))
	for name := range env {
		unknown = append(unknown, name)
	}
	sort.Strings(unknown)
	for _, name := range unknown {
		problems = append(problems, fmt.Errorf("unknown environment variable %s", name))
	}
	return errors.Join(problems...)
}

func (cfg *Config) addEnvProviders(env map[string]bool) {
	existing := make(map[string]bool)
	for _, provider := range cfg.Providers {
		existing[strings.ToUpper(provider.Name)] = true
	}
	var additions []string
	for variable := range env {
		name, ok := strings.CutPrefix(variable, "NZBSCOUT_PROVIDERS_")
		if !ok {
			continue
		}
		name, ok = strings.CutSuffix(name, "_HOST")
		if ok && !existing[name] && validProviderName(name) {
			additions = append(additions, strings.ToLower(name))
		}
	}
	sort.Strings(additions)
	for _, name := range additions {
		cfg.Providers = append(cfg.Providers, defaultProvider(name))
		cfg.sources["providers."+name+".name"] = "env"
	}
}

func setEnvValue(target reflect.Value, raw string) error {
	if target.Type() == durationType {
		value, err := time.ParseDuration(raw)
		if err != nil {
			return errors.New("expected a duration")
		}
		target.SetInt(int64(value))
		return nil
	}
	switch target.Kind() {
	case reflect.String:
		target.SetString(raw)
	case reflect.Bool:
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return errors.New("expected a boolean")
		}
		target.SetBool(value)
	case reflect.Int:
		value, err := strconv.Atoi(raw)
		if err != nil {
			return errors.New("expected an integer")
		}
		target.SetInt(int64(value))
	case reflect.Float64:
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return errors.New("expected a number")
		}
		target.SetFloat(value)
	case reflect.Slice:
		values := []string{}
		if raw != "" {
			values = strings.Split(raw, ",")
			for i, value := range values {
				values[i] = strings.TrimSpace(value)
			}
		}
		target.Set(reflect.ValueOf(values))
	default:
		return errors.New("unsupported setting type")
	}
	return nil
}

// Print returns the effective YAML configuration with sources and masked secrets.
func (cfg *Config) Print() ([]byte, error) {
	var document yaml.Node
	if err := document.Encode(cfg); err != nil {
		return nil, err
	}
	secrets := make(map[string]bool)
	walkFields(reflect.ValueOf(cfg).Elem(), "", func(item field) {
		secrets[item.path] = item.secret
	})
	if err := annotate(&document, "", cfg.sources, secrets); err != nil {
		return nil, err
	}
	var output bytes.Buffer
	encoder := yaml.NewEncoder(&output)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return nil, err
	}
	return output.Bytes(), encoder.Close()
}

func annotate(node *yaml.Node, path string, sources map[string]string, secrets map[string]bool) error {
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		path := fieldPath(path, key.Value)
		if value.Kind == yaml.MappingNode {
			if err := annotate(value, path, sources, secrets); err != nil {
				return err
			}
			continue
		}
		if value.Kind == yaml.SequenceNode && len(value.Content) > 0 && value.Content[0].Kind == yaml.MappingNode {
			for _, entry := range value.Content {
				if err := annotate(entry, fieldPath(path, nodeValue(entry, "name")), sources, secrets); err != nil {
					return err
				}
			}
			continue
		}
		if secrets[path] {
			if err := value.Encode("***"); err != nil {
				return err
			}
		}
		source := sources[path]
		if source == "" {
			source = "default"
		}
		value.LineComment = source
	}
	return nil
}
