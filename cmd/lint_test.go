package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLintCommand(t *testing.T) {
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
		t.Parallel()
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
		t.Parallel()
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
		t.Parallel()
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
				t.Parallel()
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
