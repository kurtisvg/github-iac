package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/kurtisvg/github-iac/internal/config"
)

func TestPlanLabels(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}

	t.Run("plans creates, updates, unmanaged descriptions, and prunes in deterministic order", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/repos/kurtisvg/github-iac/labels" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`[
				{"name":"Bug","color":"d73a4a","description":"old"},
				{"name":"same","color":"0075CA","description":"unmanaged kept"},
				{"name":"stale","color":"cccccc","description":""}
			]`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}

		bugDesc := config.LabelDescription("Broken")
		cfg := config.Config{
			Version: 1,
			Labels: &config.LabelsConfig{
				"bug":     {Color: "d73a4a", Description: &bugDesc},
				"new-lbl": {Color: "0e8a16"},
				"same":    {Color: "0075ca"}, // omitted description leaves "unmanaged kept" untouched
			},
		}
		cs, err := c.Plan(context.Background(), cfg)
		if err != nil {
			t.Fatalf("Plan failed: %v", err)
		}
		if len(cs.Changes) != 3 {
			t.Fatalf("got %d changes, want 3:\n%v", len(cs.Changes), cs.Changes)
		}
		wantKinds := []ChangeKind{ChangeUpdate, ChangeCreate, ChangeDelete}
		for i, want := range wantKinds {
			if cs.Changes[i].Kind != want {
				t.Errorf("change[%d] kind = %s, want %s (%s)", i, cs.Changes[i].Kind, want, cs.Changes[i])
			}
		}
		if cs.Changes[0].String() != `~ label."bug": "Bug" (#d73a4a "old") -> "bug" (#d73a4a "Broken")` ||
			cs.Changes[1].String() != `+ label."new-lbl": #0e8a16 ""` ||
			cs.Changes[2].String() != `- label."stale": delete` {
			t.Errorf("unexpected diff lines:\n%v", cs.Changes)
		}
	})

	t.Run("fail-closed errors on dot segments and invalid live labels", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, body, wantSubstr string
		}{
			{"empty live name", `[{"name":"","color":"000000"}]`, "non-empty"},
			{"dot live name", `[{"name":".","color":"000000"}]`, "not allowed"},
			{"dotdot live name", `[{"name":"..","color":"000000"}]`, "not allowed"},
			{"duplicate live names", `[{"name":"Bug","color":"000000"},{"name":"bug","color":"ffffff"}]`, "duplicate live labels"},
			{"non-hex live color", `[{"name":"bug","color":"red"}]`, "invalid hex color"},
			{"unsafe live color", "[{\"name\":\"bug\",\"color\":\"\\u001b[31m\"}]", "invalid hex color"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
				if err != nil {
					t.Fatal(err)
				}
				_, err = c.Plan(context.Background(), config.Config{
					Version: 1,
					Labels:  &config.LabelsConfig{},
				})
				if err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("got %v, want %q", err, tc.wantSubstr)
				}
			})
		}

		errSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer errSrv.Close()
		ec, _ := New("tok", repo, WithBaseURL(errSrv.URL), WithHTTPClient(errSrv.Client()))
		if _, err := ec.Plan(context.Background(), config.Config{Version: 1, Labels: &config.LabelsConfig{}}); err == nil {
			t.Fatal("expected API error")
		}
	})
}

