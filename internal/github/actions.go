package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/kurtisvg/github-iac/internal/config"
)

const workflowPermissionsPathSuffix = "/actions/permissions/workflow"

type workflowPermissions struct {
	DefaultWorkflowPermissions   *string `json:"default_workflow_permissions,omitempty"`
	CanApprovePullRequestReviews *bool   `json:"can_approve_pull_request_reviews,omitempty"`
}

func hasActionsSettings(a *config.ActionsConfig) bool {
	return a != nil && (a.DefaultWorkflowPermissions != nil || a.AllowCreateAndApprovePRs != nil)
}

func (c *Client) getWorkflowPermissions(ctx context.Context) (workflowPermissions, error) {
	return requestJSON[workflowPermissions](ctx, c, http.MethodGet, "/repos/"+c.repo.String()+workflowPermissionsPathSuffix, nil, nil)
}

func (c *Client) putWorkflowPermissions(ctx context.Context, patch *workflowPermissions) error {
	_, err := c.makeRequest(ctx, http.MethodPut, "/repos/"+c.repo.String()+workflowPermissionsPathSuffix, nil, patch)
	return err
}

func (c *Client) planActions(ctx context.Context, a *config.ActionsConfig, cs *ChangeSet) error {
	if !hasActionsSettings(a) {
		return nil
	}

	path := "/repos/" + c.repo.String() + workflowPermissionsPathSuffix
	live, err := c.getWorkflowPermissions(ctx)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && !apiErr.rateLimited &&
			(apiErr.status == http.StatusForbidden || apiErr.status == http.StatusNotFound) {
			return fmt.Errorf("%w (token may require Administration: Read-only or Read and write for Actions permissions)", err)
		}
		return err
	}

	changes, err := diffActions(live, a)
	if err != nil {
		return fmt.Errorf("github GET %s: %w", path, err)
	}
	cs.Changes = append(cs.Changes, changes...)
	if len(changes) > 0 {
		patch := toWorkflowPermissions(a)
		cs.actionsPatch = &patch
		desired := *a
		cs.desiredActions = &desired
	}
	return nil
}

// diffActions compares live GitHub Actions workflow permissions against desired
// config and returns any remaining differences.
func diffActions(live workflowPermissions, desired *config.ActionsConfig) ([]Change, error) {
	var changes []Change
	if desired.DefaultWorkflowPermissions != nil {
		perm, err := config.ParseWorkflowPermissions(desired.DefaultWorkflowPermissions.String())
		if err != nil {
			return nil, err
		}
		if live.DefaultWorkflowPermissions == nil {
			return nil, fmt.Errorf("response omitted default_workflow_permissions")
		}
		livePerm, err := config.ParseWorkflowPermissions(*live.DefaultWorkflowPermissions)
		if err != nil {
			return nil, err
		}
		if livePerm != perm {
			changes = append(changes, Change{
				Resource: "actions",
				Name:     "default_workflow_permissions",
				Kind:     ChangeUpdate,
				Summary:  fmt.Sprintf("%q -> %q", livePerm, perm),
			})
		}
	}
	if desired.AllowCreateAndApprovePRs != nil {
		if live.CanApprovePullRequestReviews == nil {
			return nil, fmt.Errorf("response omitted can_approve_pull_request_reviews")
		}
		want := bool(*desired.AllowCreateAndApprovePRs)
		if *live.CanApprovePullRequestReviews != want {
			changes = append(changes, Change{
				Resource: "actions",
				Name:     "allow_create_and_approve_prs",
				Kind:     ChangeUpdate,
				Summary:  fmt.Sprintf("%t -> %t", *live.CanApprovePullRequestReviews, want),
			})
		}
	}
	return changes, nil
}

func toWorkflowPermissions(desired *config.ActionsConfig) workflowPermissions {
	var patch workflowPermissions
	if desired.DefaultWorkflowPermissions != nil {
		v := desired.DefaultWorkflowPermissions.String()
		patch.DefaultWorkflowPermissions = &v
	}
	patch.CanApprovePullRequestReviews = toBoolPtr(desired.AllowCreateAndApprovePRs)
	return patch
}

func (c *Client) applyActions(ctx context.Context, patch *workflowPermissions, desired *config.ActionsConfig) error {
	path := "/repos/" + c.repo.String() + workflowPermissionsPathSuffix
	if err := c.putWorkflowPermissions(ctx, patch); err != nil {
		return err
	}

	// PUT /actions/permissions/workflow returns 204 No Content, so re-fetch and
	// verify every managed desired field via diffActions.
	updated, err := c.getWorkflowPermissions(ctx)
	if err != nil {
		return err
	}
	remaining, err := diffActions(updated, desired)
	if err != nil {
		return fmt.Errorf("github GET %s: %w", path, err)
	}
	if len(remaining) > 0 {
		return fmt.Errorf("github GET %s: applied settings still differ: %s", path, remaining[0])
	}
	return nil
}

func (c *Client) exportActions(ctx context.Context) (*config.ActionsConfig, error) {
	live, err := c.getWorkflowPermissions(ctx)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && !apiErr.rateLimited &&
			(apiErr.status == http.StatusForbidden || apiErr.status == http.StatusNotFound || apiErr.status == http.StatusConflict) {
			return nil, nil
		}
		return nil, err
	}
	if live.DefaultWorkflowPermissions == nil && live.CanApprovePullRequestReviews == nil {
		return nil, nil
	}

	actionsCfg := &config.ActionsConfig{
		AllowCreateAndApprovePRs: toConfigBool(live.CanApprovePullRequestReviews),
	}
	if live.DefaultWorkflowPermissions != nil {
		perm, err := config.ParseWorkflowPermissions(*live.DefaultWorkflowPermissions)
		if err != nil {
			return nil, fmt.Errorf("export %s: actions.default_workflow_permissions: %w", c.repo, err)
		}
		actionsCfg.DefaultWorkflowPermissions = &perm
	}
	return actionsCfg, nil
}
