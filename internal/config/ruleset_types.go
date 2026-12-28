package config

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"
)

// RulesetType identifies the kind of ref a ruleset targets.
type RulesetType struct{ value string }

// Predefined ruleset types.
var RulesetTypeBranch = RulesetType{value: "branch"}

// ParseRulesetType accepts only "branch".
func ParseRulesetType(raw string) (RulesetType, error) {
	if raw == "branch" {
		return RulesetTypeBranch, nil
	}
	return RulesetType{}, fmt.Errorf("invalid ruleset type %q: expected branch", raw)
}

func (t RulesetType) String() string { return t.value }

// MarshalText validates and encodes the ruleset type.
func (t RulesetType) MarshalText() ([]byte, error) {
	if _, err := ParseRulesetType(t.value); err != nil {
		return nil, err
	}
	return []byte(t.value), nil
}

// UnmarshalText parses a ruleset type from text.
func (t *RulesetType) UnmarshalText(text []byte) error {
	parsed, err := ParseRulesetType(string(text))
	if err != nil {
		return err
	}
	*t = parsed
	return nil
}

// UnmarshalYAML requires a string scalar matching a supported ruleset type.
func (t *RulesetType) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("type must be a string (branch)")
	}
	return t.UnmarshalText([]byte(n.Value))
}

// RulesetEnforcement controls whether a ruleset is active, disabled, or in evaluate mode.
type RulesetEnforcement struct{ value string }

// Predefined ruleset enforcement levels.
var (
	RulesetEnforcementActive   = RulesetEnforcement{value: "active"}
	RulesetEnforcementDisabled = RulesetEnforcement{value: "disabled"}
	RulesetEnforcementEvaluate = RulesetEnforcement{value: "evaluate"}
)

// ParseRulesetEnforcement accepts "active", "disabled", or "evaluate".
func ParseRulesetEnforcement(raw string) (RulesetEnforcement, error) {
	switch raw {
	case "active", "disabled", "evaluate":
		return RulesetEnforcement{value: raw}, nil
	default:
		return RulesetEnforcement{}, fmt.Errorf("invalid ruleset enforcement %q: expected active, disabled, or evaluate", raw)
	}
}

func (e RulesetEnforcement) String() string { return e.value }

// MarshalText validates and encodes the enforcement level.
func (e RulesetEnforcement) MarshalText() ([]byte, error) {
	if _, err := ParseRulesetEnforcement(e.value); err != nil {
		return nil, err
	}
	return []byte(e.value), nil
}

// UnmarshalText parses a ruleset enforcement level from text.
func (e *RulesetEnforcement) UnmarshalText(text []byte) error {
	parsed, err := ParseRulesetEnforcement(string(text))
	if err != nil {
		return err
	}
	*e = parsed
	return nil
}

// UnmarshalYAML requires a string scalar matching active, disabled, or evaluate.
func (e *RulesetEnforcement) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("enforcement must be a string (active, disabled, or evaluate)")
	}
	return e.UnmarshalText([]byte(n.Value))
}

// RefPatterns is a validated list of unique branch ref patterns.
type RefPatterns []string

// UnmarshalYAML validates each pattern string and rejects nulls or duplicates.
func (ps *RefPatterns) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.SequenceNode {
		return errors.New("ref patterns must be a list of strings")
	}
	out := make(RefPatterns, 0, len(n.Content))
	seen := make(map[string]bool, len(n.Content))
	for _, item := range n.Content {
		pos := item
		for item.Kind == yaml.AliasNode {
			item = item.Alias
		}
		if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" {
			return rulesetLoadError(pos, "ref pattern must be a string")
		}
		if item.Value == "" || hasUnsafeChars(item.Value) || strings.ContainsFunc(item.Value, unicode.IsSpace) {
			return rulesetLoadError(pos, "invalid ref pattern %q", item.Value)
		}
		if seen[item.Value] {
			return rulesetLoadError(pos, "duplicate ref pattern %q", item.Value)
		}
		seen[item.Value] = true
		out = append(out, item.Value)
	}
	*ps = out
	return nil
}

func rulesetLoadError(node *yaml.Node, format string, args ...any) *yaml.LoadErrors {
	return &yaml.LoadErrors{
		Errors: []*yaml.LoadError{{
			Mark:    yaml.Mark{Line: node.Line, Column: node.Column},
			Message: fmt.Sprintf(format, args...),
		}},
	}
}

const maxRequiredApprovals = 10

// ApprovalCount is the number of required pull request approvals (0..10).
type ApprovalCount int

// ParseApprovalCount validates that n is within GitHub's 0..10 range.
func ParseApprovalCount(n int) (ApprovalCount, error) {
	if n < 0 || n > maxRequiredApprovals {
		return 0, fmt.Errorf("required_approvals must be between 0 and %d, got %d", maxRequiredApprovals, n)
	}
	return ApprovalCount(n), nil
}

