package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurtisvg/github-iac/internal/config"
)

func TestPlanMinimalBranchRulesets(t *testing.T) {
	t.Parallel()
	repo := Repo{Owner: "kurtisvg", Name: "ahh"}

	t.Run("hydrates and plans creates, updates, and deletes", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("includes_parents") != "false" {
				t.Errorf("missing includes_parents=false on %s", r.URL.Path)
			}
			switch r.URL.Path {
			case "/repos/kurtisvg/ahh/rulesets":
				_, _ = w.Write([]byte(`[{"id":99,"name":"org","target":"branch","source_type":"Organization"},{"id":1,"name":"main","target":"branch","source_type":"Repository"},{"id":2,"name":"old","target":"branch","source_type":"Repository"}]`))
			case "/repos/kurtisvg/ahh/rulesets/1":
				_, _ = w.Write([]byte(`{"id":1,"name":"main","source_type":"Repository","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~DEFAULT_BRANCH","refs/heads/release/*","refs/heads/~ALL","refs/heads/refs/tags/v1"],"exclude":["refs/heads/release/old"]}},"rules":[]}`))
			case "/repos/kurtisvg/ahh/rulesets/2":
				_, _ = w.Write([]byte(`{"id":2,"name":"old","source_type":"Repository","target":"branch","enforcement":"disabled","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":[]}},"rules":[]}`))
			}
		}))
		defer srv.Close()
		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

		desired := config.Rulesets{
			"main": {
				Type:        config.RulesetTypeBranch,
				Enforcement: config.RulesetEnforcementDisabled,
				Include:     config.RefPatterns{"~DEFAULT_BRANCH", "refs/heads/release/*", "refs/heads/~ALL", "refs/heads/refs/tags/v1"},
				Exclude:     config.RefPatterns{"release/old"},
			},
			"release": {
				Type:        config.RulesetTypeBranch,
				Enforcement: config.RulesetEnforcementEvaluate,
				Include:     config.RefPatterns{"release/*"},
			},
		}
		cs, err := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &desired})
		if err != nil || len(cs.Changes) != 3 || cs.Changes[0].Kind != ChangeUpdate || cs.Changes[1].Kind != ChangeCreate || cs.Changes[2].Kind != ChangeDelete {
			t.Fatalf("Plan = (%+v, %v)", cs.Changes, err)
		}
		if len(cs.rulesetLiveIDs) != 2 {
			t.Fatalf("rulesetLiveIDs = %v, want 2 IDs", cs.rulesetLiveIDs)
		}

		// Programmatic validation fails before API calls.
		badName := config.Rulesets{"": {}}
		if _, err := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &badName}); err == nil {
			t.Fatal("expected invalid name error")
		}
		badCfg := config.Rulesets{"m": {}}
		if _, err := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &badCfg}); err == nil {
			t.Fatal("expected invalid config error")
		}
	})

	t.Run("fails closed on malformed live responses", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct{ name, raw, want string }{
			{"bad name", `{"name":" bad","target":"branch","enforcement":"active"}`, "invalid live ruleset name"},
			{"bad source_type", `{"name":"m","source_type":"Organization","target":"branch","enforcement":"active"}`, "unexpected source_type"},
			{"tag target", `{"name":"m","target":"tag","enforcement":"active"}`, "invalid ruleset type"},
			{"bad enforcement", `{"name":"m","target":"branch","enforcement":"bad"}`, "invalid ruleset enforcement"},
			{"missing bypass", `{"name":"m","target":"branch","enforcement":"active"}`, "omitted bypass_actors"},
			{"non-empty bypass", `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[{}]}`, "non-empty bypass_actors"},
			{"missing conditions", `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[]}`, "omitted conditions"},
			{"unknown condition", `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"x":{}}}`, "unsupported conditions"},
			{"missing ref_name", `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{}}`, "omitted conditions.ref_name"},
			{"bad ref", `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["refs/tags/v1"],"exclude":[]}}}`, "unsupported ref pattern"},
			{"empty prefix", `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["refs/heads/"],"exclude":[]}}}`, "unsupported ref pattern"},
			{"bad exclude", `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":["refs/tags/v1"]}}}`, "unsupported ref pattern"},
			{"unmodeled rule", `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":[]}},"rules":[{"type":"workflows"}]}`, "unsupported rule type"},
			{"empty include", `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":[],"exclude":[]}},"rules":[]}`, "at least one ref pattern"},
		} {
			var resp rulesetResponse
			_ = json.Unmarshal([]byte(tc.raw), &resp)
			if _, err := parseRuleset(resp); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("parse %s: got %v, want %q", tc.name, err, tc.want)
			}
		}
		var dst map[string]any
		if err := decodeStrictJSON(json.RawMessage(`{} {}`), &dst); err == nil {
			t.Fatal("expected trailing JSON error")
		}
		for _, tc := range []struct {
			name, listBody, detailBody string
			listStatus, detailStatus   int
			want                       string
		}{
			{"list 500", `{"message":"boom"}`, "", 500, 200, "boom"},
			{"bad source_type", `[{"id":1,"name":"m","target":"branch","source_type":""}]`, "", 200, 200, "unsupported source_type"},
			{"zero id", `[{"id":0,"name":"m","target":"branch","source_type":"Repository"}]`, "", 200, 200, "invalid live ruleset summary"},
			{"dup id", `[{"id":1,"name":"a","target":"branch","source_type":"Repository"},{"id":1,"name":"b","target":"branch","source_type":"Repository"}]`, "", 200, 200, "duplicate live ruleset ID"},
			{"dup name", `[{"id":1,"name":"a","target":"branch","source_type":"Repository"},{"id":2,"name":"a","target":"branch","source_type":"Repository"}]`, "", 200, 200, "duplicate live ruleset"},
			{"tag target", `[{"id":1,"name":"a","target":"tag","source_type":"Repository"}]`, "", 200, 200, "invalid ruleset type"},
			{"detail 500", `[{"id":1,"name":"m","target":"branch","source_type":"Repository"}]`, `{"message":"err"}`, 200, 500, "err"},
			{"mismatch", `[{"id":1,"name":"m","target":"branch","source_type":"Repository"}]`, `{"id":2,"name":"m","target":"branch"}`, 200, 200, "hydration mismatch"},
			{"bad detail", `[{"id":1,"name":"m","target":"branch","source_type":"Repository"}]`, `{"id":1,"name":"m","target":"branch","enforcement":"bad"}`, 200, 200, "invalid ruleset enforcement"},
		} {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/repos/kurtisvg/ahh/rulesets" {
					w.WriteHeader(tc.listStatus)
					_, _ = w.Write([]byte(tc.listBody))
					return
				}
				w.WriteHeader(tc.detailStatus)
				_, _ = w.Write([]byte(tc.detailBody))
			}))
			c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
			_, err := c.fetchRulesets(context.Background())
			srv.Close()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("hydrate %s: got %v, want %q", tc.name, err, tc.want)
			}
		}
	})
}
