package config

import (
	"errors"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestParseMinimalBranchRulesets(t *testing.T) {
	t.Parallel()

	input := `version: 1
rulesets:
  main:
    type: branch
    enforcement: active
    include: [~DEFAULT_BRANCH, release/*]
    exclude: [release/legacy]
    rules: {}
  eval-only:
    type: branch
    enforcement: evaluate
    include: [~ALL]
`
	cfg, err := Parse(".github/config.yaml", []byte(input))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if cfg.Rulesets == nil || len(*cfg.Rulesets) != 2 {
		t.Fatalf("unexpected rulesets: %+v", cfg.Rulesets)
	}
	if (*cfg.Rulesets)["main"].Type != RulesetTypeBranch ||
		(*cfg.Rulesets)["eval-only"].Enforcement != RulesetEnforcementEvaluate {
		t.Fatalf("unexpected parsed rulesets: %+v", *cfg.Rulesets)
	}

	out, err := Marshal(cfg)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if _, err := Parse(".github/config.yaml", out); err != nil {
		t.Fatalf("re-parse failed: %v\n%s", err, out)
	}

	if empty, err := Parse(".github/config.yaml", []byte("version: 1\nrulesets: {}\n")); err != nil || empty.Rulesets == nil || len(*empty.Rulesets) != 0 {
		t.Fatalf("empty rulesets got (%+v, %v)", empty, err)
	}
	if nilCfg, err := Parse(".github/config.yaml", []byte("version: 1\nrulesets: null\n")); err != nil || nilCfg.Rulesets != nil {
		t.Fatalf("null rulesets got (%+v, %v), want nil", nilCfg, err)
	}
}

func TestParseMinimalBranchRulesetsInvalid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, input, wantSubstr string
		wantLine                int
	}{
		{"not mapping", "version: 1\nrulesets: []\n", "must be a mapping", 2},
		{"non-string key", "version: 1\nrulesets:\n  123: {}\n", "name must be a string", 3},
		{"name too long", "version: 1\nrulesets:\n  " + strings.Repeat("a", 101) + ": {}\n", "at most 100", 3},
		{"name leading space", "version: 1\nrulesets:\n  \" bad\": {}\n", "invalid ruleset name", 3},
		{"alias key", "version: 1\nrepository:\n  description: &k \"\"\nrulesets:\n  *k: {}\n", "invalid ruleset name", 5},
		{"null value", "version: 1\nrulesets:\n  main: null\n", "must be a mapping", 3},
		{"alias null value", "version: 1\nrepository:\n  description: &n null\nrulesets:\n  main: *n\n", "must be a mapping", 5},
		{"inner rules null", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules: null\n", "must not be null", 7},
		{"cyclic anchor", "version: 1\nrulesets:\n  r: &a\n    x: *a\n", "field x not found", 4},
		{"duplicate name", "version: 1\nrulesets:\n  main: {type: branch, enforcement: active, include: [main]}\n  main: {type: branch, enforcement: disabled, include: [main]}\n", "duplicate ruleset", 4},
		{"missing type", "version: 1\nrulesets:\n  main:\n    enforcement: active\n    include: [main]\n", "type is required", 3},
		{"unsupported type", "version: 1\nrulesets:\n  main:\n    type: tag\n    enforcement: active\n    include: [v*]\n", "invalid ruleset type", 4},
		{"non-string type", "version: 1\nrulesets:\n  main:\n    type: 123\n", "type must be a string", 4},
		{"missing enforcement", "version: 1\nrulesets:\n  main:\n    type: branch\n    include: [main]\n", "enforcement is required", 3},
		{"bad enforcement", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: nope\n    include: [main]\n", "invalid ruleset enforcement", 5},
		{"non-string enforcement", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: true\n", "enforcement must be a string", 5},
		{"empty include", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: []\n", "at least one ref pattern", 3},
		{"include not list", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: main\n", "must be a list", 6},
		{"duplicate canonical refs", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: [main, refs/heads/main]\n", "duplicate ref pattern", 3},
		{"duplicate literal ref", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include:\n      - &r main\n      - *r\n", "duplicate ref pattern", 8},
		{"empty ref prefix", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: [refs/heads/]\n", "invalid ref pattern", 3},
		{"refs/tags rejected", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: [refs/tags/v1]\n", "not valid for branch", 3},
		{"exclude invalid", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: [main]\n    exclude: [refs/tags/v1]\n", "not valid for branch", 3},
		{"multiline null ref line", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include:\n      - main\n      - null\n", "ref pattern must be a string", 8},
		{"space in ref", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: [\"bad ref\"]\n", "invalid ref pattern", 6},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse(".github/config.yaml", []byte(tc.input))
			var valErrs ValidationErrors
			if !errors.As(err, &valErrs) || len(valErrs) == 0 {
				t.Fatalf("Parse(%s) = %v, want ValidationErrors", tc.name, err)
			}
			if strings.Contains(valErrs.Error(), "construct errors") {
				t.Errorf("Parse(%s) leaked construct errors wrapper: %s", tc.name, valErrs.Error())
			}
			if valErrs[0].Line != tc.wantLine ||
				!strings.Contains(strings.ToLower(valErrs.Error()), strings.ToLower(tc.wantSubstr)) {
				t.Fatalf("Parse(%s) = %q (line %d), want %q on line %d", tc.name, valErrs.Error(), valErrs[0].Line, tc.wantSubstr, tc.wantLine)
			}
		})
	}

	// Direct zero-value MarshalText and Validate checks.
	var zeroType RulesetType
	if _, err := zeroType.MarshalText(); err == nil {
		t.Fatal("expected error marshaling zero RulesetType")
	}
	var zeroEnf RulesetEnforcement
	if _, err := zeroEnf.MarshalText(); err == nil {
		t.Fatal("expected error marshaling zero RulesetEnforcement")
	}
	if err := yaml.Load([]byte("disabled"), &zeroEnf); err != nil || zeroEnf != RulesetEnforcementDisabled {
		t.Fatalf("RulesetEnforcement(disabled) = (%v, %v)", zeroEnf, err)
	}
	if err := (RulesetConfig{Type: RulesetTypeBranch, Enforcement: RulesetEnforcementActive, Include: RefPatterns{"bad ref"}}).Validate(); err == nil {
		t.Fatal("expected direct Validate error for bad ref")
	}
	if got := prefixRulesetLoadError("m", errors.New("boom")); got.Error() != `ruleset "m": boom` {
		t.Fatalf("prefixRulesetLoadError fallback = %q", got)
	}
}

func TestParseBooleanBranchRulesetRules(t *testing.T) {
	t.Parallel()

	input := `version: 1
rulesets:
  main:
    type: branch
    enforcement: active
    include: [~DEFAULT_BRANCH]
    rules:
      restrict_create: false
      restrict_delete: true
      restrict_force_push: true
      require_linear_history: true
`
	cfg, err := Parse(".github/config.yaml", []byte(input))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	r := (*cfg.Rulesets)["main"].Rules
	if r.RestrictCreate || !r.RestrictDelete || !r.RestrictForcePush || !r.RequireLinearHistory {
		t.Fatalf("unexpected parsed rules: %+v", r)
	}
	raw, err := Marshal(cfg)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if strings.Contains(string(raw), "restrict_create") {
		t.Fatalf("expected false restrict_create to be omitted on marshal:\n%s", raw)
	}
	if _, err := Parse(".github/config.yaml", raw); err != nil {
		t.Fatalf("re-parse failed: %v\n%s", err, raw)
	}

	for _, tc := range []struct {
		name, input, want string
		line              int
	}{
		{"string bool", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      restrict_delete: \"true\"\n", "boolean", 8},
		{"null inner rule", "version: 1\nrulesets:\n  main:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      restrict_force_push: null\n", "must not be null", 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse(".github/config.yaml", []byte(tc.input))
			var valErrs ValidationErrors
			if !errors.As(err, &valErrs) || len(valErrs) == 0 || valErrs[0].Line != tc.line || !strings.Contains(valErrs.Error(), tc.want) {
				t.Fatalf("got %v, want %q on line %d", err, tc.want, tc.line)
			}
		})
	}
}

func TestParsePullRequestRulesetRule(t *testing.T) {
	t.Parallel()

	input := `version: 1
rulesets:
  main:
    type: branch
    enforcement: active
    include: [~DEFAULT_BRANCH]
    rules:
      pull_request:
        required_approvals: 0
        dismiss_stale_reviews: false
        require_code_owner_review: true
        require_last_push_approval: false
        require_conversation_resolution: true
        require_extra_approval_for_unattributed_changes: true
        allowed_merge_methods: [squash, rebase]
  minimal:
    type: branch
    enforcement: active
    include: [main]
    rules:
      pull_request: {}
`
	cfg, err := Parse(".github/config.yaml", []byte(input))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	pr := (*cfg.Rulesets)["main"].Rules.PullRequest
	if pr == nil || pr.RequiredApprovals != 0 || !pr.RequireCodeOwnerReview || !pr.RequireConversationResolution ||
		pr.RequireExtraApprovalForUnattributedChanges == nil || !*pr.RequireExtraApprovalForUnattributedChanges ||
		pr.AllowedMergeMethods == nil || len(*pr.AllowedMergeMethods) != 2 {
		t.Fatalf("unexpected pull_request config: %+v", pr)
	}
	if (*cfg.Rulesets)["minimal"].Rules.PullRequest == nil {
		t.Fatal("expected minimal pull_request block to be non-nil")
	}
	raw, err := Marshal(cfg)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	for _, omitted := range []string{"required_approvals:", "dismiss_stale_reviews:", "require_last_push_approval:"} {
		if strings.Contains(string(raw), omitted) {
			t.Fatalf("expected default %s to be omitted on marshal:\n%s", omitted, raw)
		}
	}
	if _, err := Parse(".github/config.yaml", raw); err != nil {
		t.Fatalf("re-parse failed: %v\n%s", err, raw)
	}

	for _, tc := range []struct {
		name, input, want string
		line              int
	}{
		{"approvals negative", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request:\n        required_approvals: -1\n", "between 0 and 10", 9},
		{"approvals > 10", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request:\n        required_approvals: 11\n", "between 0 and 10", 9},
		{"approvals string", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request:\n        required_approvals: \"1\"\n", "must be an integer", 9},
		{"approvals overflow", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request:\n        required_approvals: 99999999999999999999999999999\n", "must be an integer", 9},
		{"pull_request null", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request: null\n", "must not be null", 8},
		{"merge methods not list", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request:\n        allowed_merge_methods: squash\n", "must be a list", 9},
		{"merge methods empty", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request:\n        allowed_merge_methods: []\n", "at least one merge method", 9},
		{"merge method bad", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request:\n        allowed_merge_methods: [fast-forward]\n", "invalid merge method", 9},
		{"merge method non-string", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request:\n        allowed_merge_methods:\n          - merge\n          - 123\n", "must be a string", 11},
		{"merge method dup alias", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      pull_request:\n        allowed_merge_methods:\n          - &mm merge\n          - *mm\n", "duplicate merge method", 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse(".github/config.yaml", []byte(tc.input))
			var valErrs ValidationErrors
			if !errors.As(err, &valErrs) || len(valErrs) == 0 || valErrs[0].Line != tc.line || !strings.Contains(valErrs.Error(), tc.want) {
				t.Fatalf("got %v, want %q on line %d", err, tc.want, tc.line)
			}
		})
	}

	// Direct Validate and MarshalText checks.
	var zeroMM MergeMethod
	if _, err := zeroMM.MarshalText(); err == nil {
		t.Fatal("expected error marshaling zero MergeMethod")
	}
	for _, pr := range []PullRequestRuleConfig{
		{RequiredApprovals: 11},
		{AllowedMergeMethods: &MergeMethods{}},
		{AllowedMergeMethods: &MergeMethods{{value: "bogus"}}},
		{AllowedMergeMethods: &MergeMethods{MergeMethodMerge, MergeMethodMerge}},
	} {
		rs := RulesetConfig{Type: RulesetTypeBranch, Enforcement: RulesetEnforcementActive, Include: RefPatterns{"main"}, Rules: RulesetRulesConfig{PullRequest: &pr}}
		if err := rs.Validate(); err == nil {
			t.Errorf("expected Validate error for %+v", pr)
		}
	}
}

func TestParseStatusChecksRulesetRule(t *testing.T) {
	t.Parallel()

	input := `version: 1
rulesets:
  main:
    type: branch
    enforcement: active
    include: [~DEFAULT_BRANCH]
    rules:
      status_checks:
        require_up_to_date: false
        checks:
          - name: lint
            app: github-actions
          - name: deps
            app: 2740
          - name: cov
            app: codecov
          - name: custom
            app: 254
          - legacy-check
`
	cfg, err := Parse(".github/config.yaml", []byte(input))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	sc := (*cfg.Rulesets)["main"].Rules.StatusChecks
	if sc == nil || sc.RequireUpToDate || len(sc.Checks) != 5 {
		t.Fatalf("unexpected status_checks: %+v", sc)
	}
	if sc.Checks[0].App.ID() != 15368 || sc.Checks[0].App.Slug() != "github-actions" ||
		sc.Checks[1].App.ID() != 2740 || sc.Checks[1].App.Slug() != "renovate" ||
		sc.Checks[2].App.ID() != 0 || sc.Checks[2].App.Slug() != "codecov" ||
		sc.Checks[3].App.ID() != 254 || sc.Checks[3].App.Slug() != "" ||
		sc.Checks[4].Name != "legacy-check" || sc.Checks[4].App != nil {
		t.Fatalf("unexpected checks: %+v", sc.Checks)
	}

	raw, err := Marshal(cfg)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	for _, want := range []string{"app: github-actions", "app: renovate", "app: codecov", "app: 254", "- legacy-check"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("marshaled YAML missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), "require_up_to_date") {
		t.Errorf("expected false require_up_to_date to be omitted:\n%s", raw)
	}
	if _, err := Parse(".github/config.yaml", raw); err != nil {
		t.Fatalf("re-parse failed: %v\n%s", err, raw)
	}

	for _, tc := range []struct {
		name, input, want string
		line              int
	}{
		{"missing checks", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks: {}\n", "at least one status check", 3},
		{"empty checks", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks: []\n", "at least one status check", 9},
		{"checks not list", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks: lint\n", "must be a list", 9},
		{"non-string scalar check", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks: [123]\n", "string or {name, app}", 9},
		{"list item check", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - []\n", "string or {name, app}", 10},
		{"blank check name", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks: [\"  \"]\n", "invalid status check name", 9},
		{"long check name", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks: [" + strings.Repeat("a", 256) + "]\n", "at most 255", 9},
		{"unknown field in check", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            extra: 1\n", "field extra not found", 11},
		{"null app in check", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            app: null\n", "must not be null", 11},
		{"zero app id", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            app: 0\n", "app ID must be positive", 11},
		{"overflow app id", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            app: 999999999999999999999999999999\n", "positive integer", 11},
		{"bool app", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            app: true\n", "slug or positive integer", 11},
		{"map app", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            app: {}\n", "slug or positive integer", 11},
		{"bad app slug digits", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            app: \"15368\"\n", "invalid app slug", 11},
		{"bad app slug uppercase", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            app: GitHub-Actions\n", "invalid app slug", 11},
		{"bad app slug trailing hyphen", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            app: bad-\n", "invalid app slug", 11},
		{"dup built-in slug and id", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - name: lint\n            app: github-actions\n          - name: lint\n            app: 15368\n", "duplicate status check", 12},
		{"dup alias check", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - &c {name: lint, app: codecov}\n          - *c\n", "duplicate status check", 11},
		{"missing check name in map", "version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - app: github-actions\n", "invalid status check name", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse(".github/config.yaml", []byte(tc.input))
			var valErrs ValidationErrors
			if !errors.As(err, &valErrs) || len(valErrs) == 0 || valErrs[0].Line != tc.line || !strings.Contains(valErrs.Error(), tc.want) {
				t.Fatalf("got %v, want %q on line %d", err, tc.want, tc.line)
			}
		})
	}

	// Direct Validate and MarshalYAML edge cases.
	for _, app := range []StatusApp{{}, {id: -1}, {slug: "BAD"}, {id: 1, slug: "github-actions"}} {
		if _, err := app.MarshalYAML(); err == nil {
			t.Errorf("expected MarshalYAML error for %+v", app)
		}
	}
	if _, err := (StatusCheck{}).MarshalYAML(); err == nil {
		t.Fatal("expected MarshalYAML error for empty StatusCheck")
	}
	badApp := StatusApp{}
	for _, s := range []StatusChecksRuleConfig{
		{},
		{Checks: StatusChecks{{Name: ""}}},
		{Checks: StatusChecks{{Name: "lint", App: &badApp}}},
		{Checks: StatusChecks{{Name: "lint"}, {Name: "lint"}}},
	} {
		rs := RulesetConfig{Type: RulesetTypeBranch, Enforcement: RulesetEnforcementActive, Include: RefPatterns{"main"}, Rules: RulesetRulesConfig{StatusChecks: &s}}
		if err := rs.Validate(); err == nil {
			t.Errorf("expected Validate error for %+v", s)
		}
	}
}
