package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/kurtisvg/github-iac/internal/config"
)

type pullRequestParamsResponse struct {
	RequiredApprovingReviewCount               *int              `json:"required_approving_review_count"`
	DismissStaleReviewsOnPush                  *bool             `json:"dismiss_stale_reviews_on_push"`
	RequireCodeOwnerReview                     *bool             `json:"require_code_owner_review"`
	RequireLastPushApproval                    *bool             `json:"require_last_push_approval"`
	RequiredReviewThreadResolution             *bool             `json:"required_review_thread_resolution"`
	RequireExtraApprovalForUnattributedChanges *bool             `json:"require_extra_approval_for_unattributed_changes,omitempty"`
	AllowedMergeMethods                        []string          `json:"allowed_merge_methods,omitempty"`
	RequiredReviewers                          []json.RawMessage `json:"required_reviewers,omitempty"`
	AutomaticCopilotCodeReviewEnabled          *bool             `json:"automatic_copilot_code_review_enabled,omitempty"`
}

func parsePullRequestRule(name string, raw json.RawMessage) (*config.PullRequestRuleConfig, error) {
	if !hasNonNullJSON(raw) {
		return nil, fmt.Errorf("ruleset %q: pull_request rule omitted parameters", name)
	}
	var p pullRequestParamsResponse
	if err := decodeStrictJSON(raw, &p); err != nil {
		return nil, fmt.Errorf("ruleset %q: unsupported pull_request parameters: %w", name, err)
	}
	if p.RequiredApprovingReviewCount == nil || p.DismissStaleReviewsOnPush == nil ||
		p.RequireCodeOwnerReview == nil || p.RequireLastPushApproval == nil ||
		p.RequiredReviewThreadResolution == nil {
		return nil, fmt.Errorf("ruleset %q: pull_request rule omitted required parameters", name)
	}
	if len(p.RequiredReviewers) > 0 {
		return nil, fmt.Errorf("ruleset %q: unsupported non-empty pull_request.required_reviewers", name)
	}
	if p.AutomaticCopilotCodeReviewEnabled != nil && *p.AutomaticCopilotCodeReviewEnabled {
		return nil, fmt.Errorf("ruleset %q: unsupported pull_request.automatic_copilot_code_review_enabled", name)
	}
	approvals, err := config.ParseApprovalCount(*p.RequiredApprovingReviewCount)
	if err != nil {
		return nil, fmt.Errorf("ruleset %q: pull_request: %w", name, err)
	}
	out := &config.PullRequestRuleConfig{
		RequiredApprovals:                          approvals,
		DismissStaleReviews:                        config.Bool(*p.DismissStaleReviewsOnPush),
		RequireCodeOwnerReview:                     config.Bool(*p.RequireCodeOwnerReview),
		RequireLastPushApproval:                    config.Bool(*p.RequireLastPushApproval),
		RequireConversationResolution:              config.Bool(*p.RequiredReviewThreadResolution),
		RequireExtraApprovalForUnattributedChanges: toConfigBool(p.RequireExtraApprovalForUnattributedChanges),
	}
	if p.AllowedMergeMethods != nil {
		methods := make(config.MergeMethods, 0, len(p.AllowedMergeMethods))
		for _, rawMethod := range p.AllowedMergeMethods {
			m, err := config.ParseMergeMethod(rawMethod)
			if err != nil {
				return nil, fmt.Errorf("ruleset %q: pull_request.allowed_merge_methods: %w", name, err)
			}
			methods = append(methods, m)
		}
		out.AllowedMergeMethods = &methods
	}
	if err := out.Validate(); err != nil {
		return nil, fmt.Errorf("ruleset %q: pull_request: %w", name, err)
	}
	return out, nil
}

func encodePullRequestRule(pr *config.PullRequestRuleConfig) (ruleResponse, error) {
	approvals := int(pr.RequiredApprovals)
	dismiss := bool(pr.DismissStaleReviews)
	codeOwner := bool(pr.RequireCodeOwnerReview)
	lastPush := bool(pr.RequireLastPushApproval)
	threads := bool(pr.RequireConversationResolution)
	params := pullRequestParamsResponse{
		RequiredApprovingReviewCount:   &approvals,
		DismissStaleReviewsOnPush:      &dismiss,
		RequireCodeOwnerReview:         &codeOwner,
		RequireLastPushApproval:        &lastPush,
		RequiredReviewThreadResolution: &threads,
	}
	if pr.RequireExtraApprovalForUnattributedChanges != nil {
		v := bool(*pr.RequireExtraApprovalForUnattributedChanges)
		params.RequireExtraApprovalForUnattributedChanges = &v
	}
	if pr.AllowedMergeMethods != nil {
		methods := make([]string, len(*pr.AllowedMergeMethods))
		for i, m := range *pr.AllowedMergeMethods {
			methods[i] = m.String()
		}
		params.AllowedMergeMethods = methods
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return ruleResponse{}, err
	}
	return ruleResponse{Type: "pull_request", Parameters: raw}, nil
}

