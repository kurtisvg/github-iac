package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

const (
	maxDescriptionLength = 350
	maxHomepageLength    = 256
	maxTopics            = 20
)

// url.Parse allows spaces in hosts, bidi controls, and non-ASCII lookalikes;
// asciiPattern restricts homepage URLs to printable non-space ASCII.
var (
	asciiPattern = regexp.MustCompile(`^[\x21-\x7e]+$`)
	topicPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,49}$`)
)

// RepositoryConfig holds managed repository settings.
type RepositoryConfig struct {
	Description  *Description        `yaml:"description,omitempty"`
	Homepage     *Homepage           `yaml:"homepage,omitempty"`
	Topics       *Topics             `yaml:"topics,omitempty"`
	Features     *FeaturesConfig     `yaml:"features,omitempty"`
	PullRequests *PullRequestsConfig `yaml:"pull_requests,omitempty"`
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

// Topic is a validated, normalized lowercase GitHub repository topic.
type Topic string

// ParseTopic normalizes and validates a single GitHub repository topic.
func ParseTopic(raw string) (Topic, error) {
	for i := range len(raw) {
		if raw[i] > unicode.MaxASCII {
			return "", fmt.Errorf("invalid topic %q: must be 1-50 lowercase ASCII letters, digits, or hyphens", raw)
		}
	}
	s := strings.ToLower(raw)
	if !topicPattern.MatchString(s) {
		return "", fmt.Errorf("invalid topic %q: must be 1-50 lowercase ASCII letters, digits, or hyphens", raw)
	}
	return Topic(s), nil
}

// UnmarshalYAML validates a single YAML topic scalar.
func (t *Topic) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("topic must be a string")
	}
	topic, err := ParseTopic(n.Value)
	if err != nil {
		return err
	}
	*t = topic
	return nil
}

// Topics is a validated list of up to 20 unique lowercase repository topics.
type Topics []Topic

// ParseTopics normalizes and validates a slice of GitHub repository topics.
func ParseTopics(raw []string) (Topics, error) {
	if len(raw) > maxTopics {
		return nil, fmt.Errorf("topics must have at most %d entries", maxTopics)
	}
	out := make(Topics, 0, len(raw))
	seen := make(map[Topic]bool, len(raw))
	for _, s := range raw {
		t, err := ParseTopic(s)
		if err != nil {
			return nil, err
		}
		if seen[t] {
			return nil, fmt.Errorf("duplicate topic %q", t)
		}
		seen[t] = true
		out = append(out, t)
	}
	return out, nil
}

// UnmarshalYAML enforces the topic list type, non-null items, count, and uniqueness.
func (ts *Topics) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.SequenceNode {
		return errors.New("topics must be a list of strings")
	}
	raw := make([]string, 0, len(n.Content))
	for _, item := range n.Content {
		// go-yaml skips UnmarshalYAML on null list items, leaving an empty "".
		if item.ShortTag() == "!!null" {
			return errors.New("topic must be a string")
		}
		var t Topic
		if err := item.Load(&t); err != nil {
			return err
		}
		raw = append(raw, string(t))
	}
	parsed, err := ParseTopics(raw)
	if err != nil {
		return err
	}
	*ts = parsed
	return nil
}