// UnmarshalYAML requires an integer scalar in 0..10.
func (a *ApprovalCount) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" {
		return errors.New("required_approvals must be an integer between 0 and 10")
	}
	var v int
	if err := n.Decode(&v); err != nil {
		return errors.New("required_approvals must be an integer between 0 and 10")
	}
	parsed, err := ParseApprovalCount(v)
	if err != nil {
		return err
	}
	*a = parsed
	return nil
}

// MergeMethod identifies a merge strategy permitted by a pull request rule.
type MergeMethod struct{ value string }

// Predefined merge methods.
var (
	MergeMethodMerge  = MergeMethod{value: "merge"}
	MergeMethodSquash = MergeMethod{value: "squash"}
	MergeMethodRebase = MergeMethod{value: "rebase"}
)

// ParseMergeMethod accepts "merge", "squash", or "rebase".
func ParseMergeMethod(raw string) (MergeMethod, error) {
	switch raw {
	case "merge", "squash", "rebase":
		return MergeMethod{value: raw}, nil
	default:
		return MergeMethod{}, fmt.Errorf("invalid merge method %q: expected merge, squash, or rebase", raw)
	}
}

func (m MergeMethod) String() string { return m.value }

// MarshalText validates and encodes the merge method.
func (m MergeMethod) MarshalText() ([]byte, error) {
	if _, err := ParseMergeMethod(m.value); err != nil {
		return nil, err
	}
	return []byte(m.value), nil
}

// UnmarshalText parses a merge method from text.
func (m *MergeMethod) UnmarshalText(text []byte) error {
	parsed, err := ParseMergeMethod(string(text))
	if err != nil {
		return err
	}
	*m = parsed
	return nil
}

// UnmarshalYAML requires a string scalar matching merge, squash, or rebase.
func (m *MergeMethod) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("merge method must be a string (merge, squash, or rebase)")
	}
	return m.UnmarshalText([]byte(n.Value))
}

// MergeMethods is a validated non-empty list of unique merge methods.
type MergeMethods []MergeMethod

// UnmarshalYAML validates each merge method and rejects nulls, duplicates, or empty lists.
func (ms *MergeMethods) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.SequenceNode {
		return errors.New("allowed_merge_methods must be a list of strings (merge, squash, or rebase)")
	}
	if len(n.Content) == 0 {
		return errors.New("allowed_merge_methods must contain at least one merge method")
	}
	out := make(MergeMethods, 0, len(n.Content))
	seen := make(map[MergeMethod]bool, len(n.Content))
	for _, item := range n.Content {
		pos := item
		for item.Kind == yaml.AliasNode {
			item = item.Alias
		}
		var m MergeMethod
		if err := m.UnmarshalYAML(item); err != nil {
			return rulesetLoadError(pos, "%v", err)
		}
		if seen[m] {
			return rulesetLoadError(pos, "duplicate merge method %q", m)
		}
		seen[m] = true
		out = append(out, m)
	}
	*ms = out
	return nil
}

const (
	maxStatusCheckNameLength = 255
	maxStatusAppSlugLength   = 64
)

var (
	wellKnownAppIDBySlug = map[string]int64{
		"github-actions": 15368,
		"renovate":       2740,
	}
	wellKnownAppSlugByID = map[int64]string{
		15368: "github-actions",
		2740:  "renovate",
	}
)

// StatusApp identifies a GitHub App source for a required status check by
// built-in slug, public app slug, or positive numeric App ID.
type StatusApp struct {
	id   int64
	slug string
}

// ParseStatusAppID validates a positive numeric GitHub App ID and attaches
// its built-in slug when known.
func ParseStatusAppID(id int64) (StatusApp, error) {
	if id <= 0 {
		return StatusApp{}, fmt.Errorf("app ID must be positive, got %d", id)
	}
	return StatusApp{id: id, slug: wellKnownAppSlugByID[id]}, nil
}

// ParseStatusAppSlug validates a GitHub App slug and attaches its built-in ID
// when known.
func ParseStatusAppSlug(raw string) (StatusApp, error) {
	if !isValidAppSlug(raw) {
		return StatusApp{}, fmt.Errorf("invalid app slug %q: expected lowercase letters, digits, and hyphens", raw)
	}
	return StatusApp{id: wellKnownAppIDBySlug[raw], slug: raw}, nil
}

func isValidAppSlug(s string) bool {
	if s == "" || len(s) > maxStatusAppSlugLength {
		return false
	}
	hasLetter := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
			hasLetter = true
		case c >= '0' && c <= '9':
		case c == '-' && i > 0 && i < len(s)-1:
		default:
			return false
		}
	}
	return hasLetter
}

// ID returns the numeric GitHub App ID, or 0 if this slug requires API lookup.
func (a StatusApp) ID() int64 { return a.id }

// Slug returns the GitHub App slug when known, or "" for an unmapped numeric ID.
func (a StatusApp) Slug() string { return a.slug }