func carryForwardOptionalPR(live, want config.RulesetConfig) config.RulesetConfig {
	if live.Rules.PullRequest == nil || want.Rules.PullRequest == nil {
		return want
	}
	pr := *want.Rules.PullRequest
	if pr.RequireExtraApprovalForUnattributedChanges == nil && live.Rules.PullRequest.RequireExtraApprovalForUnattributedChanges != nil {
		v := *live.Rules.PullRequest.RequireExtraApprovalForUnattributedChanges
		pr.RequireExtraApprovalForUnattributedChanges = &v
	}
	if pr.AllowedMergeMethods == nil && live.Rules.PullRequest.AllowedMergeMethods != nil {
		cp := slices.Clone(*live.Rules.PullRequest.AllowedMergeMethods)
		pr.AllowedMergeMethods = &cp
	}
	want.Rules.PullRequest = &pr
	return want
}

func diffPullRequestRule(live, want *config.PullRequestRuleConfig) []string {
	if live == nil && want == nil {
		return nil
	}
	if live == nil {
		return []string{"pull_request (added)"}
	}
	if want == nil {
		return []string{"pull_request (removed)"}
	}
	var diffs []string
	if live.RequiredApprovals != want.RequiredApprovals {
		diffs = append(diffs, fmt.Sprintf("pull_request.required_approvals %d -> %d", live.RequiredApprovals, want.RequiredApprovals))
	}
	if live.DismissStaleReviews != want.DismissStaleReviews {
		diffs = append(diffs, fmt.Sprintf("pull_request.dismiss_stale_reviews %t -> %t", live.DismissStaleReviews, want.DismissStaleReviews))
	}
	if live.RequireCodeOwnerReview != want.RequireCodeOwnerReview {
		diffs = append(diffs, fmt.Sprintf("pull_request.require_code_owner_review %t -> %t", live.RequireCodeOwnerReview, want.RequireCodeOwnerReview))
	}
	if live.RequireLastPushApproval != want.RequireLastPushApproval {
		diffs = append(diffs, fmt.Sprintf("pull_request.require_last_push_approval %t -> %t", live.RequireLastPushApproval, want.RequireLastPushApproval))
	}
	if live.RequireConversationResolution != want.RequireConversationResolution {
		diffs = append(diffs, fmt.Sprintf("pull_request.require_conversation_resolution %t -> %t", live.RequireConversationResolution, want.RequireConversationResolution))
	}
	if want.RequireExtraApprovalForUnattributedChanges != nil &&
		(live.RequireExtraApprovalForUnattributedChanges == nil || *live.RequireExtraApprovalForUnattributedChanges != *want.RequireExtraApprovalForUnattributedChanges) {
		diffs = append(diffs, "pull_request.require_extra_approval_for_unattributed_changes")
	}
	if want.AllowedMergeMethods != nil &&
		(live.AllowedMergeMethods == nil || !mergeMethodsEqual(*live.AllowedMergeMethods, *want.AllowedMergeMethods)) {
		diffs = append(diffs, fmt.Sprintf("pull_request.allowed_merge_methods -> [%s]", joinMergeMethods(*want.AllowedMergeMethods)))
	}
	return diffs
}

func mergeMethodsEqual(a, b config.MergeMethods) bool {
	norm := func(ms config.MergeMethods) []string {
		out := make([]string, len(ms))
		for i, m := range ms {
			out[i] = m.String()
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(norm(a), norm(b))
}

func joinMergeMethods(ms config.MergeMethods) string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.String()
	}
	return strings.Join(out, ", ")
}

type statusChecksParamsResponse struct {
	StrictRequiredStatusChecksPolicy *bool                     `json:"strict_required_status_checks_policy"`
	DoNotEnforceOnCreate             *bool                     `json:"do_not_enforce_on_create,omitempty"`
	RequiredStatusChecks             []statusCheckItemResponse `json:"required_status_checks"`
}

type statusCheckItemResponse struct {
	Context       string `json:"context"`
	IntegrationID *int64 `json:"integration_id,omitempty"`
}

type githubAppResponse struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
}

func (c *Client) resolveAppSlug(ctx context.Context, slug string, cache map[string]int64) (int64, error) {
	if id, ok := cache[slug]; ok {
		return id, nil
	}
	path := "/apps/" + url.PathEscape(slug)
	resp, err := requestJSON[githubAppResponse](ctx, c, http.MethodGet, path, nil, nil)
	if err != nil {
		return 0, fmt.Errorf("resolve GitHub App %q: %w", slug, err)
	}
	if resp.ID <= 0 || resp.Slug != slug {
		return 0, fmt.Errorf("resolve GitHub App %q: unexpected response (%d, %q)", slug, resp.ID, resp.Slug)
	}
	cache[slug] = resp.ID
	return resp.ID, nil
}

