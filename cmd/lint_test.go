package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLintCommand(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")

	t.Run("valid default config path", func(t *testing.T) {
		dir := t.TempDir()
		cfgDir := filepath.Join(dir, ".github")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config.yaml"), []byte("version: 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)

		var stdout, stderr bytes.Buffer
		c := NewCommand()
		c.SetOut(&stdout)
		c.SetErr(&stderr)
		c.SetArgs([]string{"lint"})

		if err := c.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(stdout.String(), `OK: ".github/config.yaml" is valid.`) {
			t.Errorf("stdout = %q", stdout.String())
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty", stderr.String())
		}
	})

	t.Run("invalid config prints line-numbered errors", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "bad.yaml")
		content := "version: 2\nrepository:\n  description: \"a\\nb\"\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}

		var stdout, stderr bytes.Buffer
		c := NewCommand()
		c.SetOut(&stdout)
		c.SetErr(&stderr)
		c.SetArgs([]string{"lint", "--config", path})

		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "lint failed with 2 errors") {
			t.Fatalf("error = %v, want 2 errors", err)
		}
		if !strings.Contains(stderr.String(), ":1: unsupported config version") ||
			!strings.Contains(stderr.String(), ":3: description must be valid UTF-8") {
			t.Errorf("stderr = %q, want line-numbered errors", stderr.String())
		}
	})

	t.Run("single error uses singular noun", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "one.yaml")
		if err := os.WriteFile(path, []byte("version: 2\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		var stderr bytes.Buffer
		c := NewCommand()
		c.SetErr(&stderr)
		c.SetArgs([]string{"lint", "--config", path})

		err := c.Execute()
		if err == nil || err.Error() != "lint failed with 1 error" {
			t.Fatalf("error = %v, want 'lint failed with 1 error'", err)
		}
	})

	t.Run("missing default config suggests --config", func(t *testing.T) {
		t.Chdir(t.TempDir())
		c := NewCommand()
		c.SetArgs([]string{"lint"})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "pass --config") {
			t.Fatalf("error = %v, want --config hint", err)
		}
	})

	t.Run("error cases", func(t *testing.T) {
		dir := t.TempDir()

		tests := []struct {
			name       string
			args       []string
			wantSubstr string
		}{
			{name: "empty config flag", args: []string{"lint", "--config", ""}, wantSubstr: "must not be empty"},
			{name: "missing file", args: []string{"lint", "--config", filepath.Join(dir, "nope.yaml")}, wantSubstr: "not found"},
			{name: "directory path", args: []string{"lint", "--config", dir}, wantSubstr: "is a directory"},
			{name: "positional argument", args: []string{"lint", "extra"}, wantSubstr: "unknown command"},
			{name: "unknown flag", args: []string{"lint", "--bogus"}, wantSubstr: "unknown flag"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				c := NewCommand()
				c.SetOut(&stdout)
				c.SetErr(&stderr)
				c.SetArgs(tc.args)

				err := c.Execute()
				if err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("Execute(%v) error = %v, want substring %q", tc.args, err, tc.wantSubstr)
				}
			})
		}
	})
}

