package config

import (
	"errors"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestPullRequestsParseAndMarshal(t *testing.T) {
	t.Parallel()

	t.Run("valid pull_requests round-trips through Marshal and Parse", func(t *testing.T) {
		t.Parallel()
		input := `version: 1
repository:
  pull_requests:
    merge_commit: disabled
    squash_merge: pr_title_and_description
    rebase_merge: false
    suggest_update: true
    allow_auto_merge: true
    delete_branch_on_merge: true
`
		cfg, err := Parse(".github/config.yaml", []byte(input))
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		pr := cfg.Repository.PullRequests
		if pr == nil || *pr.MergeCommit != MergeCommitDisabled ||
			*pr.SquashMerge != SquashMergePRTitleAndDescription ||
			*pr.RebaseMerge || !*pr.SuggestUpdate || !*pr.AllowAutoMerge || !*pr.DeleteBranchOnMerge {
			t.Fatalf("unexpected PullRequestsConfig: %+v", pr)
		}
		if pr.MergeCommit.Enabled() || !pr.SquashMerge.Enabled() ||
			pr.MergeCommit.String() != "disabled" || pr.SquashMerge.String() != "pr_title_and_description" {
			t.Fatalf("unexpected enum helper results")
		}

		out, err := Marshal(cfg)
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}
		for _, want := range []string{
			"merge_commit: disabled",
			"squash_merge: pr_title_and_description",
			"suggest_update: true",
			"allow_auto_merge: true",
		} {
			if !strings.Contains(string(out), want) {
				t.Fatalf("missing %q in YAML:\n%s", want, out)
			}
		}
	})

	t.Run("all valid enum spellings, null unmanaged, Validate, and receiver stability", func(t *testing.T) {
		t.Parallel()
		for _, mc := range []string{"disabled", "default", "pr_title", "pr_title_and_description"} {
			if _, err := Parse(".github/config.yaml", []byte("version: 1\nrepository:\n  pull_requests:\n    merge_commit: "+mc+"\n")); err != nil {
				t.Fatalf("merge_commit=%s failed: %v", mc, err)
			}
		}
		for _, sm := range []string{"disabled", "default", "pr_title", "pr_title_and_commits", "pr_title_and_description"} {
			if _, err := Parse(".github/config.yaml", []byte("version: 1\nrepository:\n  pull_requests:\n    squash_merge: "+sm+"\n")); err != nil {
				t.Fatalf("squash_merge=%s failed: %v", sm, err)
			}
		}

		nullCfg, err := Parse(".github/config.yaml", []byte("version: 1\nrepository:\n  pull_requests:\n    allow_auto_merge: null\n"))
		if err != nil || nullCfg.Repository.PullRequests.AllowAutoMerge != nil {
			t.Fatalf("null field got (%+v, %v)", nullCfg, err)
		}
		if err := nullCfg.Repository.PullRequests.Validate(); err != nil {
			t.Fatalf("Validate failed: %v", err)
		}

		var zeroMC MergeCommit
		var zeroSM SquashMerge
		if _, err := zeroMC.MarshalText(); err == nil {
			t.Fatal("expected MarshalText error for zero MergeCommit")
		}
		if _, err := zeroSM.MarshalText(); err == nil {
			t.Fatal("expected MarshalText error for zero SquashMerge")
		}
		if err := (&PullRequestsConfig{MergeCommit: &zeroMC}).Validate(); err == nil {
			t.Fatal("expected Validate error for zero MergeCommit")
		}
		if err := (&PullRequestsConfig{SquashMerge: &zeroSM}).Validate(); err == nil {
			t.Fatal("expected Validate error for zero SquashMerge")
		}

		mc := MergeCommitDefault
		if err := mc.UnmarshalYAML(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ""}); err == nil || mc != MergeCommitDefault {
			t.Fatalf("mc after rejected empty = (%v, %v)", mc, err)
		}
		sm := SquashMergeDefault
		if err := sm.UnmarshalYAML(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ""}); err == nil || sm != SquashMergeDefault {
			t.Fatalf("sm after rejected empty = (%v, %v)", sm, err)
		}
	})

	invalid := []struct {
		name, input, wantField, wantSubstr string
		wantLine                           int
	}{
		{
			name:       "all three merge methods disabled",
			input:      "version: 1\nrepository:\n  pull_requests:\n    merge_commit: disabled\n    squash_merge: disabled\n    rebase_merge: false\n",
			wantField:  "repository.pull_requests",
			wantSubstr: "at least one merge method",
		},
		{
			name:       "invalid merge_commit value",
			input:      "version: 1\nrepository:\n  pull_requests:\n    merge_commit: pr_title_and_commits\n",
			wantSubstr: "invalid merge_commit",
			wantLine:   4,
		},
		{
			name:       "boolean merge_commit rejected",
			input:      "version: 1\nrepository:\n  pull_requests:\n    merge_commit: false\n",
			wantSubstr: "merge_commit must be a string",
			wantLine:   4,
		},
		{
			name:       "invalid squash_merge value",
			input:      "version: 1\nrepository:\n  pull_requests:\n    squash_merge: PR_TITLE\n",
			wantSubstr: "invalid squash_merge",
			wantLine:   4,
		},
		{
			name:       "boolean squash_merge rejected",
			input:      "version: 1\nrepository:\n  pull_requests:\n    squash_merge: true\n",
			wantSubstr: "squash_merge must be a string",
			wantLine:   4,
		},
	}

	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse(".github/config.yaml", []byte(tc.input))
			var valErrs ValidationErrors
			if !errors.As(err, &valErrs) || len(valErrs) == 0 {
				t.Fatalf("expected ValidationErrors, got %v", err)
			}
			for _, ve := range valErrs {
				if (tc.wantLine == 0 || ve.Line == tc.wantLine) &&
					(tc.wantField == "" || ve.Field == tc.wantField) &&
					strings.Contains(ve.Message, tc.wantSubstr) {
					return
				}
			}
			t.Errorf("no error matched (line=%d, field=%q, substr=%q); got:\n%s",
				tc.wantLine, tc.wantField, tc.wantSubstr, valErrs.Error())
		})
	}
}
