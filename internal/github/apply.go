package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
)

// Apply writes the planned changes in cs to GitHub and verifies the response
// against the desired settings.
func (c *Client) Apply(ctx context.Context, cs ChangeSet) error {
	if cs.Repo != c.repo {
		return fmt.Errorf("changeset targets %q, but client is bound to %s", cs.Repo, c.repo)
	}
	if cs.Empty() != (cs.repoPatch == nil && cs.topicsPatch == nil && cs.actionsPatch == nil && len(cs.labelOps) == 0 && len(cs.rulesetOps) == 0) {
		return errors.New("changeset is inconsistent; create it with Plan")
	}
	if cs.Empty() {
		return nil
	}

	if cs.repoPatch != nil {
		path := "/repos/" + c.repo.String()
		updated, err := c.patchRepo(ctx, cs.repoPatch)
		if err != nil {
			return err
		}
		remaining, err := diffRepo(updated, cs.desiredRepo)
		if err != nil {
			return fmt.Errorf("github PATCH %s: %w", path, err)
		}
		if len(remaining) > 0 {
			return fmt.Errorf("github PATCH %s: applied settings still differ: %s", path, remaining[0])
		}
	}

	if cs.topicsPatch != nil {
		path := "/repos/" + c.repo.String() + "/topics"
		updated, err := c.putTopics(ctx, *cs.topicsPatch)
		if err != nil {
			return err
		}
		if updated.Names == nil {
			return fmt.Errorf("github PUT %s: response omitted names", path)
		}
		if got := normalizeTopics(updated.Names); !slices.Equal(got, *cs.topicsPatch) {
			return fmt.Errorf("github PUT %s: applied topics %q do not match desired %q", path, got, *cs.topicsPatch)
		}
	}

	if cs.actionsPatch != nil {
		if err := c.applyActions(ctx, cs.actionsPatch, cs.desiredActions); err != nil {
			return err
		}
	}

	if len(cs.labelOps) > 0 {
		if err := c.applyLabels(ctx, cs.labelOps); err != nil {
			return err
		}
	}

	if len(cs.rulesetOps) > 0 {
		if err := c.applyRulesets(ctx, cs.rulesetOps, cs.rulesetLiveIDs); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) patchRepo(ctx context.Context, patch *repoPatch) (repoResponse, error) {
	return requestJSON[repoResponse](ctx, c, http.MethodPatch, "/repos/"+c.repo.String(), nil, patch)
}

func (c *Client) putTopics(ctx context.Context, names []string) (topicsPayload, error) {
	return requestJSON[topicsPayload](ctx, c, http.MethodPut, "/repos/"+c.repo.String()+"/topics", nil, topicsPayload{Names: names})
}
