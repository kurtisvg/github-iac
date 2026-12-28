package github

import (
	"encoding/json"
	"fmt"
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