func TestApplyLabels(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}

	t.Run("executes creates, casing/clear updates, and deletes in order with escaped paths", func(t *testing.T) {
		t.Parallel()
		var calls []string
		patchBodies := make(map[string]map[string]any)
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`[
					{"name":"Case/Slash","color":"0075ca","description":"untouched"},
					{"name":"help wanted","color":"bbbbbb","description":"clear me"},
					{"name":"to/drop","color":"cccccc","description":""}
				]`))
				return
			}
			calls = append(calls, r.Method+" "+r.URL.EscapedPath())
			raw, _ := io.ReadAll(r.Body)
			switch r.Method {
			case http.MethodPost:
				_, _ = w.Write(raw)
			case http.MethodPatch:
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				patchBodies[r.URL.EscapedPath()] = body

				var p labelUpdatePayload
				_ = json.Unmarshal(raw, &p)
				name := p.NewName
				if name == "" {
					name = "help wanted"
				}
				desc := "untouched"
				if p.Description != nil {
					desc = string(*p.Description)
				}
				_ = json.NewEncoder(w).Encode(labelResponse{Name: name, Color: p.Color, Description: &desc})
			case http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		emptyDesc := config.LabelDescription("")
		cs, err := c.Plan(context.Background(), config.Config{
			Version: 1,
			Labels: &config.LabelsConfig{
				"case/slash":  {Color: "0075ca"},                          // casing-only update, description omitted
				"create-me":   {Color: "0e8a16"},                          // create
				"help wanted": {Color: "0075ca", Description: &emptyDesc}, // explicit "" clears description
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(context.Background(), cs); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}
		wantCalls := []string{
			"PATCH /repos/kurtisvg/github-iac/labels/Case%2FSlash",
			"POST /repos/kurtisvg/github-iac/labels",
			"PATCH /repos/kurtisvg/github-iac/labels/help%20wanted",
			"DELETE /repos/kurtisvg/github-iac/labels/to%2Fdrop",
		}
		if !slices.Equal(calls, wantCalls) {
			t.Fatalf("calls = %v, want %v", calls, wantCalls)
		}
		if body := patchBodies["/repos/kurtisvg/github-iac/labels/Case%2FSlash"]; body["new_name"] != "case/slash" || body["description"] != nil {
			t.Errorf("casing-only PATCH = %v, want new_name=case/slash without description", body)
		}
		if body := patchBodies["/repos/kurtisvg/github-iac/labels/help%20wanted"]; body["description"] != "" {
			t.Errorf("clear description PATCH = %v, want explicit empty description", body)
		}
	})

	t.Run("prunes all live labels when labels is empty map", func(t *testing.T) {
		t.Parallel()
		var deleted []string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`[{"name":"b","color":"000000"},{"name":"a","color":"ffffff"}]`))
				return
			}
			deleted = append(deleted, r.URL.EscapedPath())
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()

		c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		cs, err := c.Plan(context.Background(), config.Config{Version: 1, Labels: &config.LabelsConfig{}})
		if err != nil || c.Apply(context.Background(), cs) != nil {
			t.Fatalf("prune all err = %v", err)
		}
		want := []string{"/repos/kurtisvg/github-iac/labels/a", "/repos/kurtisvg/github-iac/labels/b"}
		if !slices.Equal(deleted, want) {
			t.Fatalf("deleted = %v, want %v", deleted, want)
		}
	})

	t.Run("fails on response mismatch, unsafe color escaping, or API error", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, liveJSON string
			desired        config.LabelsConfig
			handler        func(http.ResponseWriter, *http.Request)
			wantSubstr     string
		}{
			{
				name:     "create mismatch",
				liveJSON: `[]`,
				desired:  config.LabelsConfig{"bug": {Color: "d73a4a"}},
				handler: func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(`{"name":"bug","color":"000000","description":""}`))
				},
				wantSubstr: "still differs",
			},
			{
				name:     "create unsafe color escaped",
				liveJSON: `[]`,
				desired:  config.LabelsConfig{"bug": {Color: "d73a4a"}},
				handler: func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte("{\"name\":\"bug\",\"color\":\"\\u001b[31m\",\"description\":\"\"}"))
				},
				wantSubstr: `"\x1b[31m"`,
			},
			{
				name:     "create API error",
				liveJSON: `[]`,
				desired:  config.LabelsConfig{"bug": {Color: "d73a4a"}},
				handler: func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusForbidden)
				},
				wantSubstr: "403 Forbidden",
			},
			{
				name:     "update mismatch",
				liveJSON: `[{"name":"bug","color":"000000"}]`,
				desired:  config.LabelsConfig{"bug": {Color: "d73a4a"}},
				handler: func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(`{"name":"bug","color":"000000","description":""}`))
				},
				wantSubstr: "still differs",
			},
			{
				name:     "update API error",
				liveJSON: `[{"name":"bug","color":"000000"}]`,
				desired:  config.LabelsConfig{"bug": {Color: "d73a4a"}},
				handler: func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusUnprocessableEntity)
				},
				wantSubstr: "422 Unprocessable Entity",
			},
			{
				name:     "delete API error",
				liveJSON: `[{"name":"stale","color":"000000"}]`,
				desired:  config.LabelsConfig{},
				handler: func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusForbidden)
				},
				wantSubstr: "403 Forbidden",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						_, _ = w.Write([]byte(tc.liveJSON))
						return
					}
					tc.handler(w, r)
				}))
				defer srv.Close()

				c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
				ls := tc.desired
				cs, err := c.Plan(context.Background(), config.Config{Version: 1, Labels: &ls})
				if err != nil {
					t.Fatal(err)
				}
				if err := c.Apply(context.Background(), cs); err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("got %v, want %q", err, tc.wantSubstr)
				}
			})
		}
	})
}

