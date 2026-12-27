package github

import (
	"context"
	"fmt"
	"net/http"

	"github.com/kurtisvg/github-iac/internal/config"
)

// Export fetches live GitHub settings for the repository and builds a
// validated Config.
func (c *Client) Export(ctx context.Context) (config.Config, error) {
	var live repoResponse
	if err := c.makeRequest(ctx, http.MethodGet, "/repos/"+c.repo.String(), nil, &live); err != nil {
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
	return config.Config{Version: 1, Repository: repoCfg}, nil
}

func toConfigBool(v *bool) *config.Bool {
	if v == nil {
		return nil
	}
	b := config.Bool(*v)
	return &b
}
