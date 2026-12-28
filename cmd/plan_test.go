package cmd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kurtisvg/github-iac/internal/github"
)

func TestPlanCommand(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	writeCfg := func(t *testing.T, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("prints diff using --repo", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/repos/kurtisvg/github-iac" {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"description":"old"}`))
		}))
		defer srv.Close()

		t.Setenv("GITHUB_TOKEN", "test-token")
		cfgPath := writeCfg(t, "version: 1\nrepository:\n  description: new\n")

		var stdout, stderr bytes.Buffer
		c := newPlanCommand(github.WithBaseURL(srv.URL), github.WithHTTPClient(srv.Client()))
		c.SetOut(&stdout)
		c.SetErr(&stderr)
		c.SetArgs([]string{"--config", cfgPath, "--repo", "kurtisvg/github-iac"})

		if err := c.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "Plan for kurtisvg/github-iac:\n  ~ repository.description: \"old\" -> \"new\"\n"
		if stdout.String() != want {
			t.Errorf("stdout = %q, want %q", stdout.String(), want)
		}
	})

	t.Run("prints no changes using GITHUB_REPOSITORY", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"description":"same"}`))
		}))
		defer srv.Close()

		t.Setenv("GITHUB_TOKEN", "test-token")
		t.Setenv("GITHUB_REPOSITORY", "kurtisvg/github-iac")
		cfgPath := writeCfg(t, "version: 1\nrepository:\n  description: same\n")

		var stdout bytes.Buffer
		c := newPlanCommand(github.WithBaseURL(srv.URL), github.WithHTTPClient(srv.Client()))
		c.SetOut(&stdout)
		c.SetArgs([]string{"--config", cfgPath})

		if err := c.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if stdout.String() != "No changes for kurtisvg/github-iac.\n" {
			t.Errorf("stdout = %q", stdout.String())
		}
	})

	t.Run("fails fast on lint error before checking token", func(t *testing.T) {
		t.Setenv("GITHUB_TOKEN", "")
		cfgPath := writeCfg(t, "version: 2\n")

		var stderr bytes.Buffer
		c := NewCommand()
		c.SetErr(&stderr)
		c.SetArgs([]string{"plan", "--config", cfgPath, "--repo", "kurtisvg/github-iac"})

		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "lint failed") {
			t.Fatalf("got %v, want lint error", err)
		}
	})

	t.Run("error cases", func(t *testing.T) {
		cfgPath := writeCfg(t, "version: 1\n")

		t.Run("empty --repo flag", func(t *testing.T) {
			c := NewCommand()
			c.SetArgs([]string{"plan", "--config", cfgPath, "--repo", "   "})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "--repo must not be empty") {
				t.Fatalf("got %v", err)
			}
		})

		t.Run("invalid GITHUB_REPOSITORY", func(t *testing.T) {
			t.Setenv("GITHUB_REPOSITORY", "not-a-repo")
			c := NewCommand()
			c.SetArgs([]string{"plan", "--config", cfgPath})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "GITHUB_REPOSITORY") {
				t.Fatalf("got %v", err)
			}
		})

		t.Run("missing GITHUB_TOKEN", func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "")
			c := NewCommand()
			c.SetArgs([]string{"plan", "--config", cfgPath, "--repo", "kurtisvg/github-iac"})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
				t.Fatalf("got %v", err)
			}
		})

		t.Run("invalid token validated via NewCommand", func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "bad token")
			c := NewCommand()
			c.SetArgs([]string{"plan", "--config", cfgPath, "--repo", "kurtisvg/github-iac"})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "github token is invalid") {
				t.Fatalf("got %v", err)
			}
		})

		t.Run("missing --repo and GITHUB_REPOSITORY", func(t *testing.T) {
			t.Setenv("GITHUB_REPOSITORY", "")
			c := NewCommand()
			c.SetArgs([]string{"plan", "--config", cfgPath})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "GITHUB_REPOSITORY") {
				t.Fatalf("got %v", err)
			}
		})

		t.Run("propagates GitHub API error", func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
			}))
			defer srv.Close()

			t.Setenv("GITHUB_TOKEN", "bad-tok")
			descCfg := writeCfg(t, "version: 1\nrepository:\n  description: hi\n")
			c := newPlanCommand(github.WithBaseURL(srv.URL), github.WithHTTPClient(srv.Client()))
			c.SetArgs([]string{"--config", descCfg, "--repo", "kurtisvg/github-iac"})
			if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "Bad credentials") {
				t.Fatalf("got %v", err)
			}
		})

		t.Run("enforces CODEOWNERS in GitHub Actions unless skipped", func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("GITHUB_ACTIONS", "true")
			t.Setenv("GITHUB_REPOSITORY", "kurtisvg/github-iac")
			t.Setenv("GITHUB_WORKFLOW_REF", "kurtisvg/github-iac/.github/workflows/sync.yml@refs/heads/main")
			t.Setenv("GITHUB_TOKEN", "")

			var stderr bytes.Buffer
			c1 := NewCommand()
			c1.SetErr(&stderr)
			c1.SetArgs([]string{"plan", "--config", cfgPath})
			if err := c1.Execute(); err == nil || !strings.Contains(err.Error(), "lint failed") {
				t.Fatalf("got %v, want lint error before token check", err)
			}

			stderr.Reset()
			c2 := NewCommand()
			c2.SetErr(&stderr)
			c2.SetArgs([]string{"plan", "--config", cfgPath, "--dangerous-skip-owners-check"})
			if err := c2.Execute(); err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
				t.Fatalf("with skip got %v, want GITHUB_TOKEN error", err)
			}
			if !strings.Contains(stderr.String(), "warning: skipping CODEOWNERS check") {
				t.Errorf("stderr = %q, want warning", stderr.String())
			}
		})
	})
}
