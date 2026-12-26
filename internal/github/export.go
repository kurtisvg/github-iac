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
	var live repoSettings
	if err := c.makeRequest(ctx, http.MethodGet, "/repos/"+c.repo.String(), nil, &live); err != nil {
		return config.Config{}, err
	}

	var rawDesc string
	if live.Description != nil {
		rawDesc = *live.Description
	}
	desc, err := config.ParseDescription(rawDesc)
	if err != nil {
		return config.Config{}, fmt.Errorf("export %s: repository.description: %w", c.repo, err)
	}
	return config.Config{
		Version:    1,
		Repository: &config.RepositoryConfig{Description: &desc},
	}, nil
}
