package cmd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurtisvg/github-iac/internal/github"
)

func TestApplyCommand(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	writeCfg := func(t *testing.T, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("plans and applies description change", func(t *testing.T) {
		var patched atomic.Bool
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				_, _ = w.Write([]byte(`{"description":"old"}`))
			case http.MethodPatch:
				patched.Store(true)
				_, _ = w.Write([]byte(`{"description":"new"}`))
			default:
				t.Errorf("unexpected method: %s", r.Method)
			}
		}))
		defer srv.Close()

		t.Setenv("GITHUB_TOKEN", "test-token")
		cfgPath := writeCfg(t, "version: 1\nrepository:\n  description: new\n")

		var stdout bytes.Buffer
		c := newApplyCommand(github.WithBaseURL(srv.URL), github.WithHTTPClient(srv.Client()))
		c.SetOut(&stdout)
		c.SetArgs([]string{"--config", cfgPath, "--repo", "kurtisvg/github-iac"})

		if err := c.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !patched.Load() {
			t.Fatal("expected PATCH request")
		}
		want := "Plan for kurtisvg/github-iac:\n" +
			"  ~ repository.description: \"old\" -> \"new\"\n" +
			"Applied changes to kurtisvg/github-iac.\n"
		if stdout.String() != want {
			t.Errorf("stdout = %q, want %q", stdout.String(), want)
		}
	})

	t.Run("no changes skips PATCH", func(t *testing.T) {
		var patched atomic.Bool
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch {
				patched.Store(true)
			}
			_, _ = w.Write([]byte(`{"description":"same"}`))
		}))
		defer srv.Close()

		t.Setenv("GITHUB_TOKEN", "test-token")
		cfgPath := writeCfg(t, "version: 1\nrepository:\n  description: same\n")

		var stdout bytes.Buffer
		c := newApplyCommand(github.WithBaseURL(srv.URL), github.WithHTTPClient(srv.Client()))
		c.SetOut(&stdout)
		c.SetArgs([]string{"--config", cfgPath, "--repo", "kurtisvg/github-iac"})

		if err := c.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if patched.Load() {
			t.Fatal("unexpected PATCH when there are no changes")
		}
		if stdout.String() != "No changes for kurtisvg/github-iac.\n" {
			t.Errorf("stdout = %q", stdout.String())
		}
	})

	t.Run("error cases", func(t *testing.T) {
		t.Run("fails fast on invalid config", func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "")
			cfgPath := writeCfg(t, "version: 2\n")
			c := NewCommand()
			c.SetErr(&bytes.Buffer{})
			c.SetArgs([]string{"apply", "--config", cfgPath, "--repo", "kurtisvg/github-iac"})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "lint failed") {
				t.Fatalf("got %v, want lint error", err)
			}
		})

		t.Run("missing GITHUB_TOKEN", func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "")
			cfgPath := writeCfg(t, "version: 1\n")
			c := NewCommand()
			c.SetArgs([]string{"apply", "--config", cfgPath, "--repo", "kurtisvg/github-iac"})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
				t.Fatalf("got %v", err)
			}
		})

		t.Run("propagates plan and apply API errors", func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "test-token")
			cfgPath := writeCfg(t, "version: 1\nrepository:\n  description: new\n")

			planErrSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"Not Found"}`))
			}))
			defer planErrSrv.Close()

			c1 := newApplyCommand(github.WithBaseURL(planErrSrv.URL), github.WithHTTPClient(planErrSrv.Client()))
			c1.SetArgs([]string{"--config", cfgPath, "--repo", "kurtisvg/github-iac"})
			if err := c1.Execute(); err == nil || !strings.Contains(err.Error(), "Not Found") {
				t.Fatalf("plan error got %v", err)
			}

			applyErrSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte(`{"description":"old"}`))
					return
				}
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"Resource not accessible"}`))
			}))
			defer applyErrSrv.Close()

			var stdout bytes.Buffer
			c2 := newApplyCommand(github.WithBaseURL(applyErrSrv.URL), github.WithHTTPClient(applyErrSrv.Client()))
			c2.SetOut(&stdout)
			c2.SetErr(&bytes.Buffer{})
			c2.SetArgs([]string{"--config", cfgPath, "--repo", "kurtisvg/github-iac"})
			if err := c2.Execute(); err == nil || !strings.Contains(err.Error(), "Resource not accessible") {
				t.Fatalf("apply error got %v", err)
			}
			if !strings.Contains(stdout.String(), "Plan for kurtisvg/github-iac:") ||
				strings.Contains(stdout.String(), "Applied changes") {
				t.Errorf("unexpected stdout on failed apply: %q", stdout.String())
			}
		})

		t.Run("enforces CODEOWNERS in GitHub Actions unless skipped", func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("GITHUB_ACTIONS", "true")
			t.Setenv("GITHUB_REPOSITORY", "kurtisvg/github-iac")
			t.Setenv("GITHUB_WORKFLOW_REF", "kurtisvg/github-iac/.github/workflows/sync.yml@refs/heads/main")
			t.Setenv("GITHUB_TOKEN", "")
			cfgPath := writeCfg(t, "version: 1\n")

			var stderr bytes.Buffer
			c1 := NewCommand()
			c1.SetErr(&stderr)
			c1.SetArgs([]string{"apply", "--config", cfgPath})
			if err := c1.Execute(); err == nil || !strings.Contains(err.Error(), "lint failed") {
				t.Fatalf("got %v, want lint error before token check", err)
			}

			stderr.Reset()
			c2 := NewCommand()
			c2.SetErr(&stderr)
			c2.SetArgs([]string{"apply", "--config", cfgPath, "--dangerous-skip-owners-check"})
			if err := c2.Execute(); err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
				t.Fatalf("with skip got %v, want GITHUB_TOKEN error", err)
			}
			if !strings.Contains(stderr.String(), "warning: skipping CODEOWNERS check") {
				t.Errorf("stderr = %q, want warning", stderr.String())
			}
		})
	})
}
