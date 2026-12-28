package config

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

const maxRulesetNameLength = 100

// Rulesets maps ruleset names to their desired configuration.
// An empty map prunes all live repository rulesets; nil leaves them unmanaged.
type Rulesets map[string]RulesetConfig

// RulesetConfig defines a GitHub repository ruleset.
type RulesetConfig struct {
	Type        RulesetType        `yaml:"type"`
	Enforcement RulesetEnforcement `yaml:"enforcement"`
	Include     RefPatterns        `yaml:"include"`
	Exclude     RefPatterns        `yaml:"exclude,omitempty"`
	Rules       RulesetRulesConfig `yaml:"rules,omitempty"`
}

// RulesetRulesConfig holds the rules enforced by a branch ruleset.
type RulesetRulesConfig struct {
	RestrictCreate       Bool                    `yaml:"restrict_create,omitempty"`
	RestrictDelete       Bool                    `yaml:"restrict_delete,omitempty"`
	RestrictForcePush    Bool                    `yaml:"restrict_force_push,omitempty"`
	RequireLinearHistory Bool                    `yaml:"require_linear_history,omitempty"`
	PullRequest          *PullRequestRuleConfig  `yaml:"pull_request,omitempty"`
	StatusChecks         *StatusChecksRuleConfig `yaml:"status_checks,omitempty"`
}

// StatusChecksRuleConfig configures GitHub's "Require status checks to pass before merging" rule.
type StatusChecksRuleConfig struct {
	RequireUpToDate Bool         `yaml:"require_up_to_date,omitempty"`
	Checks          StatusChecks `yaml:"checks"`
}

// PullRequestRuleConfig configures GitHub's "Require a pull request before merging" rule.
type PullRequestRuleConfig struct {
	RequiredApprovals                          ApprovalCount `yaml:"required_approvals,omitempty"`
	DismissStaleReviews                        Bool          `yaml:"dismiss_stale_reviews,omitempty"`
	RequireCodeOwnerReview                     Bool          `yaml:"require_code_owner_review,omitempty"`
	RequireLastPushApproval                    Bool          `yaml:"require_last_push_approval,omitempty"`
	RequireConversationResolution              Bool          `yaml:"require_conversation_resolution,omitempty"`
	RequireExtraApprovalForUnattributedChanges *Bool         `yaml:"require_extra_approval_for_unattributed_changes,omitempty"`
	AllowedMergeMethods                        *MergeMethods `yaml:"allowed_merge_methods,omitempty"`
}

// UnmarshalYAML strictly decodes and validates rulesets with exact line marks.
func (rs *Rulesets) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return errors.New("rulesets must be a mapping of name to ruleset config")
	}
	out := make(Rulesets, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		keyPos := k
		for k.Kind == yaml.AliasNode {
			k = k.Alias
		}
		for v.Kind == yaml.AliasNode {
			v = v.Alias
		}
		if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" {
			return rulesetLoadError(keyPos, "ruleset name must be a string")
		}
		if err := ValidateRulesetName(k.Value); err != nil {
			return rulesetLoadError(keyPos, "%v", err)
		}
		if _, exists := out[k.Value]; exists {
			return rulesetLoadError(keyPos, "duplicate ruleset %q", k.Value)
		}
		if v.Kind != yaml.MappingNode {
			return rulesetLoadError(keyPos, "ruleset %q must be a mapping", k.Value)
		}
		// Run v.Load first so go-yaml enforces known fields, alias limits, and
		// cycle detection before rejectRulesetNulls inspects the mapping.
		var cfg RulesetConfig
		if err := v.Load(&cfg, yaml.WithKnownFields(), yaml.WithUniqueKeys(), noMergeOpt); err != nil {
			return prefixRulesetLoadError(k.Value, err)
		}
		if err := rejectRulesetNulls(k.Value, "", v, map[*yaml.Node]bool{}); err != nil {
			return err
		}
		if err := cfg.Validate(); err != nil {
			return rulesetLoadError(keyPos, "ruleset %q: %v", k.Value, err)
		}
		out[k.Value] = cfg
	}
	*rs = out
	return nil
}

