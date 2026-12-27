package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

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
	topicsPatch *[]string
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
	HasIssues   *bool   `json:"has_issues,omitempty"`
	HasWiki     *bool   `json:"has_wiki,omitempty"`
	HasProjects *bool   `json:"has_projects,omitempty"`
}

type repoResponse struct {
	repoPatch
	Topics []string `json:"topics,omitempty"`
}

type topicsPayload struct {
	Names []string `json:"names"`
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

	changes, patch, err := diffRepo(live, cfg.Repository)
	if err != nil {
		return ChangeSet{}, fmt.Errorf("github GET %s: %w", path, err)
	}
	cs.Changes = append(cs.Changes, changes...)
	if patch != (repoPatch{}) {
		cs.repoPatch = &patch
		desired := *cfg.Repository
		cs.desiredRepo = &desired
	}
	if cfg.Repository.Topics != nil {
		ch, desiredTopics, err := diffTopics(live.Topics, *cfg.Repository.Topics)
		if err != nil {
			return ChangeSet{}, fmt.Errorf("github GET %s: %w", path, err)
		}
		if desiredTopics != nil {
			cs.Changes = append(cs.Changes, ch)
			cs.topicsPatch = desiredTopics
		}
	}
	return cs, nil
}

// diffRepo compares live GitHub repository settings against desired config and
// returns the remaining changes along with the minimal PATCH payload.
func diffRepo(live repoResponse, desired *config.RepositoryConfig) ([]Change, repoPatch, error) {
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
	if f := desired.Features; f != nil {
		checks := []struct {
			name, apiField string
			live           *bool
			want           *config.Bool
			dst            **bool
		}{
			{"features.issues", "has_issues", live.HasIssues, f.Issues, &patch.HasIssues},
			{"features.wiki", "has_wiki", live.HasWiki, f.Wiki, &patch.HasWiki},
			{"features.projects", "has_projects", live.HasProjects, f.Projects, &patch.HasProjects},
		}
		for _, chk := range checks {
			ch, val, err := boolChange(chk.name, chk.apiField, chk.live, chk.want)
			if err != nil {
				return nil, repoPatch{}, err
			}
			if val != nil {
				changes = append(changes, ch)
				*chk.dst = val
			}
		}
	}
	return changes, patch, nil
}

func hasRepoSettings(r *config.RepositoryConfig) bool {
	if r == nil {
		return false
	}
	if r.Description != nil || r.Homepage != nil || r.Topics != nil {
		return true
	}
	return r.Features != nil &&
		(r.Features.Issues != nil || r.Features.Wiki != nil || r.Features.Projects != nil)
}

func diffTopics(live []string, desired config.Topics) (Change, *[]string, error) {
	if live == nil {
		return Change{}, nil, fmt.Errorf("response omitted topics")
	}
	liveSet := normalizeTopics(live)
	desiredSet := normalizeTopics(desired)
	if slices.Equal(liveSet, desiredSet) {
		return Change{}, nil, nil
	}
	return Change{
		Resource: "repository",
		Name:     "topics",
		Kind:     ChangeUpdate,
		Summary:  fmt.Sprintf("%q -> %q", liveSet, desiredSet),
	}, &desiredSet, nil
}

func normalizeTopics[S ~string](raw []S) []string {
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		out = append(out, strings.ToLower(string(s)))
	}
	slices.Sort(out)
	return slices.Compact(out)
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

func boolChange(name, apiField string, live *bool, desired *config.Bool) (Change, *bool, error) {
	if desired == nil {
		return Change{}, nil, nil
	}
	if live == nil {
		return Change{}, nil, fmt.Errorf("response omitted %s", apiField)
	}
	want := bool(*desired)
	if *live == want {
		return Change{}, nil, nil
	}
	return Change{
		Resource: "repository",
		Name:     name,
		Kind:     ChangeUpdate,
		Summary:  fmt.Sprintf("%t -> %t", *live, want),
	}, &want, nil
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