func TestExportLabelsRoundTrip(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}

	t.Run("exports paginated labels deterministically and round-trips with zero diff", func(t *testing.T) {
		t.Parallel()
		page1 := make([]labelResponse, pageSize)
		for i := range page1 {
			desc := "Last"
			page1[i] = labelResponse{Name: fmt.Sprintf("z-%03d", i), Color: "D73A4A", Description: &desc}
		}
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/kurtisvg/github-iac":
				_, _ = w.Write([]byte(`{"description":"CLI","homepage":""}`))
				return
			case "/repos/kurtisvg/github-iac/actions/permissions/workflow":
				_, _ = w.Write([]byte(`{}`))
				return
			case "/repos/kurtisvg/github-iac/rulesets":
				_, _ = w.Write([]byte(`[]`))
				return
			}
			if r.URL.Query().Get("page") == "2" {
				_, _ = w.Write([]byte(`[{"name":"alpha","color":"0075ca","description":null}]`))
				return
			}
			_ = json.NewEncoder(w).Encode(page1)
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := c.Export(context.Background())
		if err != nil {
			t.Fatalf("Export failed: %v", err)
		}
		if cfg.Labels == nil || len(*cfg.Labels) != pageSize+1 {
			t.Fatalf("exported %d labels, want %d", len(*cfg.Labels), pageSize+1)
		}
		raw, err := config.Marshal(cfg)
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}
		if strings.Index(string(raw), "alpha:") > strings.Index(string(raw), "z-000:") {
			t.Fatalf("labels not sorted deterministically:\n%s", raw)
		}
		reparsed, err := config.Parse(".github/config.yaml", raw)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		cs, err := c.Plan(context.Background(), reparsed)
		if err != nil || !cs.Empty() {
			t.Fatalf("Plan(Export(live)) = (%+v, %v), want empty", cs, err)
		}
	})

	t.Run("rejects invalid live labels or API errors on export", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, labelsJSON, wantSubstr string
		}{
			{"invalid name", `[{"name":"..","color":"d73a4a"}]`, "not allowed"},
			{"duplicate names", `[{"name":"Bug","color":"d73a4a"},{"name":"bug","color":"0075ca"}]`, "duplicate live labels"},
			{"non-hex preset color", `[{"name":"bug","color":"red"}]`, "invalid hex color"},
			{"unsafe description", `[{"name":"bug","color":"d73a4a","description":"a\nb"}]`, "control"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/repos/kurtisvg/github-iac":
						_, _ = w.Write([]byte(`{"description":"ok"}`))
						return
					case "/repos/kurtisvg/github-iac/actions/permissions/workflow":
						_, _ = w.Write([]byte(`{}`))
						return
					}
					_, _ = w.Write([]byte(tc.labelsJSON))
				}))
				defer srv.Close()

				c, _ := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
				if _, err := c.Export(context.Background()); err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("got %v, want %q", err, tc.wantSubstr)
				}
			})
		}

		errSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/kurtisvg/github-iac":
				_, _ = w.Write([]byte(`{"description":"ok"}`))
				return
			case "/repos/kurtisvg/github-iac/actions/permissions/workflow":
				_, _ = w.Write([]byte(`{}`))
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer errSrv.Close()
		ec, _ := New("tok", repo, WithBaseURL(errSrv.URL), WithHTTPClient(errSrv.Client()))
		if _, err := ec.Export(context.Background()); err == nil {
			t.Fatal("expected labels API error")
		}
	})
}
