package config

import (
	"errors"
	"fmt"

	"go.yaml.in/yaml/v4"
)

// MergeCommit controls whether merge commits are enabled and their default
// commit message format. Use ParseMergeCommit to construct one.
type MergeCommit struct{ value string }

// Predefined merge commit settings matching GitHub's UI dropdown.
var (
	MergeCommitDisabled              = MergeCommit{value: "disabled"}
	MergeCommitDefault               = MergeCommit{value: "default"}
	MergeCommitPRTitle               = MergeCommit{value: "pr_title"}
	MergeCommitPRTitleAndDescription = MergeCommit{value: "pr_title_and_description"}
)

// ParseMergeCommit accepts only recognized merge_commit spellings.
func ParseMergeCommit(raw string) (MergeCommit, error) {
	switch raw {
	case "disabled", "default", "pr_title", "pr_title_and_description":
		return MergeCommit{value: raw}, nil
	default:
		return MergeCommit{}, fmt.Errorf(
			"invalid merge_commit %q: expected disabled, default, pr_title, or pr_title_and_description",
			raw,
		)
	}
}

// String returns the enum string value.
func (m MergeCommit) String() string { return m.value }

// Enabled reports whether merge commits are enabled.
func (m MergeCommit) Enabled() bool { return m.value != "" && m.value != "disabled" }

// MarshalText encodes a validated MergeCommit, rejecting the zero value.
func (m MergeCommit) MarshalText() ([]byte, error) {
	if _, err := ParseMergeCommit(m.value); err != nil {
		return nil, err
	}
	return []byte(m.value), nil
}

// UnmarshalYAML strictly decodes a YAML string scalar into MergeCommit.
func (m *MergeCommit) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("merge_commit must be a string")
	}
	parsed, err := ParseMergeCommit(n.Value)
	if err != nil {
		return err
	}
	*m = parsed
	return nil
}

// SquashMerge controls whether squash merging is enabled and its default
// commit message format. Use ParseSquashMerge to construct one.
type SquashMerge struct{ value string }

// Predefined squash merge settings matching GitHub's UI dropdown.
var (
	SquashMergeDisabled              = SquashMerge{value: "disabled"}
	SquashMergeDefault               = SquashMerge{value: "default"}
	SquashMergePRTitle               = SquashMerge{value: "pr_title"}
	SquashMergePRTitleAndCommits     = SquashMerge{value: "pr_title_and_commits"}
	SquashMergePRTitleAndDescription = SquashMerge{value: "pr_title_and_description"}
)

// ParseSquashMerge accepts only recognized squash_merge spellings.
func ParseSquashMerge(raw string) (SquashMerge, error) {
	switch raw {
	case "disabled", "default", "pr_title", "pr_title_and_commits", "pr_title_and_description":
		return SquashMerge{value: raw}, nil
	default:
		return SquashMerge{}, fmt.Errorf(
			"invalid squash_merge %q: expected disabled, default, pr_title, pr_title_and_commits, or pr_title_and_description",
			raw,
		)
	}
}

// String returns the enum string value.
func (s SquashMerge) String() string { return s.value }

// Enabled reports whether squash merging is enabled.
func (s SquashMerge) Enabled() bool { return s.value != "" && s.value != "disabled" }

// MarshalText encodes a validated SquashMerge, rejecting the zero value.
func (s SquashMerge) MarshalText() ([]byte, error) {
	if _, err := ParseSquashMerge(s.value); err != nil {
		return nil, err
	}
	return []byte(s.value), nil
}

// UnmarshalYAML strictly decodes a YAML string scalar into SquashMerge.
func (s *SquashMerge) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("squash_merge must be a string")
	}
	parsed, err := ParseSquashMerge(n.Value)
	if err != nil {
		return err
	}
	*s = parsed
	return nil
}

// PullRequestsConfig holds GitHub repository pull request and merge settings.
type PullRequestsConfig struct {
	MergeCommit         *MergeCommit `yaml:"merge_commit,omitempty"`
	SquashMerge         *SquashMerge `yaml:"squash_merge,omitempty"`
	RebaseMerge         *Bool        `yaml:"rebase_merge,omitempty"`
	SuggestUpdate       *Bool        `yaml:"suggest_update,omitempty"`
	AllowAutoMerge      *Bool        `yaml:"allow_auto_merge,omitempty"`
	DeleteBranchOnMerge *Bool        `yaml:"delete_branch_on_merge,omitempty"`
}

// Validate checks merge method enums and cross-field invariants.
func (p *PullRequestsConfig) Validate() error {
	if errs := p.validationMessages(); len(errs) > 0 {
		return errors.New(errs[0])
	}
	return nil
}

func (p *PullRequestsConfig) validate(file string) ValidationErrors {
	msgs := p.validationMessages()
	errs := make(ValidationErrors, 0, len(msgs))
	for _, msg := range msgs {
		errs = append(errs, ValidationError{
			File:    file,
			Field:   "repository.pull_requests",
			Message: msg,
		})
	}
	return errs
}

func (p *PullRequestsConfig) validationMessages() []string {
	var msgs []string
	if p.MergeCommit != nil {
		if _, err := ParseMergeCommit(p.MergeCommit.value); err != nil {
			msgs = append(msgs, err.Error())
		}
	}
	if p.SquashMerge != nil {
		if _, err := ParseSquashMerge(p.SquashMerge.value); err != nil {
			msgs = append(msgs, err.Error())
		}
	}
	if p.MergeCommit != nil && p.SquashMerge != nil && p.RebaseMerge != nil &&
		!p.MergeCommit.Enabled() && !p.SquashMerge.Enabled() && !bool(*p.RebaseMerge) {
		msgs = append(msgs, "at least one merge method (merge_commit, squash_merge, or rebase_merge) must be enabled")
	}
	return msgs
}
