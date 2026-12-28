package github

import (
	"context"
	"encoding/json"
	"io"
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

func TestApplyMinimalBranchRulesets(t *testing.T) {
	t.Parallel()
	repo := Repo{Owner: "kurtisvg", Name: "ahh"}

	t.Run("applies creates and updates before deletes", func(t *testing.T) {
		t.Parallel()
		var log []string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			log = append(log, r.Method+" "+r.URL.Path)
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets":
				_, _ = w.Write([]byte(`[{"id":1,"name":"main","target":"branch","source_type":"Repository"},{"id":2,"name":"old","target":"branch","source_type":"Repository"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets/1":
				_, _ = w.Write([]byte(`{"id":1,"name":"main","source_type":"Repository","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~DEFAULT_BRANCH"],"exclude":[]}},"rules":[]}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets/2":
				_, _ = w.Write([]byte(`{"id":2,"name":"old","source_type":"Repository","target":"branch","enforcement":"disabled","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":[]}},"rules":[]}`))
			case r.Method == http.MethodPost:
				var req rulesetResponse
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &req)
				req.ID = 10
				_ = json.NewEncoder(w).Encode(req)
			case r.Method == http.MethodPut:
				var req rulesetResponse
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &req)
				req.ID = 1
				_ = json.NewEncoder(w).Encode(req)
			case r.Method == http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer srv.Close()
		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

		desired := config.Rulesets{
			"main":    {Type: config.RulesetTypeBranch, Enforcement: config.RulesetEnforcementDisabled, Include: config.RefPatterns{"~DEFAULT_BRANCH"}},
			"release": {Type: config.RulesetTypeBranch, Enforcement: config.RulesetEnforcementActive, Include: config.RefPatterns{"release/*"}},
		}
		cs, err := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &desired})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(context.Background(), cs); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}
		want := []string{"PUT /repos/kurtisvg/ahh/rulesets/1", "POST /repos/kurtisvg/ahh/rulesets", "DELETE /repos/kurtisvg/ahh/rulesets/2"}
		if strings.Join(log[len(log)-3:], ",") != strings.Join(want, ",") {
			t.Fatalf("apply order = %v, want %v", log[len(log)-3:], want)
		}
	})

	t.Run("rejects reused IDs, verification drift, and API errors", func(t *testing.T) {
		t.Parallel()
		var postBody, putBody, delBody string
		var failStatus int
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets" {
				_, _ = w.Write([]byte(`[{"id":1,"name":"main","target":"branch","source_type":"Repository"}]`))
				return
			}
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"id":1,"name":"main","source_type":"Repository","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~DEFAULT_BRANCH"],"exclude":[]}},"rules":[]}`))
				return
			}
			if failStatus != 0 {
				w.WriteHeader(failStatus)
				return
			}
			switch r.Method {
			case http.MethodPost:
				_, _ = w.Write([]byte(postBody))
			case http.MethodPut:
				_, _ = w.Write([]byte(putBody))
			case http.MethodDelete:
				_, _ = w.Write([]byte(delBody))
			}
		}))
		defer srv.Close()
		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

		createRS := config.Rulesets{
			"main": {Type: config.RulesetTypeBranch, Enforcement: config.RulesetEnforcementActive, Include: config.RefPatterns{"~DEFAULT_BRANCH"}},
			"new":  {Type: config.RulesetTypeBranch, Enforcement: config.RulesetEnforcementActive, Include: config.RefPatterns{"~ALL"}, Exclude: config.RefPatterns{"sandbox/*"}},
		}
		csCreate, _ := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &createRS})
		for _, tc := range []struct{ body, want string }{
			{`{"id":1,"name":"new","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":["refs/heads/sandbox/*"]}},"rules":[]}`, "reused existing ruleset ID 1"},
			{`{"id":0,"name":"new","target":"branch"}`, "response identity"},
			{`{"id":9,"name":"new","target":"branch","enforcement":"bad"}`, "invalid ruleset enforcement"},
			{`{"id":9,"name":"new","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~DEFAULT_BRANCH"],"exclude":[]}},"rules":[]}`, "still differs"},
		} {
			postBody = tc.body
			if err := c.Apply(context.Background(), csCreate); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("POST %s: got %v, want %q", tc.want, err, tc.want)
			}
		}
		failStatus = http.StatusInternalServerError
		if err := c.Apply(context.Background(), csCreate); err == nil {
			t.Fatal("expected POST 500 error")
		}

		updRS := config.Rulesets{"main": {Type: config.RulesetTypeBranch, Enforcement: config.RulesetEnforcementDisabled, Include: config.RefPatterns{"~ALL"}, Exclude: config.RefPatterns{"old"}}}
		csUpd, _ := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &updRS})
		if err := c.Apply(context.Background(), csUpd); err == nil {
			t.Fatal("expected PUT 500 error")
		}
		failStatus = 0
		putBody = `{"id":1,"name":"main","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":["refs/heads/old"]}},"rules":[]}`
		if err := c.Apply(context.Background(), csUpd); err == nil || !strings.Contains(err.Error(), "still differs") {
			t.Fatalf("PUT drift got %v", err)
		}
		emptyRS := config.Rulesets{}
		csDel, _ := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &emptyRS})
		delBody = `{}`
		if err := c.Apply(context.Background(), csDel); err == nil || !strings.Contains(err.Error(), "expected empty response body") {
			t.Fatalf("non-empty DELETE got %v", err)
		}
		failStatus = http.StatusInternalServerError
		if err := c.Apply(context.Background(), csDel); err == nil {
			t.Fatal("expected DELETE 500 error")
		}
		if err := c.applyRulesets(context.Background(), []rulesetOp{{kind: ChangeKind{value: "bogus"}}}, nil); err == nil {
			t.Fatal("expected unsupported action error")
		}
	})
}

func TestExportMinimalBranchRulesets(t *testing.T) {
	t.Parallel()
	repo := Repo{Owner: "kurtisvg", Name: "ahh"}

	t.Run("exports branch rulesets and round-trips with empty plan", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/kurtisvg/ahh":
				_, _ = w.Write([]byte(`{"description":"ok"}`))
			case "/repos/kurtisvg/ahh/actions/permissions/workflow":
				_, _ = w.Write([]byte(`{}`))
			case "/repos/kurtisvg/ahh/labels":
				_, _ = w.Write([]byte(`[]`))
			case "/repos/kurtisvg/ahh/rulesets":
				_, _ = w.Write([]byte(`[{"id":1,"name":"main","target":"branch","source_type":"Repository"}]`))
			case "/repos/kurtisvg/ahh/rulesets/1":
				_, _ = w.Write([]byte(`{"id":1,"name":"main","source_type":"Repository","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~DEFAULT_BRANCH","refs/heads/release/*"],"exclude":["refs/heads/release/old"]}},"rules":[]}`))
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			}
		}))
		defer srv.Close()

		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		cfg, err := c.Export(context.Background())
		if err != nil || cfg.Rulesets == nil || len(*cfg.Rulesets) != 1 {
			t.Fatalf("Export = (%+v, %v)", cfg.Rulesets, err)
		}
		raw, err := config.Marshal(cfg)
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}
		reparsed, err := config.Parse(".github/config.yaml", raw)
		if err != nil {
			t.Fatalf("Parse failed: %v\n%s", err, raw)
		}
		cs, err := c.Plan(context.Background(), reparsed)
		if err != nil || !cs.Empty() {
			t.Fatalf("Plan(Export(live)) = (%+v, %v), want empty", cs, err)
		}
	})

	t.Run("exports empty rulesets map when repo has none", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/kurtisvg/ahh":
				_, _ = w.Write([]byte(`{"description":"ok"}`))
			case "/repos/kurtisvg/ahh/actions/permissions/workflow":
				_, _ = w.Write([]byte(`{}`))
			case "/repos/kurtisvg/ahh/labels", "/repos/kurtisvg/ahh/rulesets":
				_, _ = w.Write([]byte(`[]`))
			}
		}))
		defer srv.Close()

		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		cfg, err := c.Export(context.Background())
		if err != nil || cfg.Rulesets == nil || len(*cfg.Rulesets) != 0 {
			t.Fatalf("Export = (%+v, %v), want empty non-nil rulesets", cfg.Rulesets, err)
		}
		raw, err := config.Marshal(cfg)
		if err != nil || !strings.Contains(string(raw), "rulesets: {}") {
			t.Fatalf("Marshal = (%s, %v), want rulesets: {}", raw, err)
		}
		reparsed, err := config.Parse(".github/config.yaml", raw)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if cs, err := c.Plan(context.Background(), reparsed); err != nil || !cs.Empty() {
			t.Fatalf("Plan(Export(live)) = (%+v, %v), want empty", cs, err)
		}
	})

	t.Run("skips Pro/Team-plan 403 but fails closed on rate limit or permission 403", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, body, rateLimitRemaining string
			status                         int
			wantErr                        string
		}{
			{"plan upgrade 403", `{"message":"Upgrade to GitHub Pro or make this repository public to enable this feature."}`, "", http.StatusForbidden, ""},
			{"rate limited 403", `{"message":"Upgrade to GitHub Pro"}`, "0", http.StatusForbidden, "export kurtisvg/ahh: rulesets:"},
			{"permission 403", `{"message":"Resource not accessible by personal access token"}`, "", http.StatusForbidden, "Resource not accessible"},
			{"server 500", `{"message":"boom"}`, "", http.StatusInternalServerError, "boom"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/repos/kurtisvg/ahh":
						_, _ = w.Write([]byte(`{"description":"ok"}`))
					case "/repos/kurtisvg/ahh/actions/permissions/workflow":
						_, _ = w.Write([]byte(`{}`))
					case "/repos/kurtisvg/ahh/labels":
						_, _ = w.Write([]byte(`[]`))
					case "/repos/kurtisvg/ahh/rulesets":
						if tc.rateLimitRemaining != "" {
							w.Header().Set("X-RateLimit-Remaining", tc.rateLimitRemaining)
						}
						w.WriteHeader(tc.status)
						_, _ = w.Write([]byte(tc.body))
					}
				}))
				defer srv.Close()

				c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
				cfg, err := c.Export(context.Background())
				if tc.wantErr == "" {
					if err != nil || cfg.Rulesets != nil {
						t.Fatalf("got (%+v, %v), want nil rulesets", cfg.Rulesets, err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got %v, want %q", err, tc.wantErr)
				}
			})
		}
	})
}

func TestBooleanBranchRulesetRules(t *testing.T) {
	t.Parallel()
	repo := Repo{Owner: "kurtisvg", Name: "ahh"}

	t.Run("plans, applies, and exports all four boolean rules", func(t *testing.T) {
		t.Parallel()
		var live rulesetResponse
		_ = json.Unmarshal([]byte(`{"id":1,"name":"main","source_type":"Repository","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~DEFAULT_BRANCH"],"exclude":[]}},"rules":[{"type":"deletion"}]}`), &live)
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh":
				_, _ = w.Write([]byte(`{"description":"ok"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/actions/permissions/workflow":
				_, _ = w.Write([]byte(`{}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/labels":
				_, _ = w.Write([]byte(`[]`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets":
				_, _ = w.Write([]byte(`[{"id":1,"name":"main","target":"branch","source_type":"Repository"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets/1":
				_ = json.NewEncoder(w).Encode(live)
			case r.Method == http.MethodPut && r.URL.Path == "/repos/kurtisvg/ahh/rulesets/1":
				var req rulesetResponse
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &req)
				req.ID = 1
				req.SourceType = "Repository"
				live = req
				_ = json.NewEncoder(w).Encode(live)
			}
		}))
		defer srv.Close()

		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		desired := config.Rulesets{
			"main": {
				Type:        config.RulesetTypeBranch,
				Enforcement: config.RulesetEnforcementActive,
				Include:     config.RefPatterns{"~DEFAULT_BRANCH"},
				Rules: config.RulesetRulesConfig{
					RestrictCreate:       true,
					RestrictDelete:       false,
					RestrictForcePush:    true,
					RequireLinearHistory: true,
				},
			},
		}
		cs, err := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &desired})
		if err != nil || len(cs.Changes) != 1 {
			t.Fatalf("Plan = (%+v, %v)", cs.Changes, err)
		}
		for _, sub := range []string{"restrict_create false -> true", "restrict_delete true -> false", "restrict_force_push false -> true", "require_linear_history false -> true"} {
			if !strings.Contains(cs.Changes[0].Summary, sub) {
				t.Errorf("summary %q missing %q", cs.Changes[0].Summary, sub)
			}
		}
		if err := c.Apply(context.Background(), cs); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}
		exported, err := c.Export(context.Background())
		if err != nil {
			t.Fatalf("Export failed: %v", err)
		}
		raw, _ := config.Marshal(exported)
		reparsed, err := config.Parse(".github/config.yaml", raw)
		if err != nil {
			t.Fatalf("Parse failed: %v\n%s", err, raw)
		}
		after, err := c.Plan(context.Background(), reparsed)
		if err != nil || !after.Empty() {
			t.Fatalf("Plan(Export(live)) = (%+v, %v), want empty", after, err)
		}
	})

	t.Run("rejects duplicate boolean rules or unexpected parameters", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct{ raw, want string }{
			{`{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":[]}},"rules":[{"type":"deletion"},{"type":"deletion"}]}`, "duplicate rule type"},
			{`{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":[]}},"rules":[{"type":"creation","parameters":{"x":1}}]}`, "unexpected parameters"},
		} {
			var resp rulesetResponse
			_ = json.Unmarshal([]byte(tc.raw), &resp)
			if _, err := parseRuleset(resp); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("parse %s: got %v, want %q", tc.want, err, tc.want)
			}
		}
	})
}

