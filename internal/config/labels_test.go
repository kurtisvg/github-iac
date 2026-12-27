package config

import (
	"errors"
	"strings"
	"testing"
)

func TestParseLabelsValid(t *testing.T) {
	t.Parallel()

	t.Run("presets, hex colors, description, aliases, and round-trip", func(t *testing.T) {
		t.Parallel()
		input := `version: 1
labels:
  &bugKey bug: &bugVal
    color: red
    description: Something is not working
  feature:
    color: "#006B75"
    description: ""
  "bug/fix":
    color: "0075CA"
  alias-copy: *bugVal
`
		cfg, err := Parse(".github/config.yaml", []byte(input))
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if cfg.Labels == nil || len(*cfg.Labels) != 4 {
			t.Fatalf("Labels = %+v, want 4 labels", cfg.Labels)
		}
		ls := *cfg.Labels
		if ls["bug"].Color != "d73a4a" || *ls["bug"].Description != "Something is not working" {
			t.Errorf("bug = %+v", ls["bug"])
		}
		if ls["feature"].Color != "006b75" || *ls["feature"].Description != "" {
			t.Errorf("feature = %+v", ls["feature"])
		}
		if ls["bug/fix"].Color != "0075ca" || ls["bug/fix"].Description != nil {
			t.Errorf("bug/fix = %+v", ls["bug/fix"])
		}
		if ls["alias-copy"].Color != "d73a4a" {
			t.Errorf("alias-copy = %+v", ls["alias-copy"])
		}

		marshaled, err := Marshal(cfg)
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}
		reparsed, err := Parse(".github/config.yaml", marshaled)
		if err != nil || reparsed.Labels == nil || len(*reparsed.Labels) != 4 {
			t.Fatalf("round-trip failed: (%+v, %v)", reparsed, err)
		}

		aliasKeyCfg, err := Parse(".github/config.yaml", []byte("version: 1\nrepository:\n  description: &lbl mylabel\nlabels:\n  *lbl:\n    color: blue\n"))
		if err != nil || aliasKeyCfg.Labels == nil || (*aliasKeyCfg.Labels)["mylabel"].Color != "0075ca" {
			t.Fatalf("alias key got (%+v, %v)", aliasKeyCfg, err)
		}
	})

	t.Run("empty labels map is distinct from omitted or null", func(t *testing.T) {
		t.Parallel()
		cfg, err := Parse(".github/config.yaml", []byte("version: 1\nlabels: {}\n"))
		if err != nil || cfg.Labels == nil || len(*cfg.Labels) != 0 {
			t.Fatalf("empty labels got (%+v, %v)", cfg, err)
		}
		nullCfg, err := Parse(".github/config.yaml", []byte("version: 1\nlabels: null\n"))
		if err != nil || nullCfg.Labels != nil {
			t.Fatalf("null labels got (%+v, %v), want nil Labels", nullCfg, err)
		}
		nullDesc, err := Parse(".github/config.yaml", []byte("version: 1\nlabels:\n  bug:\n    color: red\n    description: null\n"))
		if err != nil || nullDesc.Labels == nil || (*nullDesc.Labels)["bug"].Description != nil {
			t.Fatalf("null description got (%+v, %v), want nil Description", nullDesc, err)
		}
	})

	t.Run("all preset colors normalize to lowercase hex", func(t *testing.T) {
		t.Parallel()
		for name, want := range colorPresets {
			got, err := ParseColor(strings.ToUpper(name))
			if err != nil || got != want {
				t.Errorf("ParseColor(%q) = (%q, %v), want %q", name, got, err, want)
			}
		}
	})
}

func TestParseLabelsInvalid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, input, wantSubstr string
	}{
		{"non-mapping labels", "version: 1\nlabels: [bug]\n", "must be a mapping"},
		{"non-string label key", "version: 1\nlabels:\n  123:\n    color: red\n", "label name must be a string"},
		{"empty label name", "version: 1\nlabels:\n  \"\":\n    color: red\n", "non-empty"},
		{"whitespace padded label name", "version: 1\nlabels:\n  \" bug \":\n    color: red\n", "whitespace"},
		{"dot label name", "version: 1\nlabels:\n  \".\":\n    color: red\n", "not allowed"},
		{"dotdot label name", "version: 1\nlabels:\n  \"..\":\n    color: red\n", "not allowed"},
		{"unsafe label name", "version: 1\nlabels:\n  \"a\\u200fb\":\n    color: red\n", "bidi"},
		{"label name >50", "version: 1\nlabels:\n  " + strings.Repeat("a", 51) + ":\n    color: red\n", "at most 50"},
		{"exact duplicate label", "version: 1\nlabels:\n  bug:\n    color: red\n  bug:\n    color: blue\n", `duplicate label "bug"`},
		{"case-insensitive duplicate", "version: 1\nlabels:\n  Bug:\n    color: red\n  bug:\n    color: blue\n", "case-insensitive"},
		{"null label value", "version: 1\nlabels:\n  bug: null\n", "must be a mapping"},
		{"unknown field in label", "version: 1\nlabels:\n  bug:\n    color: red\n    extra: 1\n", "extra"},
		{"missing color", "version: 1\nlabels:\n  bug:\n    description: hi\n", "color is required"},
		{"numeric unquoted color", "version: 1\nlabels:\n  bug:\n    color: 123456\n", "quote hex values"},
		{"invalid color preset", "version: 1\nlabels:\n  bug:\n    color: magenta\n", "invalid label color"},
		{"short hex color", "version: 1\nlabels:\n  bug:\n    color: \"#fff\"\n", "invalid label color"},
		{"non-string description", "version: 1\nlabels:\n  bug:\n    color: red\n    description: 123\n", "must be a string"},
		{"unsafe description", "version: 1\nlabels:\n  bug:\n    color: red\n    description: \"a\\nb\"\n", "control"},
		{"description >100", "version: 1\nlabels:\n  bug:\n    color: red\n    description: " + strings.Repeat("x", 101) + "\n", "at most 100"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse(".github/config.yaml", []byte(tc.input))
			var valErrs ValidationErrors
			if !errors.As(err, &valErrs) || !strings.Contains(strings.ToLower(valErrs.Error()), strings.ToLower(tc.wantSubstr)) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.wantSubstr)
			}
			if strings.Contains(valErrs.Error(), "construct errors") {
				t.Errorf("error leaked raw go-yaml framing: %s", valErrs.Error())
			}
		})
	}

	t.Run("reports exact line number on nested label errors", func(t *testing.T) {
		t.Parallel()
		input := "version: 1\nlabels:\n  ok:\n    color: red\n  bad:\n    color: magenta\n"
		_, err := Parse(".github/config.yaml", []byte(input))
		var valErrs ValidationErrors
		if !errors.As(err, &valErrs) || len(valErrs) != 1 || valErrs[0].Line != 6 {
			t.Fatalf("got %v, want single error at line 6", err)
		}
	})
}
