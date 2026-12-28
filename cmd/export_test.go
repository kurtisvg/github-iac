package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kurtisvg/github-iac/internal/config"
	"github.com/kurtisvg/github-iac/internal/github"
)

func TestExportCommand(t *testing.T) {
	t.Run("writes valid YAML to stdout", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"description": "Decentralized CLI",
					"homepage":    "https://example.com",
					"has_issues":  true,
					"has_wiki":    false,
				})
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/actions/permissions/workflow":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"default_workflow_permissions":     "read",
					"can_approve_pull_request_reviews": false,
				})
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/labels":
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"name": "bug", "color": "d73a4a", "description": "Broken"},
				})
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/rulesets":
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"id": 1, "name": "main", "target": "branch", "source_type": "Repository"},
				})
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/rulesets/1":
				_, _ = w.Write([]byte(`{"id":1,"name":"main","source_type":"Repository","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~DEFAULT_BRANCH"],"exclude":[]}},"rules":[]}`))
			default:
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
		}))
		defer srv.Close()

		t.Setenv("GITHUB_TOKEN", "test-token")
		var stdout, stderr bytes.Buffer
		c := newExportCommand(github.WithBaseURL(srv.URL), github.WithHTTPClient(srv.Client()))
		c.SetOut(&stdout)
		c.SetErr(&stderr)
		c.SetArgs([]string{"--repo", "kurtisvg/github-iac"})

		if err := c.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		desc := config.Description("Decentralized CLI")
		hp := config.Homepage("https://example.com")
		issues, wiki := config.Bool(true), config.Bool(false)
		readPerm := config.WorkflowPermissionsRead
		canApprove := config.Bool(false)
		bugDesc := config.LabelDescription("Broken")
		want := config.Config{
			Version: 1,
			Repository: &config.RepositoryConfig{
				Description: &desc,
				Homepage:    &hp,
				Features: &config.FeaturesConfig{
					Issues: &issues,
					Wiki:   &wiki,
				},
			},
			Actions: &config.ActionsConfig{
				DefaultWorkflowPermissions: &readPerm,
				AllowCreateAndApprovePRs:   &canApprove,
			},
			Labels: &config.LabelsConfig{
				"bug": {Color: "d73a4a", Description: &bugDesc},
			},
			Rulesets: &config.Rulesets{
				"main": {
					Type:        config.RulesetTypeBranch,
					Enforcement: config.RulesetEnforcementActive,
					Include:     config.RefPatterns{"~DEFAULT_BRANCH"},
				},
			},
		}
		got, err := config.Parse(".github/config.yaml", stdout.Bytes())
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("parsed stdout = (%+v, %v), want %+v\nraw:\n%s", got, err, want, stdout.String())
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty", stderr.String())
		}
	})

	t.Run("error cases write nothing to stdout", func(t *testing.T) {
		t.Run("missing GITHUB_TOKEN", func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "")
			var stdout bytes.Buffer
			c := NewCommand()
			c.SetOut(&stdout)
			c.SetErr(&bytes.Buffer{})
			c.SetArgs([]string{"export", "--repo", "kurtisvg/github-iac"})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
				t.Fatalf("got %v", err)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})

		t.Run("propagates API error", func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
			}))
			defer srv.Close()

			t.Setenv("GITHUB_TOKEN", "bad-tok")
			var stdout bytes.Buffer
			c := newExportCommand(github.WithBaseURL(srv.URL), github.WithHTTPClient(srv.Client()))
			c.SilenceUsage = true
			c.SilenceErrors = true
			c.SetOut(&stdout)
			c.SetErr(&bytes.Buffer{})
			c.SetArgs([]string{"--repo", "kurtisvg/github-iac"})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "Bad credentials") {
				t.Fatalf("got %v", err)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})

		t.Run("fails closed on unsafe live description", func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"description":"line1\nline2"}`))
			}))
			defer srv.Close()

			t.Setenv("GITHUB_TOKEN", "test-token")
			var stdout bytes.Buffer
			c := newExportCommand(github.WithBaseURL(srv.URL), github.WithHTTPClient(srv.Client()))
			c.SilenceUsage = true
			c.SilenceErrors = true
			c.SetOut(&stdout)
			c.SetErr(&bytes.Buffer{})
			c.SetArgs([]string{"--repo", "kurtisvg/github-iac"})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "repository.description") {
				t.Fatalf("got %v, want repository.description error", err)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})
	})
}