// Validate checks that a StatusApp holds a valid ID or slug.
func (a StatusApp) Validate() error {
	if a.id < 0 {
		return fmt.Errorf("app ID must be positive, got %d", a.id)
	}
	if a.slug != "" {
		parsed, err := ParseStatusAppSlug(a.slug)
		if err != nil {
			return err
		}
		if parsed.id != 0 && a.id != 0 && a.id != parsed.id {
			return fmt.Errorf("app slug %q does not match ID %d", a.slug, a.id)
		}
		return nil
	}
	if a.id == 0 {
		return errors.New("app must specify a slug or positive ID")
	}
	return nil
}

// MarshalYAML encodes well-known or named apps as strings and numeric IDs as integers.
func (a StatusApp) MarshalYAML() (any, error) {
	if err := a.Validate(); err != nil {
		return nil, err
	}
	if a.slug != "" {
		return a.slug, nil
	}
	return a.id, nil
}

// UnmarshalYAML accepts either a GitHub App slug string or a positive integer ID.
func (a *StatusApp) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return errors.New("app must be a GitHub App slug or positive integer ID")
	}
	switch n.ShortTag() {
	case "!!int":
		var id int64
		if err := n.Decode(&id); err != nil {
			return errors.New("app ID must be a positive integer")
		}
		parsed, err := ParseStatusAppID(id)
		if err != nil {
			return err
		}
		*a = parsed
		return nil
	case "!!str":
		parsed, err := ParseStatusAppSlug(n.Value)
		if err != nil {
			return err
		}
		*a = parsed
		return nil
	default:
		return errors.New("app must be a GitHub App slug or positive integer ID")
	}
}

// StatusCheck identifies a single required status check and optional GitHub App source.
type StatusCheck struct {
	Name string     `yaml:"name"`
	App  *StatusApp `yaml:"app,omitempty"`
}

// ValidateStatusCheckName checks that a required status check name is valid.
func ValidateStatusCheckName(name string) error {
	if name == "" || strings.TrimSpace(name) != name || hasUnsafeChars(name) {
		return fmt.Errorf("invalid status check name %q", name)
	}
	if len(name) > maxStatusCheckNameLength {
		return fmt.Errorf("status check name must be at most %d bytes", maxStatusCheckNameLength)
	}
	return nil
}

// MarshalYAML encodes checks without an app restriction as plain strings.
func (c StatusCheck) MarshalYAML() (any, error) {
	if err := ValidateStatusCheckName(c.Name); err != nil {
		return nil, err
	}
	if c.App == nil {
		return c.Name, nil
	}
	type rawCheck StatusCheck
	return rawCheck(c), nil
}

// UnmarshalYAML accepts either a plain check name string or a {name, app} mapping.
func (c *StatusCheck) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.ShortTag() != "!!str" {
			return errors.New("status check must be a string or {name, app} mapping")
		}
		if err := ValidateStatusCheckName(n.Value); err != nil {
			return err
		}
		*c = StatusCheck{Name: n.Value}
		return nil
	case yaml.MappingNode:
		type rawCheck StatusCheck
		var raw rawCheck
		if err := n.Load(&raw, yaml.WithKnownFields(), yaml.WithUniqueKeys(), noMergeOpt); err != nil {
			return err
		}
		if err := ValidateStatusCheckName(raw.Name); err != nil {
			return err
		}
		*c = StatusCheck(raw)
		return nil
	default:
		return errors.New("status check must be a string or {name, app} mapping")
	}
}

// StatusChecks is a validated non-empty list of unique required status checks.
type StatusChecks []StatusCheck

// UnmarshalYAML validates each status check and rejects empty lists or duplicates.
func (cs *StatusChecks) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.SequenceNode {
		return errors.New("checks must be a list of status checks")
	}
	if len(n.Content) == 0 {
		return errors.New("checks must contain at least one status check")
	}
	out := make(StatusChecks, 0, len(n.Content))
	seen := make(map[statusCheckKey]bool, len(n.Content))
	for _, item := range n.Content {
		pos := item
		for item.Kind == yaml.AliasNode {
			item = item.Alias
		}
		var sc StatusCheck
		if err := sc.UnmarshalYAML(item); err != nil {
			var loadErrs *yaml.LoadErrors
			if errors.As(err, &loadErrs) {
				return err
			}
			return rulesetLoadError(pos, "%v", err)
		}
		key := makeStatusCheckKey(sc)
		if seen[key] {
			return rulesetLoadError(pos, "duplicate status check %q", sc.Name)
		}
		seen[key] = true
		out = append(out, sc)
	}
	*cs = out
	return nil
}

type statusCheckKey struct {
	name  string
	hasID bool
	id    int64
	slug  string
}

func makeStatusCheckKey(sc StatusCheck) statusCheckKey {
	if sc.App == nil {
		return statusCheckKey{name: sc.Name}
	}
	if sc.App.id > 0 {
		return statusCheckKey{name: sc.Name, hasID: true, id: sc.App.id}
	}
	return statusCheckKey{name: sc.Name, slug: sc.App.slug}
}
