package github

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurtisvg/github-iac/internal/config"
)

func TestPullRequestsPlanApplyExport(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}
	bTrue, bFalse := config.Bool(true), config.Bool(false)
	newClient := func(t *testing.T, fn http.HandlerFunc) *Client {
		t.Helper()
		srv := httptest.NewTLSServer(fn)
		t.Cleanup(srv.Close)
		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	t.Run("plans and applies merge_commit, squash_merge, and PR booleans", func(t *testing.T) {
		t.Parallel()
		var gotPatch map[string]any
		live := map[string]any{
			"description": "ok", "homepage": "",
			"allow_merge_commit": true, "merge_commit_title": "MERGE_MESSAGE", "merge_commit_message": "PR_TITLE",
			"allow_squash_merge": true, "squash_merge_commit_title": "COMMIT_OR_PR_TITLE", "squash_merge_commit_message": "COMMIT_MESSAGES",
			"allow_rebase_merge": true, "allow_update_branch": false, "allow_auto_merge": false, "delete_branch_on_merge": false,
		}
		c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(live)
				return
			}
			raw, _ := io.ReadAll(r.Body)
			gotPatch = nil
			_ = json.Unmarshal(raw, &gotPatch)
			for k, v := range gotPatch {
				live[k] = v
			}
			_ = json.NewEncoder(w).Encode(live)
		})

		mcDisabled, smDesc := config.MergeCommitDisabled, config.SquashMergePRTitleAndDescription
		cs, err := c.Plan(context.Background(), config.Config{
			Version: 1,
			Repository: &config.RepositoryConfig{PullRequests: &config.PullRequestsConfig{
				MergeCommit: &mcDisabled, SquashMerge: &smDesc, RebaseMerge: &bFalse,
				SuggestUpdate: &bTrue, AllowAutoMerge: &bTrue, DeleteBranchOnMerge: &bTrue,
			}},
		})
		if err != nil || len(cs.Changes) != 6 || c.Apply(context.Background(), cs) != nil {
			t.Fatalf("first Plan/Apply failed: changes=%v err=%v", cs.Changes, err)
		}
		if gotPatch["allow_merge_commit"] != false || gotPatch["merge_commit_title"] != nil ||
			gotPatch["allow_squash_merge"] != true || gotPatch["squash_merge_commit_title"] != "PR_TITLE" ||
			gotPatch["squash_merge_commit_message"] != "PR_BODY" || gotPatch["allow_update_branch"] != true ||
			gotPatch["allow_auto_merge"] != true || gotPatch["delete_branch_on_merge"] != true {
			t.Fatalf("PATCH body = %v", gotPatch)
		}

		mcDesc, smDisabled := config.MergeCommitPRTitleAndDescription, config.SquashMergeDisabled
		cs2, err := c.Plan(context.Background(), config.Config{
			Version: 1,
			Repository: &config.RepositoryConfig{PullRequests: &config.PullRequestsConfig{
				MergeCommit: &mcDesc, SquashMerge: &smDisabled,
			}},
		})
		if err != nil || c.Apply(context.Background(), cs2) != nil {
			t.Fatalf("second Plan/Apply failed: %v", err)
		}
		if gotPatch["allow_merge_commit"] != true || gotPatch["merge_commit_title"] != "PR_TITLE" ||
			gotPatch["merge_commit_message"] != "PR_BODY" || gotPatch["allow_squash_merge"] != false {
			t.Fatalf("second PATCH body = %v", gotPatch)
		}
	})

	t.Run("pins all wire mappings", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			enum       config.MergeCommit
			allow      bool
			title, msg string
		}{
			{config.MergeCommitDisabled, false, "", ""},
			{config.MergeCommitDefault, true, "MERGE_MESSAGE", "PR_TITLE"},
			{config.MergeCommitPRTitle, true, "PR_TITLE", "BLANK"},
			{config.MergeCommitPRTitleAndDescription, true, "PR_TITLE", "PR_BODY"},
		} {
			allow, title, msg := toGitHubMergeFields(tc.enum, mergeCommitMappings)
			got, err := liveMergeCommit(repoResponse{repoPatch: repoPatch{AllowMergeCommit: &allow, MergeCommitTitle: &title, MergeCommitMessage: &msg}})
			if allow != tc.allow || title != tc.title || msg != tc.msg || err != nil || got != tc.enum {
				t.Fatalf("mergeCommit(%v) = (%v,%q,%q -> %v, %v)", tc.enum, allow, title, msg, got, err)
			}
		}
		for _, tc := range []struct {
			enum       config.SquashMerge
			allow      bool
			title, msg string
		}{
			{config.SquashMergeDisabled, false, "", ""},
			{config.SquashMergeDefault, true, "COMMIT_OR_PR_TITLE", "COMMIT_MESSAGES"},
			{config.SquashMergePRTitle, true, "PR_TITLE", "BLANK"},
			{config.SquashMergePRTitleAndCommits, true, "PR_TITLE", "COMMIT_MESSAGES"},
			{config.SquashMergePRTitleAndDescription, true, "PR_TITLE", "PR_BODY"},
		} {
			allow, title, msg := toGitHubMergeFields(tc.enum, squashMergeMappings)
			got, err := liveSquashMerge(repoResponse{repoPatch: repoPatch{AllowSquashMerge: &allow, SquashMergeCommitTitle: &title, SquashMergeCommitMessage: &msg}})
			if allow != tc.allow || title != tc.title || msg != tc.msg || err != nil || got != tc.enum {
				t.Fatalf("squashMerge(%v) = (%v,%q,%q -> %v, %v)", tc.enum, allow, title, msg, got, err)
			}
		}
	})

	t.Run("plan fails closed on missing fields, zero enums, and unknown combos", func(t *testing.T) {
		t.Parallel()
		mcDef := config.MergeCommitDefault
		smDef := config.SquashMergeDefault
		var zeroMC config.MergeCommit
		var zeroSM config.SquashMerge

		for _, tc := range []struct {
			name, liveJSON string
			pr             *config.PullRequestsConfig
			wantSubstr     string
		}{
			{"omitted bool", `{}`, &config.PullRequestsConfig{AllowAutoMerge: &bTrue}, "Administration: Read and write"},
			{"omitted allow_merge_commit", `{}`, &config.PullRequestsConfig{MergeCommit: &mcDef}, "omitted allow_merge_commit"},
			{"omitted merge_commit_title", `{"allow_merge_commit":true}`, &config.PullRequestsConfig{MergeCommit: &mcDef}, "omitted merge_commit_title"},
			{"omitted merge_commit_message", `{"allow_merge_commit":true,"merge_commit_title":"PR_TITLE"}`, &config.PullRequestsConfig{MergeCommit: &mcDef}, "omitted merge_commit_message"},
			{"unknown live merge combo", `{"allow_merge_commit":true,"merge_commit_title":"MERGE_MESSAGE","merge_commit_message":"BLANK"}`, &config.PullRequestsConfig{MergeCommit: &mcDef}, "unsupported live merge commit format"},
			{"omitted allow_squash_merge", `{}`, &config.PullRequestsConfig{SquashMerge: &smDef}, "omitted allow_squash_merge"},
			{"omitted squash title", `{"allow_squash_merge":true}`, &config.PullRequestsConfig{SquashMerge: &smDef}, "omitted squash_merge_commit_title"},
			{"omitted squash message", `{"allow_squash_merge":true,"squash_merge_commit_title":"PR_TITLE"}`, &config.PullRequestsConfig{SquashMerge: &smDef}, "omitted squash_merge_commit_message"},
			{"unknown live squash combo", `{"allow_squash_merge":true,"squash_merge_commit_title":"COMMIT_OR_PR_TITLE","squash_merge_commit_message":"BLANK"}`, &config.PullRequestsConfig{SquashMerge: &smDef}, "unsupported live squash commit format"},
			{"zero MergeCommit", `{}`, &config.PullRequestsConfig{MergeCommit: &zeroMC}, "invalid merge_commit"},
			{"zero SquashMerge", `{}`, &config.PullRequestsConfig{SquashMerge: &zeroSM}, "invalid squash_merge"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				c := newClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(tc.liveJSON)) })
				if _, err := c.Plan(context.Background(), config.Config{Version: 1, Repository: &config.RepositoryConfig{PullRequests: tc.pr}}); err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("got %v, want %q", err, tc.wantSubstr)
				}
			})
		}
	})

	t.Run("verifies PATCH response via diffRepo and round-trips Export", func(t *testing.T) {
		t.Parallel()
		liveJSON := `{"description":"ok","homepage":"https://example.com","allow_merge_commit":false,"allow_squash_merge":true,"squash_merge_commit_title":"PR_TITLE","squash_merge_commit_message":"PR_BODY","allow_rebase_merge":false,"allow_update_branch":true,"allow_auto_merge":true,"delete_branch_on_merge":true}`
		var patchReply string
		c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/kurtisvg/github-iac/actions/permissions/workflow" {
				_, _ = w.Write([]byte(`{}`))
				return
			}
			if r.URL.Path == "/repos/kurtisvg/github-iac/labels" || r.URL.Path == "/repos/kurtisvg/github-iac/rulesets" {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(liveJSON))
				return
			}
			_, _ = w.Write([]byte(patchReply))
		})
		cfg, err := c.Export(context.Background())
		if err != nil || cfg.Repository.PullRequests == nil ||
			*cfg.Repository.PullRequests.MergeCommit != config.MergeCommitDisabled ||
			*cfg.Repository.PullRequests.SquashMerge != config.SquashMergePRTitleAndDescription {
			t.Fatalf("Export = (%+v, %v)", cfg.Repository, err)
		}
		raw, err := config.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		reparsed, err := config.Parse(".github/config.yaml", raw)
		if err != nil {
			t.Fatal(err)
		}
		if cs, err := c.Plan(context.Background(), reparsed); err != nil || !cs.Empty() {
			t.Fatalf("Plan(Export(live)) = (%+v, %v), want empty", cs, err)
		}

		smTitle := config.SquashMergePRTitle
		changeCS, err := c.Plan(context.Background(), config.Config{Version: 1, Repository: &config.RepositoryConfig{PullRequests: &config.PullRequestsConfig{SquashMerge: &smTitle}}})
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ reply, want string }{
			{`{}`, "omitted allow_squash_merge"},
			{`{"allow_squash_merge":true,"squash_merge_commit_title":"PR_TITLE","squash_merge_commit_message":"PR_BODY"}`, "applied settings still differ"},
		} {
			patchReply = tc.reply
			if err := c.Apply(context.Background(), changeCS); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reply=%s got %v, want %q", tc.reply, err, tc.want)
			}
		}
	})

	t.Run("Export omits unreadable or partial merge fields and rejects invalid live formats", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, body, wantErr string
			wantNilPR           bool
		}{
			{"omitted merge fields", `{"description":"ok"}`, "", true},
			{"invalid merge combo", `{"allow_merge_commit":true,"merge_commit_title":"BAD","merge_commit_message":"BAD"}`, "merge_commit", false},
			{"invalid squash combo", `{"allow_squash_merge":true,"squash_merge_commit_title":"BAD","squash_merge_commit_message":"BAD"}`, "squash_merge", false},
			{"all methods disabled", `{"allow_merge_commit":false,"allow_squash_merge":false,"allow_rebase_merge":false}`, "at least one merge method", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/repos/kurtisvg/github-iac/actions/permissions/workflow" {
						_, _ = w.Write([]byte(`{}`))
						return
					}
					if r.URL.Path == "/repos/kurtisvg/github-iac/labels" || r.URL.Path == "/repos/kurtisvg/github-iac/rulesets" {
						_, _ = w.Write([]byte(`[]`))
						return
					}
					_, _ = w.Write([]byte(tc.body))
				})
				cfg, err := c.Export(context.Background())
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("got (%+v, %v), want %q", cfg, err, tc.wantErr)
					}
					return
				}
				if err != nil || (tc.wantNilPR && cfg.Repository.PullRequests != nil) {
					t.Fatalf("got (%+v, %v), want nil PullRequests", cfg.Repository.PullRequests, err)
				}
			})
		}
	})
}
