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

func TestActionsPlanApplyExport(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}
	actionsPath := "/repos/kurtisvg/github-iac/actions/permissions/workflow"
	readPerm := config.WorkflowPermissionsRead
	noApprove := config.Bool(false)

	t.Run("plans, applies (204 + verify GET), and exports workflow permissions", func(t *testing.T) {
		t.Parallel()
		livePerm, liveApprove := "write", true
		var gotPut map[string]any
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac":
				_, _ = w.Write([]byte(`{"description":"ok"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/labels":
				_, _ = w.Write([]byte(`[]`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/rulesets":
				_, _ = w.Write([]byte(`[]`))
			case r.Method == http.MethodGet && r.URL.Path == actionsPath:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"default_workflow_permissions":     livePerm,
					"can_approve_pull_request_reviews": liveApprove,
				})
			case r.Method == http.MethodPut && r.URL.Path == actionsPath:
				raw, _ := io.ReadAll(r.Body)
				gotPut = nil
				_ = json.Unmarshal(raw, &gotPut)
				if v, ok := gotPut["default_workflow_permissions"].(string); ok {
					livePerm = v
				}
				if v, ok := gotPut["can_approve_pull_request_reviews"].(bool); ok {
					liveApprove = v
				}
				w.WriteHeader(http.StatusNoContent)
			default:
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		cs, err := c.Plan(context.Background(), config.Config{
			Version: 1,
			Actions: &config.ActionsConfig{
				DefaultWorkflowPermissions: &readPerm,
				AllowCreateAndApprovePRs:   &noApprove,
			},
		})
		if err != nil || len(cs.Changes) != 2 ||
			cs.Changes[0].String() != `~ actions.default_workflow_permissions: "write" -> "read"` ||
			cs.Changes[1].String() != `~ actions.allow_create_and_approve_prs: true -> false` {
			t.Fatalf("Plan = (%v, %v)", cs.Changes, err)
		}
		if err := c.Apply(context.Background(), cs); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}
		if gotPut["default_workflow_permissions"] != "read" || gotPut["can_approve_pull_request_reviews"] != false {
			t.Fatalf("PUT body = %v", gotPut)
		}

		exported, err := c.Export(context.Background())
		if err != nil || exported.Actions == nil ||
			*exported.Actions.DefaultWorkflowPermissions != config.WorkflowPermissionsRead ||
			*exported.Actions.AllowCreateAndApprovePRs {
			t.Fatalf("Export = (%+v, %v)", exported.Actions, err)
		}
		raw, err := config.Marshal(exported)
		if err != nil {
			t.Fatal(err)
		}
		reparsed, err := config.Parse(".github/config.yaml", raw)
		if err != nil {
			t.Fatal(err)
		}
		if afterCS, err := c.Plan(context.Background(), reparsed); err != nil || !afterCS.Empty() {
			t.Fatalf("Plan(Export(live)) = (%+v, %v), want empty", afterCS, err)
		}
	})

	t.Run("verifies unchanged managed field via diffActions and rejects zero enum", func(t *testing.T) {
		t.Parallel()
		var verifyBody string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if verifyBody != "" {
				_, _ = w.Write([]byte(verifyBody))
				return
			}
			_, _ = w.Write([]byte(`{"default_workflow_permissions":"read","can_approve_pull_request_reviews":true}`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		var zeroPerm config.WorkflowPermissions
		if _, err := c.Plan(context.Background(), config.Config{
			Version: 1,
			Actions: &config.ActionsConfig{DefaultWorkflowPermissions: &zeroPerm},
		}); err == nil || !strings.Contains(err.Error(), "invalid default_workflow_permissions") {
			t.Fatalf("zero enum got %v", err)
		}

		cs, err := c.Plan(context.Background(), config.Config{
			Version: 1,
			Actions: &config.ActionsConfig{
				DefaultWorkflowPermissions: &readPerm,
				AllowCreateAndApprovePRs:   &noApprove,
			},
		})
		if err != nil || len(cs.Changes) != 1 {
			t.Fatalf("partial plan = (%v, %v)", cs.Changes, err)
		}
		verifyBody = `{"default_workflow_permissions":"write","can_approve_pull_request_reviews":false}`
		if err := c.Apply(context.Background(), cs); err == nil || !strings.Contains(err.Error(), "applied settings still differ") {
			t.Fatalf("drift on unchanged field got %v", err)
		}
		verifyBody = `{}`
		if err := c.Apply(context.Background(), cs); err == nil || !strings.Contains(err.Error(), "omitted default_workflow_permissions") {
			t.Fatalf("omitted verify field got %v", err)
		}
	})

	t.Run("handles omitted fields, permission hints, rate limits, and API errors", func(t *testing.T) {
		t.Parallel()
		var actionsStatus, putStatus, afterPutStatus int
		var actionsBody, rateLimitRemaining, retryAfter string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac":
				_, _ = w.Write([]byte(`{"description":"ok"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/labels":
				_, _ = w.Write([]byte(`[]`))
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/rulesets":
				_, _ = w.Write([]byte(`[]`))
			case r.Method == http.MethodGet && r.URL.Path == actionsPath:
				if rateLimitRemaining != "" {
					w.Header().Set("X-RateLimit-Remaining", rateLimitRemaining)
				}
				if retryAfter != "" {
					w.Header().Set("Retry-After", retryAfter)
				}
				if actionsStatus != 0 {
					w.WriteHeader(actionsStatus)
					_, _ = w.Write([]byte(actionsBody))
					return
				}
				_, _ = w.Write([]byte(actionsBody))
			case r.Method == http.MethodPut && r.URL.Path == actionsPath:
				if putStatus != 0 {
					w.WriteHeader(putStatus)
					return
				}
				actionsStatus = afterPutStatus
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}

		actionsBody = `{}`
		if _, err := c.Plan(context.Background(), config.Config{Version: 1, Actions: &config.ActionsConfig{DefaultWorkflowPermissions: &readPerm}}); err == nil || !strings.Contains(err.Error(), "omitted default_workflow_permissions") {
			t.Fatalf("omitted perm got %v", err)
		}
		if _, err := c.Plan(context.Background(), config.Config{Version: 1, Actions: &config.ActionsConfig{AllowCreateAndApprovePRs: &noApprove}}); err == nil || !strings.Contains(err.Error(), "omitted can_approve_pull_request_reviews") {
			t.Fatalf("omitted approve got %v", err)
		}
		if cfg, err := c.Export(context.Background()); err != nil || cfg.Actions != nil {
			t.Fatalf("Export({}) = (%+v, %v), want nil Actions", cfg.Actions, err)
		}

		actionsBody = `{"default_workflow_permissions":"invalid"}`
		if _, err := c.Export(context.Background()); err == nil || !strings.Contains(err.Error(), "default_workflow_permissions") {
			t.Fatalf("invalid live perm export got %v", err)
		}
		if _, err := c.Plan(context.Background(), config.Config{Version: 1, Actions: &config.ActionsConfig{DefaultWorkflowPermissions: &readPerm}}); err == nil || !strings.Contains(err.Error(), "invalid default_workflow_permissions") {
			t.Fatalf("invalid live perm plan got %v", err)
		}

		actionsBody = `{"message":"Resource not accessible"}`
		for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusConflict} {
			actionsStatus = status
			if cfg, err := c.Export(context.Background()); err != nil || cfg.Actions != nil {
				t.Fatalf("Export(%d) = (%+v, %v), want nil Actions", status, cfg.Actions, err)
			}
		}
		actionsStatus = http.StatusForbidden
		if _, err := c.Plan(context.Background(), config.Config{Version: 1, Actions: &config.ActionsConfig{DefaultWorkflowPermissions: &readPerm}}); err == nil || !strings.Contains(err.Error(), "Administration: Read-only") {
			t.Fatalf("plan 403 got %v", err)
		}

		// Primary and secondary (Retry-After) rate-limited 403s must fail hard.
		rateLimitRemaining, actionsBody = "0", `{"message":"API rate limit exceeded"}`
		if _, err := c.Export(context.Background()); err == nil || !strings.Contains(err.Error(), "rate limit") {
			t.Fatalf("primary rate-limit Export got %v", err)
		}
		rateLimitRemaining, retryAfter, actionsBody = "4999", "60", `{"message":"You have triggered an abuse detection mechanism"}`
		if _, err := c.Export(context.Background()); err == nil || !strings.Contains(err.Error(), "abuse") {
			t.Fatalf("secondary rate-limit Export got %v", err)
		}
		if _, err := c.Plan(context.Background(), config.Config{Version: 1, Actions: &config.ActionsConfig{DefaultWorkflowPermissions: &readPerm}}); err == nil || strings.Contains(err.Error(), "Administration:") {
			t.Fatalf("rate-limited Plan got %v, must not include permission hint", err)
		}
		rateLimitRemaining, retryAfter = "", ""

		actionsStatus = http.StatusInternalServerError
		if _, err := c.Export(context.Background()); err == nil || !strings.Contains(err.Error(), "500") {
			t.Fatalf("export 500 got %v", err)
		}
		if _, err := c.Plan(context.Background(), config.Config{Version: 1, Actions: &config.ActionsConfig{DefaultWorkflowPermissions: &readPerm}}); err == nil || !strings.Contains(err.Error(), "500") {
			t.Fatalf("plan 500 got %v", err)
		}

		actionsStatus, actionsBody = 0, `{"default_workflow_permissions":"write","can_approve_pull_request_reviews":true}`
		cs, err := c.Plan(context.Background(), config.Config{Version: 1, Actions: &config.ActionsConfig{DefaultWorkflowPermissions: &readPerm}})
		if err != nil {
			t.Fatal(err)
		}
		putStatus = http.StatusForbidden
		if err := c.Apply(context.Background(), cs); err == nil || !strings.Contains(err.Error(), "403 Forbidden") {
			t.Fatalf("PUT 403 got %v", err)
		}
		putStatus, afterPutStatus = 0, http.StatusInternalServerError
		if err := c.Apply(context.Background(), cs); err == nil || !strings.Contains(err.Error(), "500") {
			t.Fatalf("verify GET 500 got %v", err)
		}
	})
}
