package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kurtisvg/github-iac/internal/version"
)

func TestNewCommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		args               []string
		wantErrContains    string
		wantStdoutContains string
	}{
		{
			name:               "no arguments prints help",
			args:               []string{},
			wantStdoutContains: "Usage:",
		},
		{
			name:               "help flag prints usage",
			args:               []string{"--help"},
			wantStdoutContains: "Usage:",
		},
		{
			name:               "version flag prints version",
			args:               []string{"--version"},
			wantStdoutContains: "gh-iac " + version.Version + "\n",
		},
		{
			name:            "unknown command returns error",
			args:            []string{"nope"},
			wantErrContains: `unknown command "nope"`,
		},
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
			if tc.wantErrContains != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrContains) {
					t.Fatalf("Execute(%v) error = %v, want substring %q", tc.args, err, tc.wantErrContains)
				}
			} else if err != nil {
				t.Fatalf("Execute(%v) unexpected error: %v", tc.args, err)
			}

			if stderr.Len() != 0 {
				t.Errorf("expected silent stderr, got %q", stderr.String())
			}
			if tc.wantStdoutContains != "" && !strings.Contains(stdout.String(), tc.wantStdoutContains) {
				t.Errorf("stdout = %q, want substring %q", stdout.String(), tc.wantStdoutContains)
			}
		})
	}
}

// TestExecute runs sequentially because it temporarily swaps process-global
// os.Args, os.Stdout, and os.Stderr.
func TestExecute(t *testing.T) {
	dir := t.TempDir()
	stdoutFile, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	stderrFile, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		_ = stdoutFile.Close()
		t.Fatal(err)
	}

	origArgs, origStdout, origStderr := os.Args, os.Stdout, os.Stderr
	os.Stdout = stdoutFile
	os.Stderr = stderrFile
	t.Cleanup(func() {
		// Restore globals before closing the redirected files.
		os.Args = origArgs
		os.Stdout = origStdout
		os.Stderr = origStderr
		_ = stdoutFile.Close()
		_ = stderrFile.Close()
	})

	tests := []struct {
		args     []string
		wantCode int
	}{
		{args: []string{"gh-iac", "--version"}, wantCode: 0},
		{args: []string{"gh-iac", "unknown"}, wantCode: 1},
	}
	for _, tc := range tests {
		os.Args = tc.args
		if code := Execute(); code != tc.wantCode {
			t.Fatalf("Execute(%v) = %d, want %d", tc.args, code, tc.wantCode)
		}
	}

	errData, err := os.ReadFile(stderrFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(errData), "gh-iac:") {
		t.Errorf("stderr = %q, want 'gh-iac:' prefix", string(errData))
	}
}
