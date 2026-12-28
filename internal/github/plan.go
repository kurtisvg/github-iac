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

// Predefined change kinds.
var (
	ChangeCreate = ChangeKind{value: "create"}
	ChangeUpdate = ChangeKind{value: "update"}
	ChangeDelete = ChangeKind{value: "delete"}
)

// String returns the change kind name.
func (k ChangeKind) String() string { return k.value }

// Symbol returns the single-character diff prefix for the change kind.
func (k ChangeKind) Symbol() string {
	switch k.value {
	case "create":
		return "+"
	case "update":
		return "~"
	case "delete":
		return "-"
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

	repoPatch      *repoPatch
	desiredRepo    *config.RepositoryConfig
	topicsPatch    *[]string
	actionsPatch   *workflowPermissions
	desiredActions *config.ActionsConfig
	labelOps       []labelOp
	rulesetOps     []rulesetOp
	rulesetLiveIDs []int64
}

// Empty reports whether no changes are planned.
func (cs ChangeSet) Empty() bool {
	return len(cs.Changes) == 0
}

// repoPatch contains only PATCH-writable managed repository settings.
// Destructive or visibility fields (private, visibility, archived) are absent.
type repoPatch struct {
	Description              *string `json:"description,omitempty"`
	Homepage                 *string `json:"homepage,omitempty"`
	HasIssues                *bool   `json:"has_issues,omitempty"`
	HasWiki                  *bool   `json:"has_wiki,omitempty"`
	HasProjects              *bool   `json:"has_projects,omitempty"`
	AllowMergeCommit         *bool   `json:"allow_merge_commit,omitempty"`
	MergeCommitTitle         *string `json:"merge_commit_title,omitempty"`
	MergeCommitMessage       *string `json:"merge_commit_message,omitempty"`
	AllowSquashMerge         *bool   `json:"allow_squash_merge,omitempty"`
	SquashMergeCommitTitle   *string `json:"squash_merge_commit_title,omitempty"`
	SquashMergeCommitMessage *string `json:"squash_merge_commit_message,omitempty"`
	AllowRebaseMerge         *bool   `json:"allow_rebase_merge,omitempty"`
	AllowUpdateBranch        *bool   `json:"allow_update_branch,omitempty"`
	AllowAutoMerge           *bool   `json:"allow_auto_merge,omitempty"`
	DeleteBranchOnMerge      *bool   `json:"delete_branch_on_merge,omitempty"`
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
	if hasRepoSettings(cfg.Repository) {
		if err := c.planRepository(ctx, cfg.Repository, &cs); err != nil {
			return ChangeSet{}, err
		}
	}
	if err := c.planActions(ctx, cfg.Actions, &cs); err != nil {
		return ChangeSet{}, err
	}
	if cfg.Labels != nil {
		labelChanges, labelOps, err := c.planLabels(ctx, *cfg.Labels)
		if err != nil {
			return ChangeSet{}, err
		}
		cs.Changes = append(cs.Changes, labelChanges...)
		cs.labelOps = labelOps
	}
	if cfg.Rulesets != nil {
		rulesetChanges, rulesetOps, liveIDs, err := c.planRulesets(ctx, *cfg.Rulesets)
		if err != nil {
			return ChangeSet{}, err
		}
		cs.Changes = append(cs.Changes, rulesetChanges...)
		cs.rulesetOps = rulesetOps
		cs.rulesetLiveIDs = liveIDs
	}
	return cs, nil
}

func (c *Client) getRepo(ctx context.Context) (repoResponse, error) {
	return requestJSON[repoResponse](ctx, c, http.MethodGet, "/repos/"+c.repo.String(), nil, nil)
}

func (c *Client) planRepository(ctx context.Context, r *config.RepositoryConfig, cs *ChangeSet) error {
	path := "/repos/" + c.repo.String()
	live, err := c.getRepo(ctx)
	if err != nil {
		return err
	}

	changes, err := diffRepo(live, r)
	if err != nil {
		return fmt.Errorf("github GET %s: %w", path, err)
	}
	cs.Changes = append(cs.Changes, changes...)
	if len(changes) > 0 {
		patch := toRepoPatch(r)
		cs.repoPatch = &patch
		desired := *r
		cs.desiredRepo = &desired
	}
	if r.Topics != nil {
		ch, desiredTopics, err := diffTopics(live.Topics, *r.Topics)
		if err != nil {
			return fmt.Errorf("github GET %s: %w", path, err)
		}
		if desiredTopics != nil {
			cs.Changes = append(cs.Changes, ch)
			cs.topicsPatch = desiredTopics
		}
	}
	return nil
}

// diffRepo compares live GitHub repository settings against desired config and
// returns any remaining differences.
func diffRepo(live repoResponse, desired *config.RepositoryConfig) ([]Change, error) {
	var changes []Change

	if d := desired.Description; d != nil {
		if ch, changed := stringChange("description", derefString(live.Description), string(*d)); changed {
			changes = append(changes, ch)
		}
	}
	if h := desired.Homepage; h != nil {
		if ch, changed := stringChange("homepage", redactURL(derefString(live.Homepage)), string(*h)); changed {
			changes = append(changes, ch)
		}
	}
	if f := desired.Features; f != nil {
		for _, chk := range []struct {
			name, apiField string
			live           *bool
			want           *config.Bool
		}{
			{"features.issues", "has_issues", live.HasIssues, f.Issues},
			{"features.wiki", "has_wiki", live.HasWiki, f.Wiki},
			{"features.projects", "has_projects", live.HasProjects, f.Projects},
		} {
			ch, changed, err := boolChange(chk.name, chk.apiField, chk.live, chk.want)
			if err != nil {
				return nil, err
			}
			if changed {
				changes = append(changes, ch)
			}
		}
	}
	if pr := desired.PullRequests; pr != nil {
		prChanges, err := diffPullRequests(live, pr)
		if err != nil {
			return nil, err
		}
		changes = append(changes, prChanges...)
	}
	return changes, nil
}

// toRepoPatch converts all managed fields in desired into a PATCH payload,
// leaving unmanaged (nil) fields omitted.
func toRepoPatch(desired *config.RepositoryConfig) repoPatch {
	var patch repoPatch
	if desired.Description != nil {
		v := string(*desired.Description)
		patch.Description = &v
	}
	if desired.Homepage != nil {
		v := string(*desired.Homepage)
		patch.Homepage = &v
	}
	if f := desired.Features; f != nil {
		patch.HasIssues = toBoolPtr(f.Issues)
		patch.HasWiki = toBoolPtr(f.Wiki)
		patch.HasProjects = toBoolPtr(f.Projects)
	}
	if pr := desired.PullRequests; pr != nil {
		applyPullRequestsPatch(&patch, pr)
	}
	return patch
}

func toBoolPtr(b *config.Bool) *bool {
	if b == nil {
		return nil
	}
	v := bool(*b)
	return &v
}

func hasRepoSettings(r *config.RepositoryConfig) bool {
	if r == nil {
		return false
	}
	if r.Description != nil || r.Homepage != nil || r.Topics != nil {
		return true
	}
	if r.Features != nil &&
		(r.Features.Issues != nil || r.Features.Wiki != nil || r.Features.Projects != nil) {
		return true
	}
	pr := r.PullRequests
	return pr != nil && (pr.MergeCommit != nil || pr.SquashMerge != nil || pr.RebaseMerge != nil ||
		pr.SuggestUpdate != nil || pr.AllowAutoMerge != nil || pr.DeleteBranchOnMerge != nil)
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

func boolChange(name, apiField string, live *bool, desired *config.Bool) (Change, bool, error) {
	if desired == nil {
		return Change{}, false, nil
	}
	if live == nil {
		return Change{}, false, fmt.Errorf("response omitted %s", apiField)
	}
	want := bool(*desired)
	if *live == want {
		return Change{}, false, nil
	}
	return Change{
		Resource: "repository",
		Name:     name,
		Kind:     ChangeUpdate,
		Summary:  fmt.Sprintf("%t -> %t", *live, want),
	}, true, nil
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
