// Package config loads and validates .github/config.yaml files.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/mergekey"
)

const maxDescriptionLength = 350

// Disable YAML 1.1 "<<" merge keys so every configured key is explicit in diffs.
var noMergeOpt = yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))

// Config is the validated representation of .github/config.yaml.
type Config struct {
	Version    Version           `yaml:"version"`
	Repository *RepositoryConfig `yaml:"repository,omitempty"`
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

// RepositoryConfig holds managed repository settings.
type RepositoryConfig struct {
	Description *Description `yaml:"description,omitempty"`
}

// Description is a validated GitHub repository description.
type Description string

// ParseDescription validates a repository description string.
func ParseDescription(raw string) (Description, error) {
	if hasUnsafeChars(raw) {
		return "", errors.New("description must be valid UTF-8 without control, newline, or bidi characters")
	}
	if utf8.RuneCountInString(raw) > maxDescriptionLength {
		return "", fmt.Errorf("description must be at most %d characters", maxDescriptionLength)
	}
	return Description(raw), nil
}

// UnmarshalYAML validates that a description is a UTF-8 string without control,
// newline, or bidi characters and is at most 350 characters long.
func (d *Description) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("description must be a string")
	}
	desc, err := ParseDescription(n.Value)
	if err != nil {
		return err
	}
	*d = desc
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
// fields, duplicate keys, multi-document streams, and merge keys.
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
