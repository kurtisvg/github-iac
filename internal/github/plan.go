package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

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

	repoPatch   *repoPatch
	desiredRepo *config.RepositoryConfig
}

// Empty reports whether no changes are planned.
func (cs ChangeSet) Empty() bool {
	return len(cs.Changes) == 0
}

// repoPatch contains only PATCH-writable managed repository settings.
// Destructive or visibility fields (private, visibility, archived) are absent.
type repoPatch struct {
	Description *string `json:"description,omitempty"`
	Homepage    *string `json:"homepage,omitempty"`
}

type repoResponse struct {
	repoPatch
}

// Plan fetches live GitHub settings for managed sections in cfg and returns
// the differences without making any write requests.
func (c *Client) Plan(ctx context.Context, cfg config.Config) (ChangeSet, error) {
	cs := ChangeSet{Repo: c.repo}
	if !hasRepoSettings(cfg.Repository) {
		return cs, nil
	}

	path := "/repos/" + c.repo.String()
	var live repoResponse
	if err := c.makeRequest(ctx, http.MethodGet, path, nil, &live); err != nil {
		return ChangeSet{}, err
	}

	changes, patch := diffRepo(live, cfg.Repository)
	cs.Changes = append(cs.Changes, changes...)
	if patch != (repoPatch{}) {
		cs.repoPatch = &patch
		desired := *cfg.Repository
		cs.desiredRepo = &desired
	}
	return cs, nil
}

// diffRepo compares live GitHub repository settings against desired config and
// returns the remaining changes along with the minimal PATCH payload.
func diffRepo(live repoResponse, desired *config.RepositoryConfig) ([]Change, repoPatch) {
	var changes []Change
	var patch repoPatch

	if d := desired.Description; d != nil {
		want := string(*d)
		if ch, changed := stringChange("description", derefString(live.Description), want); changed {
			changes = append(changes, ch)
			patch.Description = &want
		}
	}
	if h := desired.Homepage; h != nil {
		want := string(*h)
		if ch, changed := stringChange("homepage", redactURL(derefString(live.Homepage)), want); changed {
			changes = append(changes, ch)
			patch.Homepage = &want
		}
	}
	return changes, patch
}

func hasRepoSettings(r *config.RepositoryConfig) bool {
	return r != nil && (r.Description != nil || r.Homepage != nil)
}

func stringChange(name, current, desired string) (Change, bool) {
	if current == desired {
		return Change{}, false
	}
	return Change{
		Resource: "repository",
		Name:     name,
		Kind:     ChangeUpdate,
		Summary:  fmt.Sprintf("%q -> %q", current, desired),
	}, true
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// redactURL masks embedded credentials and invalid/non-HTTP live URLs before
// printing them in diffs or errors.
func redactURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "<invalid-url>"
	}
	if u.User != nil {
		u.User = url.User("redacted")
		return u.String()
	}
	return raw
}
