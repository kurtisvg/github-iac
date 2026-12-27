package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurtisvg/github-iac/internal/github"
)

func TestExportCommand(t *testing.T) {
	t.Run("writes valid YAML to stdout", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/repos/kurtisvg/github-iac" {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"description": "Decentralized CLI",
				"homepage":    "https://example.com",
			})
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
		want := "version: 1\nrepository:\n  description: Decentralized CLI\n  homepage: https://example.com\n"
		if stdout.String() != want {
			t.Errorf("stdout = %q, want %q", stdout.String(), want)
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
