package github

import (
	"context"
	"fmt"
	"net/http"

	"github.com/kurtisvg/github-iac/internal/config"
)

// ChangeKind classifies a planned change to a GitHub resource.
type ChangeKind struct{ value string }

// ChangeUpdate marks an in-place modification to an existing setting.
var ChangeUpdate = ChangeKind{value: "update"}

// String returns the change kind name.
func (k ChangeKind) String() string { return k.value }

// Symbol returns the single-character diff prefix for the change kind.
func (k ChangeKind) Symbol() string {
	switch k.value {
	case "update":
		return "~"
	default:
		return "?"
	}
}

// Change describes one planned change to a GitHub resource.
type Change struct {
	Resource string
	Name     string
	Kind     ChangeKind
	Summary  string
}

// String formats the change as a single diff line.
func (c Change) String() string {
	return fmt.Sprintf("%s %s.%s: %s", c.Kind.Symbol(), c.Resource, c.Name, c.Summary)
}

// ChangeSet holds the planned changes for a repository.
type ChangeSet struct {
	Repo    Repo
	Changes []Change

	repoPatch *repoSettings
}

// Empty reports whether no changes are planned.
func (cs ChangeSet) Empty() bool {
	return len(cs.Changes) == 0
}

// repoSettings is the GitHub REST wire representation of managed repository
// settings. Destructive or visibility fields (private, visibility, archived)
// are intentionally absent.
type repoSettings struct {
	Description *string `json:"description,omitempty"`
}

// Plan fetches live GitHub settings for managed sections in cfg and returns
// the differences without making any write requests.
func (c *Client) Plan(ctx context.Context, cfg config.Config) (ChangeSet, error) {
	cs := ChangeSet{Repo: c.repo}
	if cfg.Repository == nil || cfg.Repository.Description == nil {
		return cs, nil
	}

	var live repoSettings
	if err := c.makeRequest(ctx, http.MethodGet, "/repos/"+c.repo.String(), nil, &live); err != nil {
		return ChangeSet{}, err
	}

	var current string
	if live.Description != nil {
		current = *live.Description
	}
	desired := string(*cfg.Repository.Description)
	if current != desired {
		cs.Changes = append(cs.Changes, Change{
			Resource: "repository",
			Name:     "description",
			Kind:     ChangeUpdate,
			Summary:  fmt.Sprintf("%q -> %q", current, desired),
		})
		cs.repoPatch = &repoSettings{Description: &desired}
	}
	return cs, nil
}
