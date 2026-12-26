package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Apply writes the planned changes in cs to GitHub and verifies the response.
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

	var updated repoSettings
	path := "/repos/" + c.repo.String()
	if err := c.makeRequest(ctx, http.MethodPatch, path, cs.repoPatch, &updated); err != nil {
		return err
	}

	var actual string
	if updated.Description != nil {
		actual = *updated.Description
	}
	if actual != *cs.repoPatch.Description {
		return fmt.Errorf(
			"github PATCH %s: applied description %q does not match desired %q",
			path, actual, *cs.repoPatch.Description,
		)
	}
	return nil
}
