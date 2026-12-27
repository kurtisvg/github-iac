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

	t.Run("homepage and features", func(t *testing.T) {
		t.Parallel()
		input := "version: 1\nrepository:\n  homepage: https://example.com\n  features:\n    issues: true\n    wiki: false\n    projects: false\n"
		cfg, err := Parse(".github/config.yaml", []byte(input))
		if err != nil || cfg.Repository == nil || cfg.Repository.Homepage == nil ||
			*cfg.Repository.Homepage != "https://example.com" || cfg.Repository.Features == nil ||
			!*cfg.Repository.Features.Issues || *cfg.Repository.Features.Wiki ||
			*cfg.Repository.Features.Projects {
			t.Fatalf("got (%+v, %v)", cfg, err)
		}

		cleared, err := Parse(".github/config.yaml", []byte("version: 1\nrepository:\n  homepage: \"\"\n  topics: [Go, cli-]\n"))
		if err != nil || cleared.Repository == nil || *cleared.Repository.Homepage != "" ||
			cleared.Repository.Topics == nil || len(*cleared.Repository.Topics) != 2 ||
			(*cleared.Repository.Topics)[0] != "go" || (*cleared.Repository.Topics)[1] != "cli-" {
			t.Fatalf("empty homepage/topics got (%+v, %v)", cleared, err)
		}

		emptyTopics, err := Parse(".github/config.yaml", []byte("version: 1\nrepository:\n  topics: []\n"))
		if err != nil || emptyTopics.Repository == nil || emptyTopics.Repository.Topics == nil || len(*emptyTopics.Repository.Topics) != 0 {
			t.Fatalf("empty topics got (%+v, %v)", emptyTopics, err)
		}

		unmanaged, err := Parse(".github/config.yaml", []byte("version: 1\nrepository:\n  homepage: null\n  topics: null\n  features:\n    wiki: null\n"))
		if err != nil || unmanaged.Repository == nil || unmanaged.Repository.Homepage != nil ||
			unmanaged.Repository.Topics != nil ||
			unmanaged.Repository.Features == nil || unmanaged.Repository.Features.Wiki != nil {
			t.Fatalf("null fields got (%+v, %v), want nil (unmanaged)", unmanaged, err)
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
		{"homepage non-string", "version: 1\nrepository:\n  homepage: 123\n", "", "must be a string", 3},
		{"homepage javascript scheme", "version: 1\nrepository:\n  homepage: javascript:alert(1)\n", "", "http or https", 3},
		{"homepage credentials", "version: 1\nrepository:\n  homepage: https://u:p@example.com\n", "", "credentials", 3},
		{"homepage whitespace", "version: 1\nrepository:\n  homepage: \"https://   \"\n", "", "printable ascii", 3},
		{"homepage non-ascii homoglyph", "version: 1\nrepository:\n  homepage: \"https://ex\\u0430mple.com\"\n", "", "printable ascii", 3},
		{"homepage backslash host", "version: 1\nrepository:\n  homepage: \"https://good.com\\\\evil.com\"\n", "", "http or https", 3},
		{"homepage too long", "version: 1\nrepository:\n  homepage: https://example.com/" + strings.Repeat("a", 250) + "\n", "", "at most 256", 3},
		{"feature quoted yes rejected", "version: 1\nrepository:\n  features:\n    wiki: \"yes\"\n", "", "must be a boolean", 4},
		{"feature non-bool", "version: 1\nrepository:\n  features:\n    wiki: 123\n", "", "must be a boolean", 4},
		{"topics null item", "version: 1\nrepository:\n  topics: [go, null]\n", "", "topic must be a string", 3},
		{"topics non-list", "version: 1\nrepository:\n  topics: go\n", "", "must be a list", 3},
		{"topics non-string", "version: 1\nrepository:\n  topics: [123]\n", "", "must be a string", 3},
		{"topics invalid chars", "version: 1\nrepository:\n  topics: [bad_topic]\n", "", "invalid topic", 3},
		{"topics non-ascii kelvin", "version: 1\nrepository:\n  topics: [\"\\u212a8s\"]\n", "", "invalid topic", 3},
		{"topics duplicate case-insensitive", "version: 1\nrepository:\n  topics: [Go, go]\n", "", "duplicate topic", 3},
		{"topics >20", "version: 1\nrepository:\n  topics: [a,b,c,d,e,f,g,h,i,j,k,l,m,n,o,p,q,r,s,t,u]\n", "", "at most 20", 3},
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

func TestMarshal(t *testing.T) {
	t.Parallel()

	t.Run("minimal and special descriptions round-trip", func(t *testing.T) {
		t.Parallel()

		minimal, err := Marshal(Config{Version: 1})
		if err != nil || string(minimal) != "version: 1\n" {
			t.Fatalf("Marshal(minimal) = (%q, %v)", minimal, err)
		}

		cases := []string{
			"Decentralized CLI",
			"123",
			"true",
			"null",
			"~",
			"a: b",
			"# comment",
			" lead ",
			"🚀 Fast CLI",
			strings.TrimSpace(strings.Repeat("word ", 25)),
		}
		for _, raw := range cases {
			desc, err := ParseDescription(raw)
			if err != nil {
				t.Fatalf("ParseDescription(%q) failed: %v", raw, err)
			}
			out, err := Marshal(Config{
				Version:    1,
				Repository: &RepositoryConfig{Description: &desc},
			})
			if err != nil {
				t.Fatalf("Marshal(%q) failed: %v", raw, err)
			}
			if strings.Count(string(out), "\n") != 3 {
				t.Errorf("Marshal(%q) wrapped lines unexpectedly:\n%s", raw, out)
			}
			parsed, err := Parse(".github/config.yaml", out)
			if err != nil || parsed.Repository == nil || *parsed.Repository.Description != desc {
				t.Fatalf("round-trip(%q) = (%+v, %v)\nyaml:\n%s", raw, parsed, err, out)
			}
		}
	})

	t.Run("rejects invalid version or unsafe description", func(t *testing.T) {
		t.Parallel()
		if _, err := Marshal(Config{Version: 2}); err == nil {
			t.Fatal("expected error for invalid version")
		}
		bad := Description("line1\nline2")
		if _, err := Marshal(Config{
			Version:    1,
			Repository: &RepositoryConfig{Description: &bad},
		}); err == nil {
			t.Fatal("expected error for unsafe description")
		}
	})
}