// rejectRulesetNulls prevents null values inside a declared ruleset from
// silently decoding to false/0 and turning off protections on full PUT.
func rejectRulesetNulls(rulesetName, prefix string, n *yaml.Node, visited map[*yaml.Node]bool) error {
	if visited[n] {
		return nil
	}
	visited[n] = true
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		keyPos := k
		for k.Kind == yaml.AliasNode {
			k = k.Alias
		}
		for v.Kind == yaml.AliasNode {
			v = v.Alias
		}
		field := k.Value
		if prefix != "" {
			field = prefix + "." + k.Value
		}
		if v.ShortTag() == "!!null" {
			return rulesetLoadError(keyPos, "ruleset %q: field %q must not be null", rulesetName, field)
		}
		switch v.Kind {
		case yaml.MappingNode:
			if err := rejectRulesetNulls(rulesetName, field, v, visited); err != nil {
				return err
			}
		case yaml.SequenceNode:
			for _, item := range v.Content {
				for item.Kind == yaml.AliasNode {
					item = item.Alias
				}
				if item.Kind == yaml.MappingNode {
					if err := rejectRulesetNulls(rulesetName, field, item, visited); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func prefixRulesetLoadError(name string, err error) error {
	var loadErrs *yaml.LoadErrors
	if errors.As(err, &loadErrs) {
		prefixed := make([]*yaml.LoadError, len(loadErrs.Errors))
		for i, le := range loadErrs.Errors {
			cp := *le
			cp.Message = fmt.Sprintf("ruleset %q: %s", name, le.Message)
			prefixed[i] = &cp
		}
		return &yaml.LoadErrors{Errors: prefixed}
	}
	return fmt.Errorf("ruleset %q: %w", name, err)
}

// CanonicalBranchRef translates a branch ref pattern to GitHub's API ref form.
func CanonicalBranchRef(pattern string) string {
	if pattern == "~DEFAULT_BRANCH" || pattern == "~ALL" || strings.HasPrefix(pattern, "refs/heads/") {
		return pattern
	}
	return "refs/heads/" + pattern
}

// Validate checks all domain invariants on a RulesetConfig.
func (r RulesetConfig) Validate() error {
	if _, err := ParseRulesetType(r.Type.value); err != nil {
		return errors.New("type is required (branch)")
	}
	if _, err := ParseRulesetEnforcement(r.Enforcement.value); err != nil {
		return errors.New("enforcement is required (active, disabled, or evaluate)")
	}
	if len(r.Include) == 0 {
		return errors.New("include must contain at least one ref pattern")
	}
	if err := validateBranchRefs(r.Include); err != nil {
		return err
	}
	if err := validateBranchRefs(r.Exclude); err != nil {
		return err
	}
	if r.Rules.PullRequest != nil {
		if err := r.Rules.PullRequest.Validate(); err != nil {
			return fmt.Errorf("rules.pull_request: %w", err)
		}
	}
	if r.Rules.StatusChecks != nil {
		if err := r.Rules.StatusChecks.Validate(); err != nil {
			return fmt.Errorf("rules.status_checks: %w", err)
		}
	}
	return nil
}

// Validate checks invariants on a PullRequestRuleConfig.
func (p PullRequestRuleConfig) Validate() error {
	if _, err := ParseApprovalCount(int(p.RequiredApprovals)); err != nil {
		return err
	}
	if p.AllowedMergeMethods != nil {
		if len(*p.AllowedMergeMethods) == 0 {
			return errors.New("allowed_merge_methods must contain at least one merge method")
		}
		seen := make(map[MergeMethod]bool, len(*p.AllowedMergeMethods))
		for _, m := range *p.AllowedMergeMethods {
			if _, err := ParseMergeMethod(m.value); err != nil {
				return err
			}
			if seen[m] {
				return fmt.Errorf("duplicate merge method %q", m)
			}
			seen[m] = true
		}
	}
	return nil
}

// Validate checks invariants on a StatusChecksRuleConfig.
func (s StatusChecksRuleConfig) Validate() error {
	if len(s.Checks) == 0 {
		return errors.New("checks must contain at least one status check")
	}
	seen := make(map[statusCheckKey]bool, len(s.Checks))
	for _, sc := range s.Checks {
		if err := ValidateStatusCheckName(sc.Name); err != nil {
			return err
		}
		if sc.App != nil {
			if err := sc.App.Validate(); err != nil {
				return fmt.Errorf("check %q: %w", sc.Name, err)
			}
		}
		key := makeStatusCheckKey(sc)
		if seen[key] {
			return fmt.Errorf("duplicate status check %q", sc.Name)
		}
		seen[key] = true
	}
	return nil
}

// ValidateRulesetName checks that a ruleset name is safe and within GitHub's length limit.
func ValidateRulesetName(name string) error {
	if name == "" || strings.TrimSpace(name) != name || hasUnsafeChars(name) {
		return fmt.Errorf("invalid ruleset name %q", name)
	}
	if utf8.RuneCountInString(name) > maxRulesetNameLength {
		return fmt.Errorf("ruleset name must be at most %d characters", maxRulesetNameLength)
	}
	return nil
}

func validateBranchRefs(patterns RefPatterns) error {
	seen := make(map[string]bool, len(patterns))
	for _, p := range patterns {
		if p == "" || hasUnsafeChars(p) || strings.ContainsFunc(p, unicode.IsSpace) || p == "refs/heads/" {
			return fmt.Errorf("invalid ref pattern %q", p)
		}
		if strings.HasPrefix(p, "refs/tags/") {
			return fmt.Errorf("ref pattern %q is not valid for branch rulesets", p)
		}
		canon := CanonicalBranchRef(p)
		if seen[canon] {
			return fmt.Errorf("duplicate ref pattern %q", p)
		}
		seen[canon] = true
	}
	return nil
}
