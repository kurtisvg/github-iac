package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

const (
	maxLabelNameLength        = 50
	maxLabelDescriptionLength = 100
)

var hexColorPattern = regexp.MustCompile(`^[0-9a-fA-F]{6}$`)

var colorPresets = map[string]Color{
	"red":    "d73a4a",
	"orange": "d93f0b",
	"yellow": "fbca04",
	"green":  "0e8a16",
	"teal":   "006b75",
	"blue":   "0075ca",
	"purple": "5319e7",
	"pink":   "e99695",
	"gray":   "cfd3d7",
}

// LabelsConfig maps desired GitHub label names to their settings.
// An empty map prunes all live labels; a nil *LabelsConfig leaves them unmanaged.
type LabelsConfig map[string]LabelConfig

// LabelConfig holds desired settings for a single GitHub issue label.
type LabelConfig struct {
	Color       Color             `yaml:"color"`
	Description *LabelDescription `yaml:"description,omitempty"`
}

// LabelName is a validated GitHub label name (1-50 runes).
type LabelName string

// ParseLabelName validates a GitHub label name.
func ParseLabelName(raw string) (LabelName, error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return "", errors.New("label name must be non-empty without leading or trailing whitespace")
	}
	if hasUnsafeChars(raw) {
		return "", errors.New("label name must be valid UTF-8 without control, newline, or bidi characters")
	}
	if utf8.RuneCountInString(raw) > maxLabelNameLength {
		return "", fmt.Errorf("label name must be at most %d characters", maxLabelNameLength)
	}
	if raw == "." || raw == ".." {
		return "", fmt.Errorf("label name %q is not allowed", raw)
	}
	return LabelName(raw), nil
}

// Color is a validated lowercase 6-digit hex label color (without '#').
type Color string

// ParseHexColor validates a strict 6-digit hexadecimal color without '#' or presets.
func ParseHexColor(raw string) (Color, error) {
	if !hexColorPattern.MatchString(raw) {
		return "", fmt.Errorf("invalid hex color %q: expected 6 hex digits", raw)
	}
	return Color(strings.ToLower(raw)), nil
}

// ParseColor normalizes a preset name or 6-digit hex color (with optional '#').
func ParseColor(raw string) (Color, error) {
	if preset, ok := colorPresets[strings.ToLower(raw)]; ok {
		return preset, nil
	}
	if c, err := ParseHexColor(strings.TrimPrefix(raw, "#")); err == nil {
		return c, nil
	}
	return "", fmt.Errorf(
		"invalid label color %q: expected 6-digit hex or preset (red, orange, yellow, green, teal, blue, purple, pink, gray)",
		raw,
	)
}

// UnmarshalYAML validates a YAML scalar label color.
func (c *Color) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" {
		return errors.New(`color must be a string (quote hex values like "123456")`)
	}
	parsed, err := ParseColor(node.Value)
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}

// LabelDescription is a validated GitHub label description (at most 100 runes).
type LabelDescription string

// ParseLabelDescription validates a GitHub label description.
func ParseLabelDescription(raw string) (LabelDescription, error) {
	if hasUnsafeChars(raw) {
		return "", errors.New("label description must be valid UTF-8 without control, newline, or bidi characters")
	}
	if utf8.RuneCountInString(raw) > maxLabelDescriptionLength {
		return "", fmt.Errorf("label description must be at most %d characters", maxLabelDescriptionLength)
	}
	return LabelDescription(raw), nil
}

// UnmarshalYAML validates a YAML scalar label description.
func (d *LabelDescription) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" {
		return errors.New("label description must be a string")
	}
	parsed, err := ParseLabelDescription(node.Value)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// UnmarshalYAML strictly decodes and validates the labels mapping, enforcing
// case-insensitive name uniqueness.
func (ls *LabelsConfig) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("labels must be a mapping of label names to settings")
	}

	out := make(LabelsConfig, len(node.Content)/2)
	seenLower := make(map[string]string, len(node.Content)/2)

	for i := 0; i+1 < len(node.Content); i += 2 {
		k, v := node.Content[i], node.Content[i+1]
		keyPos := k
		for k.Kind == yaml.AliasNode {
			k = k.Alias
		}
		for v.Kind == yaml.AliasNode {
			v = v.Alias
		}
		if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" {
			return labelLoadError(keyPos, "label name must be a string")
		}
		name, err := ParseLabelName(k.Value)
		if err != nil {
			return labelLoadError(keyPos, "label %q: %v", k.Value, err)
		}
		lower := strings.ToLower(string(name))
		if existing, dup := seenLower[lower]; dup {
			if existing == string(name) {
				return labelLoadError(keyPos, "duplicate label %q", name)
			}
			return labelLoadError(keyPos, "duplicate label %q conflicts with %q (GitHub label names are case-insensitive)", name, existing)
		}
		seenLower[lower] = string(name)

		if v.Kind != yaml.MappingNode {
			return labelLoadError(keyPos, "label %q must be a mapping", name)
		}
		var lc LabelConfig
		if err := v.Load(&lc, yaml.WithKnownFields(), yaml.WithUniqueKeys(), noMergeOpt); err != nil {
			return prefixLabelLoadError(string(name), err)
		}
		if lc.Color == "" {
			return labelLoadError(keyPos, "label %q: color is required", name)
		}
		out[string(name)] = lc
	}

	*ls = out
	return nil
}

func labelLoadError(node *yaml.Node, format string, args ...any) *yaml.LoadErrors {
	return &yaml.LoadErrors{
		Errors: []*yaml.LoadError{{
			Mark:    yaml.Mark{Line: node.Line, Column: node.Column},
			Message: fmt.Sprintf(format, args...),
		}},
	}
}

func prefixLabelLoadError(name string, err error) error {
	var loadErrs *yaml.LoadErrors
	if errors.As(err, &loadErrs) {
		prefixed := make([]*yaml.LoadError, len(loadErrs.Errors))
		for i, le := range loadErrs.Errors {
			cp := *le
			cp.Message = fmt.Sprintf("label %q: %s", name, le.Message)
			prefixed[i] = &cp
		}
		return &yaml.LoadErrors{Errors: prefixed}
	}
	return fmt.Errorf("label %q: %w", name, err)
}
