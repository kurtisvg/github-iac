package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Apply writes the planned changes in cs to GitHub and verifies the response
// against the desired settings.
func (c *Client) Apply(ctx context.Context, cs ChangeSet) error {
	if cs.Repo != c.repo {
		return fmt.Errorf("changeset targets %q, but client is bound to %s", cs.Repo, c.repo)
	}
	if cs.Empty() != (cs.repoPatch == nil) {
		return errors.New("changeset is inconsistent; create it with Plan")
	}
	if cs.Empty() {
		return nil
	}

	var updated repoResponse
	path := "/repos/" + c.repo.String()
	if err := c.makeRequest(ctx, http.MethodPatch, path, cs.repoPatch, &updated); err != nil {
		return err
	}

	remaining, _, err := diffRepo(updated, cs.desiredRepo)
	if err != nil {
		return fmt.Errorf("github PATCH %s: %w", path, err)
	}
	if len(remaining) > 0 {
		return fmt.Errorf("github PATCH %s: applied settings still differ: %s", path, remaining[0])
	}
	return nil
}
