package github

import (
	"context"
	"fmt"

	"github.com/kurtisvg/github-iac/internal/config"
)

// Export fetches live GitHub settings for the repository and builds a
// validated Config.
func (c *Client) Export(ctx context.Context) (config.Config, error) {
	live, err := c.getRepo(ctx)
	if err != nil {
		return config.Config{}, err
	}

	desc, err := config.ParseDescription(derefString(live.Description))
	if err != nil {
		return config.Config{}, fmt.Errorf("export %s: repository.description: %w", c.repo, err)
	}

	homepage, err := config.ParseHomepage(derefString(live.Homepage))
	if err != nil {
		return config.Config{}, fmt.Errorf("export %s: repository.homepage: %w", c.repo, err)
	}

	repoCfg := &config.RepositoryConfig{
		Description: &desc,
		Homepage:    &homepage,
	}
	if live.Topics != nil {
		topics, err := config.ParseTopics(normalizeTopics(live.Topics))
		if err != nil {
			return config.Config{}, fmt.Errorf("export %s: repository.topics: %w", c.repo, err)
		}
		repoCfg.Topics = &topics
	}
	if live.HasIssues != nil || live.HasWiki != nil || live.HasProjects != nil {
		repoCfg.Features = &config.FeaturesConfig{
			Issues:   toConfigBool(live.HasIssues),
			Wiki:     toConfigBool(live.HasWiki),
			Projects: toConfigBool(live.HasProjects),
		}
	}
	pr, err := exportPullRequests(c.repo, live)
	if err != nil {
		return config.Config{}, err
	}
	repoCfg.PullRequests = pr

	actionsCfg, err := c.exportActions(ctx)
	if err != nil {
		return config.Config{}, err
	}
	labels, err := c.exportLabels(ctx)
	if err != nil {
		return config.Config{}, err
	}
	rulesets, err := c.exportRulesets(ctx)
	if err != nil {
		return config.Config{}, err
	}

	return config.Config{
		Version:    1,
		Repository: repoCfg,
		Actions:    actionsCfg,
		Labels:     labels,
		Rulesets:   rulesets,
	}, nil
}

func exportPullRequests(repo Repo, live repoResponse) (*config.PullRequestsConfig, error) {
	pr := &config.PullRequestsConfig{
		RebaseMerge:         toConfigBool(live.AllowRebaseMerge),
		SuggestUpdate:       toConfigBool(live.AllowUpdateBranch),
		AllowAutoMerge:      toConfigBool(live.AllowAutoMerge),
		DeleteBranchOnMerge: toConfigBool(live.DeleteBranchOnMerge),
	}
	if live.AllowMergeCommit != nil {
		mc, err := liveMergeCommit(live)
		if err != nil {
			return nil, fmt.Errorf("export %s: repository.pull_requests.merge_commit: %w", repo, err)
		}
		pr.MergeCommit = &mc
	}
	if live.AllowSquashMerge != nil {
		sm, err := liveSquashMerge(live)
		if err != nil {
			return nil, fmt.Errorf("export %s: repository.pull_requests.squash_merge: %w", repo, err)
		}
		pr.SquashMerge = &sm
	}
	if *pr == (config.PullRequestsConfig{}) {
		return nil, nil
	}
	if err := pr.Validate(); err != nil {
		return nil, fmt.Errorf("export %s: repository.pull_requests: %w", repo, err)
	}
	return pr, nil
}

func toConfigBool(v *bool) *config.Bool {
	if v == nil {
		return nil
	}
	b := config.Bool(*v)
	return &b
}