func (c *Client) resolveRulesetApps(ctx context.Context, name string, cfg config.RulesetConfig, cache map[string]int64) (config.RulesetConfig, error) {
	if cfg.Rules.StatusChecks == nil {
		return cfg, nil
	}
	sc := *cfg.Rules.StatusChecks
	checks := make(config.StatusChecks, len(sc.Checks))
	for i, item := range sc.Checks {
		if item.App != nil && item.App.ID() == 0 {
			id, err := c.resolveAppSlug(ctx, item.App.Slug(), cache)
			if err != nil {
				return config.RulesetConfig{}, fmt.Errorf("ruleset %q: %w", name, err)
			}
			resolved, err := config.ParseStatusAppID(id)
			if err != nil {
				return config.RulesetConfig{}, fmt.Errorf("ruleset %q: %w", name, err)
			}
			item.App = &resolved
		}
		checks[i] = item
	}
	sc.Checks = checks
	if err := sc.Validate(); err != nil {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: rules.status_checks: %w", name, err)
	}
	cfg.Rules.StatusChecks = &sc
	return cfg, nil
}

func parseStatusChecksRule(name string, raw json.RawMessage) (*config.StatusChecksRuleConfig, error) {
	if !hasNonNullJSON(raw) {
		return nil, fmt.Errorf("ruleset %q: required_status_checks rule omitted parameters", name)
	}
	var p statusChecksParamsResponse
	if err := decodeStrictJSON(raw, &p); err != nil {
		return nil, fmt.Errorf("ruleset %q: unsupported required_status_checks parameters: %w", name, err)
	}
	if p.StrictRequiredStatusChecksPolicy == nil {
		return nil, fmt.Errorf("ruleset %q: required_status_checks omitted strict_required_status_checks_policy", name)
	}
	if p.DoNotEnforceOnCreate != nil && *p.DoNotEnforceOnCreate {
		return nil, fmt.Errorf("ruleset %q: unsupported required_status_checks.do_not_enforce_on_create", name)
	}
	checks := make(config.StatusChecks, 0, len(p.RequiredStatusChecks))
	for _, item := range p.RequiredStatusChecks {
		sc := config.StatusCheck{Name: item.Context}
		if item.IntegrationID != nil {
			app, err := config.ParseStatusAppID(*item.IntegrationID)
			if err != nil {
				return nil, fmt.Errorf("ruleset %q: status check %q: %w", name, item.Context, err)
			}
			sc.App = &app
		}
		checks = append(checks, sc)
	}
	out := &config.StatusChecksRuleConfig{
		RequireUpToDate: config.Bool(*p.StrictRequiredStatusChecksPolicy),
		Checks:          checks,
	}
	if err := out.Validate(); err != nil {
		return nil, fmt.Errorf("ruleset %q: required_status_checks: %w", name, err)
	}
	return out, nil
}

func encodeStatusChecksRule(sc *config.StatusChecksRuleConfig) (ruleResponse, error) {
	strict := bool(sc.RequireUpToDate)
	doNotEnforce := false
	items := make([]statusCheckItemResponse, len(sc.Checks))
	for i, c := range sc.Checks {
		item := statusCheckItemResponse{Context: c.Name}
		if c.App != nil {
			id := c.App.ID()
			if id <= 0 {
				return ruleResponse{}, fmt.Errorf("status check %q has unresolved app %q", c.Name, c.App.Slug())
			}
			item.IntegrationID = &id
		}
		items[i] = item
	}
	raw, err := json.Marshal(statusChecksParamsResponse{
		StrictRequiredStatusChecksPolicy: &strict,
		DoNotEnforceOnCreate:             &doNotEnforce,
		RequiredStatusChecks:             items,
	})
	if err != nil {
		return ruleResponse{}, err
	}
	return ruleResponse{Type: "required_status_checks", Parameters: raw}, nil
}

func diffStatusChecksRule(live, want *config.StatusChecksRuleConfig) []string {
	if live == nil && want == nil {
		return nil
	}
	if live == nil {
		return []string{"status_checks (added)"}
	}
	if want == nil {
		return []string{"status_checks (removed)"}
	}
	var diffs []string
	if live.RequireUpToDate != want.RequireUpToDate {
		diffs = append(diffs, fmt.Sprintf("status_checks.require_up_to_date %t -> %t", live.RequireUpToDate, want.RequireUpToDate))
	}
	if !statusChecksEqual(live.Checks, want.Checks) {
		diffs = append(diffs, "status_checks.checks")
	}
	return diffs
}

func statusChecksEqual(a, b config.StatusChecks) bool {
	norm := func(cs config.StatusChecks) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			if c.App == nil {
				out[i] = c.Name + "\x00"
			} else {
				out[i] = fmt.Sprintf("%s\x00%d", c.Name, c.App.ID())
			}
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(norm(a), norm(b))
}
