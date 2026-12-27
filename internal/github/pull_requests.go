package github

import (
	"fmt"

	"github.com/kurtisvg/github-iac/internal/config"
)

const mergePermHint = " (token may require Administration: Read and write)"

type mergeMapping[T comparable] struct {
	setting    T
	title, msg string
}

var mergeCommitMappings = []mergeMapping[config.MergeCommit]{
	{setting: config.MergeCommitDefault, title: "MERGE_MESSAGE", msg: "PR_TITLE"},
	{setting: config.MergeCommitPRTitle, title: "PR_TITLE", msg: "BLANK"},
	{setting: config.MergeCommitPRTitleAndDescription, title: "PR_TITLE", msg: "PR_BODY"},
}

var squashMergeMappings = []mergeMapping[config.SquashMerge]{
	{setting: config.SquashMergeDefault, title: "COMMIT_OR_PR_TITLE", msg: "COMMIT_MESSAGES"},
	{setting: config.SquashMergePRTitle, title: "PR_TITLE", msg: "BLANK"},
	{setting: config.SquashMergePRTitleAndCommits, title: "PR_TITLE", msg: "COMMIT_MESSAGES"},
	{setting: config.SquashMergePRTitleAndDescription, title: "PR_TITLE", msg: "PR_BODY"},
}

func diffPullRequests(live repoResponse, pr *config.PullRequestsConfig) ([]Change, error) {
	var changes []Change

	if pr.MergeCommit != nil {
		want, err := config.ParseMergeCommit(pr.MergeCommit.String())
		if err != nil {
			return nil, err
		}
		cur, err := liveMergeCommit(live)
		if err != nil {
			return nil, err
		}
		if ch, changed := stringChange("pull_requests.merge_commit", cur.String(), want.String()); changed {
			changes = append(changes, ch)
		}
	}
	if pr.SquashMerge != nil {
		want, err := config.ParseSquashMerge(pr.SquashMerge.String())
		if err != nil {
			return nil, err
		}
		cur, err := liveSquashMerge(live)
		if err != nil {
			return nil, err
		}
		if ch, changed := stringChange("pull_requests.squash_merge", cur.String(), want.String()); changed {
			changes = append(changes, ch)
		}
	}

	for _, chk := range []struct {
		name, apiField string
		live           *bool
		want           *config.Bool
	}{
		{"pull_requests.rebase_merge", "allow_rebase_merge", live.AllowRebaseMerge, pr.RebaseMerge},
		{"pull_requests.suggest_update", "allow_update_branch", live.AllowUpdateBranch, pr.SuggestUpdate},
		{"pull_requests.allow_auto_merge", "allow_auto_merge", live.AllowAutoMerge, pr.AllowAutoMerge},
		{"pull_requests.delete_branch_on_merge", "delete_branch_on_merge", live.DeleteBranchOnMerge, pr.DeleteBranchOnMerge},
	} {
		ch, changed, err := boolChange(chk.name, chk.apiField, chk.live, chk.want)
		if err != nil {
			return nil, fmt.Errorf("%w%s", err, mergePermHint)
		}
		if changed {
			changes = append(changes, ch)
		}
	}
	return changes, nil
}

func applyPullRequestsPatch(patch *repoPatch, pr *config.PullRequestsConfig) {
	if pr.MergeCommit != nil {
		allow, title, msg := toGitHubMergeFields(*pr.MergeCommit, mergeCommitMappings)
		patch.AllowMergeCommit = &allow
		if allow {
			patch.MergeCommitTitle = &title
			patch.MergeCommitMessage = &msg
		}
	}
	if pr.SquashMerge != nil {
		allow, title, msg := toGitHubMergeFields(*pr.SquashMerge, squashMergeMappings)
		patch.AllowSquashMerge = &allow
		if allow {
			patch.SquashMergeCommitTitle = &title
			patch.SquashMergeCommitMessage = &msg
		}
	}
	patch.AllowRebaseMerge = toBoolPtr(pr.RebaseMerge)
	patch.AllowUpdateBranch = toBoolPtr(pr.SuggestUpdate)
	patch.AllowAutoMerge = toBoolPtr(pr.AllowAutoMerge)
	patch.DeleteBranchOnMerge = toBoolPtr(pr.DeleteBranchOnMerge)
}

func liveMergeCommit(live repoResponse) (config.MergeCommit, error) {
	return fromGitHubMergeFields("merge", [3]string{"allow_merge_commit", "merge_commit_title", "merge_commit_message"},
		live.AllowMergeCommit, live.MergeCommitTitle, live.MergeCommitMessage, config.MergeCommitDisabled, mergeCommitMappings)
}

func liveSquashMerge(live repoResponse) (config.SquashMerge, error) {
	return fromGitHubMergeFields("squash", [3]string{"allow_squash_merge", "squash_merge_commit_title", "squash_merge_commit_message"},
		live.AllowSquashMerge, live.SquashMergeCommitTitle, live.SquashMergeCommitMessage, config.SquashMergeDisabled, squashMergeMappings)
}

func fromGitHubMergeFields[T comparable](
	kind string, fields [3]string, allow *bool, title, msg *string, disabled T, table []mergeMapping[T],
) (T, error) {
	var zero T
	if allow == nil {
		return zero, fmt.Errorf("response omitted %s%s", fields[0], mergePermHint)
	}
	if !*allow {
		return disabled, nil
	}
	if title == nil {
		return zero, fmt.Errorf("response omitted %s%s", fields[1], mergePermHint)
	}
	if msg == nil {
		return zero, fmt.Errorf("response omitted %s%s", fields[2], mergePermHint)
	}
	for _, m := range table {
		if *title == m.title && *msg == m.msg {
			return m.setting, nil
		}
	}
	return zero, fmt.Errorf("unsupported live %s commit format (%q, %q)", kind, *title, *msg)
}

func toGitHubMergeFields[T comparable](val T, table []mergeMapping[T]) (allow bool, title, msg string) {
	for _, m := range table {
		if m.setting == val {
			return true, m.title, m.msg
		}
	}
	return false, "", ""
}
