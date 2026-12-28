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