func TestPullRequestRulesetRule(t *testing.T) {
	t.Parallel()
	repo := Repo{Owner: "kurtisvg", Name: "ahh"}

	t.Run("plans, carries forward optional fields on PUT, applies, and exports", func(t *testing.T) {
		t.Parallel()
		var live rulesetResponse
		_ = json.Unmarshal([]byte(`{"id":1,"name":"main","source_type":"Repository","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~DEFAULT_BRANCH"],"exclude":[]}},"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":0,"dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,"require_last_push_approval":false,"required_review_thread_resolution":false,"require_extra_approval_for_unattributed_changes":true,"allowed_merge_methods":["rebase","squash"]}}]}`), &live)
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh":
				_, _ = w.Write([]byte(`{"description":"ok"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/actions/permissions/workflow":
				_, _ = w.Write([]byte(`{}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/labels":
				_, _ = w.Write([]byte(`[]`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets":
				_, _ = w.Write([]byte(`[{"id":1,"name":"main","target":"branch","source_type":"Repository"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets/1":
				_ = json.NewEncoder(w).Encode(live)
			case r.Method == http.MethodPut && r.URL.Path == "/repos/kurtisvg/ahh/rulesets/1":
				var req rulesetResponse
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &req)
				req.ID = 1
				req.SourceType = "Repository"
				live = req
				_ = json.NewEncoder(w).Encode(live)
			}
		}))
		defer srv.Close()

		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

		// Order-insensitive merge methods and omitted optional fields produce no diff.
		sameMethods := config.MergeMethods{config.MergeMethodSquash, config.MergeMethodRebase}
		same := config.Rulesets{
			"main": {
				Type:        config.RulesetTypeBranch,
				Enforcement: config.RulesetEnforcementActive,
				Include:     config.RefPatterns{"~DEFAULT_BRANCH"},
				Rules:       config.RulesetRulesConfig{PullRequest: &config.PullRequestRuleConfig{AllowedMergeMethods: &sameMethods}},
			},
		}
		if cs, err := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &same}); err != nil || !cs.Empty() {
			t.Fatalf("expected empty plan, got (%+v, %v)", cs.Changes, err)
		}

		// Updating required_approvals with optional fields omitted carries live optional fields forward.
		upd := config.Rulesets{
			"main": {
				Type:        config.RulesetTypeBranch,
				Enforcement: config.RulesetEnforcementActive,
				Include:     config.RefPatterns{"~DEFAULT_BRANCH"},
				Rules: config.RulesetRulesConfig{
					PullRequest: &config.PullRequestRuleConfig{
						RequiredApprovals:             1,
						DismissStaleReviews:           true,
						RequireCodeOwnerReview:        true,
						RequireLastPushApproval:       true,
						RequireConversationResolution: true,
					},
				},
			},
		}
		cs, err := c.Plan(context.Background(), config.Config{Version: 1, Rulesets: &upd})
		if err != nil || len(cs.Changes) != 1 {
			t.Fatalf("Plan = (%+v, %v)", cs.Changes, err)
		}
		if err := c.Apply(context.Background(), cs); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}
		exported, err := c.Export(context.Background())
		if err != nil {
			t.Fatalf("Export failed: %v", err)
		}
		gotPR := (*exported.Rulesets)["main"].Rules.PullRequest
		if gotPR == nil || gotPR.RequiredApprovals != 1 ||
			gotPR.RequireExtraApprovalForUnattributedChanges == nil || !*gotPR.RequireExtraApprovalForUnattributedChanges ||
			gotPR.AllowedMergeMethods == nil || len(*gotPR.AllowedMergeMethods) != 2 {
			t.Fatalf("carried-forward fields lost after Apply/Export: %+v", gotPR)
		}
		raw, _ := config.Marshal(exported)
		reparsed, err := config.Parse(".github/config.yaml", raw)
		if err != nil {
			t.Fatalf("Parse failed: %v\n%s", err, raw)
		}
		if after, err := c.Plan(context.Background(), reparsed); err != nil || !after.Empty() {
			t.Fatalf("Plan(Export(live)) = (%+v, %v), want empty", after, err)
		}

		// Diff added, removed, and optional field updates.
		extraFalse := config.Bool(false)
		squashOnly := config.MergeMethods{config.MergeMethodSquash}
		if s, ch := diffRuleset(config.RulesetConfig{}, upd["main"]); !ch || !strings.Contains(s, "pull_request (added)") {
			t.Errorf("added diff = (%q, %t)", s, ch)
		}
		if s, ch := diffRuleset(upd["main"], config.RulesetConfig{}); !ch || !strings.Contains(s, "pull_request (removed)") {
			t.Errorf("removed diff = (%q, %t)", s, ch)
		}
		wantOpt := (*exported.Rulesets)["main"]
		prCopy := *wantOpt.Rules.PullRequest
		prCopy.RequireExtraApprovalForUnattributedChanges = &extraFalse
		prCopy.AllowedMergeMethods = &squashOnly
		wantOpt.Rules.PullRequest = &prCopy
		if s, ch := diffRuleset((*exported.Rulesets)["main"], wantOpt); !ch ||
			!strings.Contains(s, "require_extra_approval_for_unattributed_changes") ||
			!strings.Contains(s, "allowed_merge_methods -> [squash]") {
			t.Errorf("optional diff = (%q, %t)", s, ch)
		}
	})

	t.Run("fails closed on invalid or unmodeled live pull_request parameters", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct{ params, want string }{
			{`null`, "omitted parameters"},
			{`{"unknown":true}`, "unsupported pull_request parameters"},
			{`{"required_approving_review_count":0}`, "omitted required parameters"},
			{`{"required_approving_review_count":0,"dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,"require_last_push_approval":false,"required_review_thread_resolution":false,"required_reviewers":[{"reviewer":{"id":1}}]}`, "required_reviewers"},
			{`{"required_approving_review_count":0,"dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,"require_last_push_approval":false,"required_review_thread_resolution":false,"automatic_copilot_code_review_enabled":true}`, "automatic_copilot_code_review_enabled"},
			{`{"required_approving_review_count":11,"dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,"require_last_push_approval":false,"required_review_thread_resolution":false}`, "between 0 and 10"},
			{`{"required_approving_review_count":0,"dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,"require_last_push_approval":false,"required_review_thread_resolution":false,"allowed_merge_methods":["fast-forward"]}`, "invalid merge method"},
			{`{"required_approving_review_count":0,"dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,"require_last_push_approval":false,"required_review_thread_resolution":false,"allowed_merge_methods":[]}`, "at least one merge method"},
		} {
			raw := `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":[]}},"rules":[{"type":"pull_request","parameters":` + tc.params + `}]}`
			var resp rulesetResponse
			_ = json.Unmarshal([]byte(raw), &resp)
			if _, err := parseRuleset(resp); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("parse %s: got %v, want %q", tc.want, err, tc.want)
			}
		}
	})
}

func TestStatusChecksRulesetRule(t *testing.T) {
	t.Parallel()
	repo := Repo{Owner: "kurtisvg", Name: "ahh"}

	t.Run("resolves app slugs with caching, plans, applies, and exports full ruleset", func(t *testing.T) {
		t.Parallel()
		var appLookups int
		var live rulesetResponse
		_ = json.Unmarshal([]byte(`{"id":1,"name":"main","source_type":"Repository","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~DEFAULT_BRANCH"],"exclude":[]}},"rules":[{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_linear_history"},{"type":"pull_request","parameters":{"required_approving_review_count":0,"dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,"require_last_push_approval":false,"required_review_thread_resolution":false,"require_extra_approval_for_unattributed_changes":true,"allowed_merge_methods":["merge","squash","rebase"]}},{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":false,"do_not_enforce_on_create":false,"required_status_checks":[{"context":"lint","integration_id":15368},{"context":"test","integration_id":15368}]}}]}`), &live)

		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/apps/codecov":
				appLookups++
				_, _ = w.Write([]byte(`{"id":254,"slug":"codecov"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh":
				_, _ = w.Write([]byte(`{"description":"ok"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/actions/permissions/workflow":
				_, _ = w.Write([]byte(`{}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/labels":
				_, _ = w.Write([]byte(`[]`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets":
				_, _ = w.Write([]byte(`[{"id":1,"name":"main","target":"branch","source_type":"Repository"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/ahh/rulesets/1":
				_ = json.NewEncoder(w).Encode(live)
			case r.Method == http.MethodPut && r.URL.Path == "/repos/kurtisvg/ahh/rulesets/1":
				var req rulesetResponse
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &req)
				req.ID = 1
				req.SourceType = "Repository"
				live = req
				_ = json.NewEncoder(w).Encode(live)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			}
		}))
		defer srv.Close()

		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

		// Exporting live emits well-known github-actions slug and round-trips with zero diff.
		exported, err := c.Export(context.Background())
		if err != nil {
			t.Fatalf("Export failed: %v", err)
		}
		raw, err := config.Marshal(exported)
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}
		if !strings.Contains(string(raw), "app: github-actions") {
			t.Fatalf("expected exported YAML to use github-actions slug:\n%s", raw)
		}
		reparsed, err := config.Parse(".github/config.yaml", raw)
		if err != nil {
			t.Fatalf("Parse failed: %v\n%s", err, raw)
		}
		if cs, err := c.Plan(context.Background(), reparsed); err != nil || !cs.Empty() {
			t.Fatalf("Plan(Export(live)) = (%+v, %v), want empty", cs.Changes, err)
		}

		// Update with two codecov checks (should only hit /apps/codecov once), renovate, and an any-source check.
		desiredYAML := `version: 1
rulesets:
  main:
    type: branch
    enforcement: active
    include: [~DEFAULT_BRANCH]
    rules:
      restrict_delete: true
      restrict_force_push: true
      require_linear_history: true
      pull_request: {}
      status_checks:
        require_up_to_date: true
        checks:
          - name: lint
            app: github-actions
          - name: deps
            app: renovate
          - name: cov/project
            app: codecov
          - name: cov/patch
            app: codecov
          - legacy-check
`
		desiredCfg, err := config.Parse(".github/config.yaml", []byte(desiredYAML))
		if err != nil {
			t.Fatalf("Parse desired failed: %v", err)
		}
		cs, err := c.Plan(context.Background(), desiredCfg)
		if err != nil || len(cs.Changes) != 1 || appLookups != 1 {
			t.Fatalf("Plan = (%+v, %v) lookups=%d", cs.Changes, err, appLookups)
		}
		if !strings.Contains(cs.Changes[0].Summary, "status_checks.require_up_to_date false -> true") ||
			!strings.Contains(cs.Changes[0].Summary, "status_checks.checks") {
			t.Errorf("unexpected summary: %q", cs.Changes[0].Summary)
		}
		if err := c.Apply(context.Background(), cs); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		// Re-export emits github-actions, renovate, numeric 254 for codecov, and plain legacy-check.
		afterExport, err := c.Export(context.Background())
		if err != nil {
			t.Fatalf("re-Export failed: %v", err)
		}
		afterRaw, _ := config.Marshal(afterExport)
		for _, want := range []string{"app: github-actions", "app: renovate", "app: 254", "- legacy-check"} {
			if !strings.Contains(string(afterRaw), want) {
				t.Errorf("re-exported YAML missing %q:\n%s", want, afterRaw)
			}
		}
		afterCfg, err := config.Parse(".github/config.yaml", afterRaw)
		if err != nil {
			t.Fatalf("re-Parse failed: %v", err)
		}
		if afterCS, err := c.Plan(context.Background(), afterCfg); err != nil || !afterCS.Empty() {
			t.Fatalf("Plan(Export(live)) after apply = (%+v, %v)", afterCS.Changes, err)
		}
		// Order-insensitive re-plan with original codecov slug produces no diff.
		if slugCS, err := c.Plan(context.Background(), desiredCfg); err != nil || !slugCS.Empty() {
			t.Fatalf("Plan(slug config) after apply = (%+v, %v)", slugCS.Changes, err)
		}

		// Diff added/removed.
		wantSC := (*afterExport.Rulesets)["main"]
		if s, ch := diffRuleset(config.RulesetConfig{}, wantSC); !ch || !strings.Contains(s, "status_checks (added)") {
			t.Errorf("added diff = (%q, %t)", s, ch)
		}
		if s, ch := diffRuleset(wantSC, config.RulesetConfig{}); !ch || !strings.Contains(s, "status_checks (removed)") {
			t.Errorf("removed diff = (%q, %t)", s, ch)
		}
	})

	t.Run("fails closed on app lookup errors, post-resolution duplicates, and invalid live payloads", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/apps/codecov":
				_, _ = w.Write([]byte(`{"id":254,"slug":"codecov"}`))
			case "/apps/wrong-slug":
				_, _ = w.Write([]byte(`{"id":99,"slug":"other"}`))
			case "/apps/missing":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"Not Found"}`))
			}
		}))
		defer srv.Close()
		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

		for _, tc := range []struct{ yaml, want string }{
			{
				"version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - {name: cov, app: codecov}\n          - {name: cov, app: 254}\n",
				"duplicate status check",
			},
			{
				"version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - {name: cov, app: wrong-slug}\n",
				"unexpected response",
			},
			{
				"version: 1\nrulesets:\n  m:\n    type: branch\n    enforcement: active\n    include: [main]\n    rules:\n      status_checks:\n        checks:\n          - {name: cov, app: missing}\n",
				"Not Found",
			},
		} {
			cfg, err := config.Parse(".github/config.yaml", []byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			if _, err := c.Plan(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Plan(%s): got %v, want %q", tc.want, err, tc.want)
			}
		}

		// Encode fails closed if an unresolved slug reaches encodeStatusChecksRule directly.
		unresolved, _ := config.ParseStatusAppSlug("codecov")
		if _, err := encodeStatusChecksRule(&config.StatusChecksRuleConfig{
			Checks: config.StatusChecks{{Name: "cov", App: &unresolved}},
		}); err == nil || !strings.Contains(err.Error(), "unresolved app") {
			t.Fatalf("encode unresolved got %v", err)
		}

		for _, tc := range []struct{ params, want string }{
			{`null`, "omitted parameters"},
			{`{"unknown":true}`, "unsupported required_status_checks parameters"},
			{`{"required_status_checks":[{"context":"lint"}]}`, "omitted strict_required_status_checks_policy"},
			{`{"strict_required_status_checks_policy":false,"do_not_enforce_on_create":true,"required_status_checks":[{"context":"lint"}]}`, "do_not_enforce_on_create"},
			{`{"strict_required_status_checks_policy":false,"required_status_checks":[]}`, "at least one status check"},
			{`{"strict_required_status_checks_policy":false,"required_status_checks":[{"context":"lint","integration_id":0}]}`, "app ID must be positive"},
			{`{"strict_required_status_checks_policy":false,"required_status_checks":[{"context":"lint"},{"context":"lint"}]}`, "duplicate status check"},
		} {
			raw := `{"name":"m","target":"branch","enforcement":"active","bypass_actors":[],"conditions":{"ref_name":{"include":["~ALL"],"exclude":[]}},"rules":[{"type":"required_status_checks","parameters":` + tc.params + `}]}`
			var resp rulesetResponse
			_ = json.Unmarshal([]byte(raw), &resp)
			if _, err := parseRuleset(resp); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("parse %s: got %v, want %q", tc.want, err, tc.want)
			}
		}
	})
}
