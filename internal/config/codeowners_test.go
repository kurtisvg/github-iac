package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCodeowners(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckCodeownersValid(t *testing.T) {
	t.Parallel()

	cases := []struct {
		loc, content string
		paths        []string
	}{
		{
			".github/CODEOWNERS",
			"# comment\n/.github/config.yaml @alice # inline\n/.github/workflows/ @org-1/sec_team\n/.github/CODEOWNERS docs@example.com\n",
			[]string{".github/config.yaml", ".github/workflows/sync.yml"},
		},
		{"CODEOWNERS", "* @alice @org/team\r\n", []string{"./.github/config.yaml", ".github/config.yaml"}},
		{"docs/CODEOWNERS", "my\\ dir/config.yaml @alice\ndocs/CODEOWNERS @alice\n", []string{"my dir/config.yaml"}},
	}
	for _, tc := range cases {
		root := t.TempDir()
		writeCodeowners(t, root, tc.loc, tc.content)
		if err := CheckCodeowners(root, tc.paths...); err != nil {
			t.Errorf("%s: unexpected error: %v", tc.loc, err)
		}
	}

	root := t.TempDir()
	writeCodeowners(t, root, ".github/CODEOWNERS", "* @alice\n")
	if err := CheckCodeowners(root, filepath.Join(root, ".github", "config.yaml")); err != nil {
		t.Fatalf("repo-internal abs path failed: %v", err)
	}
}

func TestCheckCodeownersPrecedenceAndFiles(t *testing.T) {
	t.Parallel()

	assertErr := func(t *testing.T, name string, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want substring %q", name, err, want)
		}
	}

	t.Run("first existing location wins even if uncovered", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeCodeowners(t, root, ".github/CODEOWNERS", "other.txt @alice\n")
		writeCodeowners(t, root, "CODEOWNERS", "* @alice\n")

		err := CheckCodeowners(root, ".github/config.yaml")
		var valErrs ValidationErrors
		if !errors.As(err, &valErrs) || len(valErrs) != 2 ||
			!strings.Contains(valErrs[0].Error(), `.github/CODEOWNERS: no CODEOWNERS rule assigns an owner to ".github/config.yaml"`) ||
			!strings.Contains(valErrs[1].Error(), `.github/CODEOWNERS: no CODEOWNERS rule assigns an owner to ".github/CODEOWNERS"`) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("missing, non-regular, oversized, blocked, and boundary errors", func(t *testing.T) {
		t.Parallel()
		assertErr(t, "missing", CheckCodeowners(t.TempDir(), ".github/config.yaml"), "no CODEOWNERS file found")

		dirRoot := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dirRoot, ".github", "CODEOWNERS"), 0o755); err != nil {
			t.Fatal(err)
		}
		assertErr(t, "directory", CheckCodeowners(dirRoot, ".github/config.yaml"), "must be a regular file")

		symRoot := t.TempDir()
		writeCodeowners(t, symRoot, "real", "* @alice\n")
		if err := os.Symlink(filepath.Join(symRoot, "real"), filepath.Join(symRoot, "CODEOWNERS")); err != nil {
			t.Fatal(err)
		}
		assertErr(t, "symlink", CheckCodeowners(symRoot, ".github/config.yaml"), "must be a regular file")

		bigRoot := t.TempDir()
		writeCodeowners(t, bigRoot, "CODEOWNERS", string(bytes.Repeat([]byte("#\n"), maxCodeownersSize/2)))
		assertErr(t, "oversized", CheckCodeowners(bigRoot, ".github/config.yaml"), "smaller than 3 MB")

		blocked := t.TempDir()
		if err := os.WriteFile(filepath.Join(blocked, ".github"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		assertErr(t, "blocked", CheckCodeowners(blocked, "config.yaml"), "stat .github/CODEOWNERS")

		root := t.TempDir()
		writeCodeowners(t, root, "CODEOWNERS", "* @alice\n")
		for _, bad := range []string{"", "../outside.yaml", filepath.Join(t.TempDir(), "x.yaml"), "."} {
			if err := CheckCodeowners(root, bad); err == nil {
				t.Errorf("CheckCodeowners(%q) succeeded, want error", bad)
			}
		}
	})
}

func TestCheckCodeownersSemanticsAndSyntax(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeCodeowners(t, root, ".github/CODEOWNERS", "* @alice\n/.github/config.yaml # cleared\n")
	err := CheckCodeowners(root, ".github/config.yaml")
	var valErrs ValidationErrors
	if !errors.As(err, &valErrs) || len(valErrs) != 1 ||
		valErrs[0].Line != 2 || !strings.Contains(valErrs[0].Message, "clears ownership") {
		t.Fatalf("cleared ownership got %v", err)
	}

	writeCodeowners(t, root, ".github/CODEOWNERS", "* @alice\n/.github/config.yaml\n*.yaml @bob\n")
	if err := CheckCodeowners(root, ".github/config.yaml"); err != nil {
		t.Fatalf("restored ownership failed: %v", err)
	}

	cases := []struct{ name, content, wantSubstr string }{
		{"negation", "!*.yaml @alice\n", "negation pattern"},
		{"escaped hash", `\#file @alice` + "\n", "escaped leading '#'"},
		{"char range", "config.[ya]ml @alice\n", "character ranges"},
		{"trailing backslash", "foo\\\n", "trailing backslash"},
		{"slash-only pattern", "/ @alice\n", "invalid CODEOWNERS pattern"},
		{"bad user", "* @-bad\n", "invalid CODEOWNERS owner"},
		{"bad team", "* @org/a/b\n", "invalid CODEOWNERS owner"},
		{"bad email no dot", "* user@localhost\n", "invalid CODEOWNERS owner"},
		{"bad email angled", "* <user@example.com>\n", "invalid CODEOWNERS owner"},
		{"bare word", "* alice\n", "invalid CODEOWNERS owner"},
		{"non-space escape kept", `foo\a @alice` + "\n", "no CODEOWNERS rule"},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		writeCodeowners(t, dir, "CODEOWNERS", tc.content)
		if err := CheckCodeowners(dir, ".github/config.yaml"); err == nil ||
			!strings.Contains(err.Error(), tc.wantSubstr) {
			t.Errorf("%s: got %v, want substring %q", tc.name, err, tc.wantSubstr)
		}
	}
}

func TestMatchCodeownersPattern(t *testing.T) {
	t.Parallel()

	tests := []struct {
		pattern, target string
		want            bool
	}{
		{"*", ".github/config.yaml", true},
		{"*.yaml", ".github/config.yaml", true},
		{"*.yaml", ".github/config.YAML", false},
		{"config.yaml*", ".github/config.yaml", true},
		{"config.y?ml", ".github/config.yaml", true},
		{"config.y?ml", ".github/config.yml", false},
		{"/config.yaml", "config.yaml", true},
		{"/config.yaml", ".github/config.yaml", false},
		{"/.github/config.yaml", ".github/config.yaml", true},
		{".github/config.yaml", "sub/.github/config.yaml", false},
		{"docs/*", "docs/guide.md", true},
		{"docs/*", "docs/sub/guide.md", false},
		{"docs/**", "docs/sub/guide.md", true},
		{"docs/**", "docs", true},
		{"/docs/", "docs/sub/guide.md", true},
		{"/docs/", "docs", false},
		{"apps/", "x/apps/sub/a.go", true},
		{"/apps/github", "apps/github/a.go", true},
		{"**/logs", "a/b/logs/c.txt", true},
		{"a/**/b/*.yml", "a/b/ci.yml", true},
		{"a/**/b/*.yml", "a/x/y/b/ci.yml", true},
		{"a/**/b/*.yml", "a/x/c/ci.yml", false},
		{"a*b*c", "axxbxxc", true},
		{"a*b*c", "axxbxxd", false},
		{"**/", "a/b.txt", true},
		{"**/", "root.txt", false},
	}

	for _, tc := range tests {
		if got := matchCodeownersPattern(tc.pattern, tc.target); got != tc.want {
			t.Errorf("matchCodeownersPattern(%q, %q) = %v, want %v", tc.pattern, tc.target, got, tc.want)
		}
	}
}
