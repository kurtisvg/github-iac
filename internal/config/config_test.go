package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseValid(t *testing.T) {
	t.Parallel()

	t.Run("minimal version and empty repository section", func(t *testing.T) {
		t.Parallel()
		cfg, err := Parse(".github/config.yaml", []byte("version: 1\n"))
		if err != nil || cfg.Version != 1 || cfg.Repository != nil {
			t.Fatalf("got (%+v, %v), want version=1 and nil repository", cfg, err)
		}

		emptyRepo, err := Parse(".github/config.yaml", []byte("version: 1\nrepository: {}\n"))
		if err != nil || emptyRepo.Repository == nil || emptyRepo.Repository.Description != nil {
			t.Fatalf("empty repo got (%+v, %v)", emptyRepo, err)
		}
	})

	t.Run("350-rune unicode description and alias key", func(t *testing.T) {
		t.Parallel()
		desc := strings.Repeat("é", 350)
		input := "repository:\n  description: " + desc + "\nversion: 1\n"
		cfg, err := Parse(".github/config.yaml", []byte(input))
		if err != nil || cfg.Repository == nil || *cfg.Repository.Description != Description(desc) {
			t.Fatalf("got (%+v, %v)", cfg, err)
		}

		aliasCfg, aliasErr := Parse(".github/config.yaml", []byte("repository:\n  description: &k version\n*k: 1\n"))
		if aliasErr != nil || aliasCfg.Version != 1 {
			t.Fatalf("alias key got (%+v, %v), want version=1", aliasCfg, aliasErr)
		}
	})
}

func TestParseInvalid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, input, wantField, wantSubstr string
		wantLine                           int
	}{
		{"empty file", "", "", "config file is empty", 0},
		{"explicit empty doc", "---\n", "version", "version is required", 0},
		{"non-mapping root", "- a\n- b\n", "", "cannot construct !!seq", 1},
		{"multi-document stream", "version: 1\n---\nversion: 1\n", "", "only one yaml document", 0},
		{"syntax error", "version: [1\n", "", "did not find expected", 2},
		{"raw control byte line", "version: 1\nrepository:\n  description: \x1b\n", "", "control characters", 3},
		{"unknown field", "version: 1\nunknown: true\n", "", "unknown", 2},
		{"duplicate key", "version: 1\nversion: 1\n", "", "already defined", 2},
		{"mapping merge key", "version: 1\nrepository:\n  <<: {description: hi}\n", "", "field << not found", 3},
		{"version null rejected", "version: null\n", "version", "version is required and must be 1", 0},
		{"missing version", "repository:\n  description: hello\n", "version", "version is required", 0},
		{"float version 1.0", "version: 1.0\n", "", "expected integer 1", 1},
		{"description non-string", "version: 1\nrepository:\n  description: 123\n", "", "must be a string", 3},
		{"description >350", "version: 1\nrepository:\n  description: " + strings.Repeat("a", 351) + "\n", "", "at most 350", 3},
		{"description newline", "version: 1\nrepository:\n  description: \"a\\nb\"\n", "", "control", 3},
		{"description RLM bidi", "version: 1\nrepository:\n  description: \"a\\u200fb\"\n", "", "bidi", 3},
	}

	for _, tc := range tests {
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
					strings.Contains(strings.ToLower(ve.Message), strings.ToLower(tc.wantSubstr)) {
					return
				}
			}
			t.Errorf("no error matched (line=%d, field=%q, substr=%q); got:\n%s",
				tc.wantLine, tc.wantField, tc.wantSubstr, valErrs.Error())
		})
	}
}

func TestLoadFromDisk(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.Version != 1 {
		t.Fatalf("Load = (%+v, %v), want valid version 1", cfg, err)
	}
	if _, err := Load(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("expected error for missing file")
	}
}
