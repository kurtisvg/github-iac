package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

const (
	maxDescriptionLength = 350
	maxHomepageLength    = 256
)

// url.Parse allows spaces in hosts, bidi controls, and non-ASCII lookalikes;
// asciiPattern restricts homepage URLs to printable non-space ASCII.
var asciiPattern = regexp.MustCompile(`^[\x21-\x7e]+$`)

// RepositoryConfig holds managed repository settings.
type RepositoryConfig struct {
	Description *Description    `yaml:"description,omitempty"`
	Homepage    *Homepage       `yaml:"homepage,omitempty"`
	Features    *FeaturesConfig `yaml:"features,omitempty"`
}

// FeaturesConfig holds GitHub repository feature toggles.
type FeaturesConfig struct {
	Issues   *Bool `yaml:"issues,omitempty"`
	Wiki     *Bool `yaml:"wiki,omitempty"`
	Projects *Bool `yaml:"projects,omitempty"`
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

// Homepage is a validated GitHub repository homepage URL (or empty to clear).
type Homepage string

// ParseHomepage validates an optional ASCII http/https repository homepage URL.
func ParseHomepage(raw string) (Homepage, error) {
	if raw == "" {
		return "", nil
	}
	if len(raw) > maxHomepageLength {
		return "", fmt.Errorf("homepage must be at most %d characters", maxHomepageLength)
	}
	if !asciiPattern.MatchString(raw) {
		return "", errors.New("homepage must use printable ASCII without spaces")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return "", errors.New("homepage must be a valid http or https URL")
	}
	if u.User != nil {
		return "", errors.New("homepage URL must not contain credentials")
	}
	return Homepage(raw), nil
}

// UnmarshalYAML validates that a homepage is an empty string or valid http/https URL.
func (h *Homepage) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("homepage must be a string")
	}
	hp, err := ParseHomepage(n.Value)
	if err != nil {
		return err
	}
	*h = hp
	return nil
}