func TestLintCodeownersInGitHubActions(t *testing.T) {
	setupRepo := func(t *testing.T, codeowners string) {
		t.Helper()
		dir := t.TempDir()
		ghDir := filepath.Join(dir, ".github")
		if err := os.MkdirAll(ghDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ghDir, "config.yaml"), []byte("version: 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if codeowners != "" {
			if err := os.WriteFile(filepath.Join(ghDir, "CODEOWNERS"), []byte(codeowners), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		t.Chdir(dir)
	}

	t.Run("passes when config, workflow, and CODEOWNERS are covered", func(t *testing.T) {
		cases := []struct {
			name, repo, wfRef, owners string
		}{
			{
				name:   "standard ref and case-insensitive repo",
				repo:   "kurtisvg/github-iac",
				wfRef:  "KurtisVG/GitHub-IAC/.github/workflows/sync.yml@refs/heads/main",
				owners: "/.github/config.yaml @alice\n/.github/workflows/sync.yml @alice\n/.github/CODEOWNERS @alice\n",
			},
			{
				name:   "branch and filename with @",
				repo:   "kurtisvg/github-iac",
				wfRef:  "kurtisvg/github-iac/.github/workflows/my@ci.yml@refs/heads/feat@1",
				owners: "* @alice\n",
			},
			{
				name:   "raw SHA ref",
				repo:   "kurtisvg/github-iac",
				wfRef:  "kurtisvg/github-iac/.github/workflows/sync.yml@0123456789abcdef",
				owners: "* @alice\n",
			},
			{
				name:   "cross-repo workflow skips workflow path",
				repo:   "kurtisvg/github-iac",
				wfRef:  "other-org/.github/.github/workflows/org.yml@refs/heads/main",
				owners: "/.github/config.yaml @alice\n/.github/CODEOWNERS @alice\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				setupRepo(t, tc.owners)
				t.Setenv("GITHUB_ACTIONS", "true")
				t.Setenv("GITHUB_REPOSITORY", tc.repo)
				t.Setenv("GITHUB_WORKFLOW_REF", tc.wfRef)

				var stdout, stderr bytes.Buffer
				c := NewCommand()
				c.SetOut(&stdout)
				c.SetErr(&stderr)
				c.SetArgs([]string{"lint"})
				if err := c.Execute(); err != nil {
					t.Fatalf("unexpected error: %v (stderr: %s)", err, stderr.String())
				}
			})
		}
	})

	t.Run("fails closed on missing env, malformed ref, or uncovered paths", func(t *testing.T) {
		cases := []struct {
			name, repo, wfRef, owners, wantErr, wantStderr string
		}{
			{
				name:    "missing GITHUB_REPOSITORY",
				repo:    "",
				wfRef:   "kurtisvg/github-iac/.github/workflows/sync.yml@refs/heads/main",
				owners:  "* @alice\n",
				wantErr: "GITHUB_REPOSITORY is required",
			},
			{
				name:    "invalid GITHUB_REPOSITORY",
				repo:    "bad-repo",
				wfRef:   "kurtisvg/github-iac/.github/workflows/sync.yml@refs/heads/main",
				owners:  "* @alice\n",
				wantErr: "invalid GITHUB_REPOSITORY",
			},
			{
				name:    "missing GITHUB_WORKFLOW_REF",
				repo:    "kurtisvg/github-iac",
				wfRef:   "",
				owners:  "* @alice\n",
				wantErr: "GITHUB_WORKFLOW_REF is required",
			},
			{
				name:    "malformed GITHUB_WORKFLOW_REF no slash",
				repo:    "kurtisvg/github-iac",
				wfRef:   "noslash",
				owners:  "* @alice\n",
				wantErr: "invalid GITHUB_WORKFLOW_REF",
			},
			{
				name:    "malformed GITHUB_WORKFLOW_REF missing path",
				repo:    "kurtisvg/github-iac",
				wfRef:   "kurtisvg/github-iac",
				owners:  "* @alice\n",
				wantErr: "invalid GITHUB_WORKFLOW_REF",
			},
			{
				name:    "malformed GITHUB_WORKFLOW_REF missing ref",
				repo:    "kurtisvg/github-iac",
				wfRef:   "kurtisvg/github-iac/.github/workflows/sync.yml",
				owners:  "* @alice\n",
				wantErr: "invalid GITHUB_WORKFLOW_REF",
			},
			{
				name:       "uncovered workflow fails",
				repo:       "kurtisvg/github-iac",
				wfRef:      "kurtisvg/github-iac/.github/workflows/sync.yml@refs/heads/main",
				owners:     "/.github/config.yaml @alice\n/.github/CODEOWNERS @alice\n",
				wantErr:    "lint failed with 1 error",
				wantStderr: `.github/workflows/sync.yml`,
			},
			{
				name:       "missing CODEOWNERS fails",
				repo:       "kurtisvg/github-iac",
				wfRef:      "kurtisvg/github-iac/.github/workflows/sync.yml@refs/heads/main",
				owners:     "",
				wantErr:    "lint failed with 1 error",
				wantStderr: "no CODEOWNERS file found",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				setupRepo(t, tc.owners)
				t.Setenv("GITHUB_ACTIONS", "true")
				t.Setenv("GITHUB_REPOSITORY", tc.repo)
				t.Setenv("GITHUB_WORKFLOW_REF", tc.wfRef)

				var stderr bytes.Buffer
				c := NewCommand()
				c.SetErr(&stderr)
				c.SetArgs([]string{"lint"})
				err := c.Execute()
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantErr)
				}
				if tc.wantStderr != "" && !strings.Contains(stderr.String(), tc.wantStderr) {
					t.Errorf("stderr = %q, want substring %q", stderr.String(), tc.wantStderr)
				}
			})
		}
	})

	t.Run("dangerous skip flag bypasses check with warning", func(t *testing.T) {
		setupRepo(t, "")
		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_REPOSITORY", "")
		t.Setenv("GITHUB_WORKFLOW_REF", "")

		var stdout, stderr bytes.Buffer
		c := NewCommand()
		c.SetOut(&stdout)
		c.SetErr(&stderr)
		c.SetArgs([]string{"lint", "--dangerous-skip-owners-check"})
		if err := c.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(stderr.String(), "warning: skipping CODEOWNERS check (--dangerous-skip-owners-check)") {
			t.Errorf("stderr = %q, want warning", stderr.String())
		}
	})

	t.Run("propagates non-validation CODEOWNERS I/O error", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(cfgPath, []byte("version: 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".github"), []byte("not-a-dir"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)
		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_REPOSITORY", "kurtisvg/github-iac")
		t.Setenv("GITHUB_WORKFLOW_REF", "kurtisvg/github-iac/.github/workflows/ci.yml@refs/heads/main")

		c := NewCommand()
		c.SetArgs([]string{"lint", "--config", cfgPath})
		if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "stat .github/CODEOWNERS") {
			t.Fatalf("got %v, want stat error", err)
		}
	})
}
