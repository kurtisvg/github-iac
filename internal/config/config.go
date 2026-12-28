// Package config loads and validates .github/config.yaml files.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/mergekey"
)

// Disable YAML 1.1 "<<" merge keys so every configured key is explicit in diffs.
var noMergeOpt = yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))

// Config is the validated representation of .github/config.yaml.
type Config struct {
	Version    Version           `yaml:"version"`
	Repository *RepositoryConfig `yaml:"repository,omitempty"`
	Actions    *ActionsConfig    `yaml:"actions,omitempty"`
	Labels     *LabelsConfig     `yaml:"labels,omitempty"`
	Rulesets   *Rulesets         `yaml:"rulesets,omitempty"`
}

// Version is the config schema version (currently only integer 1).
type Version int

// UnmarshalYAML enforces literal integer 1.
func (v *Version) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" || n.Value != "1" {
		return fmt.Errorf("unsupported config version %q; expected integer 1", n.Value)
	}
	*v = 1
	return nil
}

// Bool is a strict YAML 1.2 boolean (true or false only, rejecting YAML 1.1
// string coercions such as "yes" or "off").
type Bool bool

// UnmarshalYAML requires a native YAML 1.2 boolean scalar (true or false).
func (b *Bool) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool" || (n.Value != "true" && n.Value != "false") {
		return errors.New("value must be a boolean (true or false)")
	}
	*b = n.Value == "true"
	return nil
}

// Load reads, strictly parses, and validates a config file from disk.
// Syntax and validation failures are returned as ValidationErrors.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("load config: %w", err)
	}
	return Parse(filepath.ToSlash(filepath.Clean(path)), data)
}

// Parse strictly decodes and validates YAML config bytes, rejecting unknown
// fields, duplicate keys, multi-document streams, and merge keys. Omitted or
// null fields are left unmanaged.
func Parse(file string, data []byte) (Config, error) {
	var cfg Config
	err := yaml.Load(data, &cfg, yaml.WithKnownFields(), yaml.WithUniqueKeys(), noMergeOpt)
	if err != nil {
		return Config{}, yamlErrorToValidationErrors(file, data, err)
	}
	if cfg.Version == 0 {
		return Config{}, ValidationErrors{{
			File:    file,
			Field:   "version",
			Message: "version is required and must be 1",
		}}
	}
	if cfg.Repository != nil && cfg.Repository.PullRequests != nil {
		if err := cfg.Repository.PullRequests.Validate(); err != nil {
			return Config{}, ValidationErrors{{
				File:    file,
				Field:   "repository.pull_requests",
				Message: err.Error(),
			}}
		}
	}
	return cfg, nil
}

// Marshal encodes cfg as 2-space-indented YAML and validates the output so
// exported configs are guaranteed to pass Parse.
func Marshal(cfg Config) ([]byte, error) {
	out, err := yaml.Dump(cfg, yaml.WithIndent(2), yaml.WithLineWidth(-1))
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	if _, err := Parse("exported config", out); err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	return out, nil
}
