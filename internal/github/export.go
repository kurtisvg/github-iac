package github

import (
	"context"
	"fmt"
	"net/http"

	"github.com/kurtisvg/github-iac/internal/config"
)

// Export fetches live GitHub settings for the repository and builds a
// validated Config. Empty or unset descriptions are omitted.
func (c *Client) Export(ctx context.Context) (config.Config, error) {
	var live repoSettings
	if err := c.makeRequest(ctx, http.MethodGet, "/repos/"+c.repo.String(), nil, &live); err != nil {
		return config.Config{}, err
	}

	cfg := config.Config{Version: 1}
	if live.Description != nil && *live.Description != "" {
		desc, err := config.ParseDescription(*live.Description)
		if err != nil {
			return config.Config{}, fmt.Errorf("export %s: repository.description: %w", c.repo, err)
		}
		cfg.Repository = &config.RepositoryConfig{Description: &desc}
	}
	return cfg, nil
}
