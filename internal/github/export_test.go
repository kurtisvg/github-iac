package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurtisvg/github-iac/internal/config"
)

func TestClientExport(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}

	tests := []struct {
		name         string
		liveJSON     string
		wantDesc     string
		wantHomepage string
	}{
		{
			name:         "exports description, homepage, topics, and features",
			liveJSON:     `{"description":"Decentralized CLI","homepage":"https://example.com","topics":["cli","go"],"has_issues":true,"has_wiki":false,"has_projects":true}`,
			wantDesc:     "Decentralized CLI",
			wantHomepage: "https://example.com",
		},
		{
			name:         "exports empty fields when live is null",
			liveJSON:     `{"description":null,"homepage":null,"topics":[]}`,
			wantDesc:     "",
			wantHomepage: "",
		},
		{
			name:         "exports empty fields when live is empty",
			liveJSON:     `{"description":"","homepage":""}`,
			wantDesc:     "",
			wantHomepage: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac":
					_, _ = w.Write([]byte(tc.liveJSON))
				case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/actions/permissions/workflow":
					_, _ = w.Write([]byte(`{"default_workflow_permissions":"read","can_approve_pull_request_reviews":false}`))
				case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/labels":
					_, _ = w.Write([]byte(`[]`))
				case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac/rulesets":
					_, _ = w.Write([]byte(`[]`))
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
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
			if cfg.Version != 1 || cfg.Repository == nil ||
				cfg.Repository.Description == nil || string(*cfg.Repository.Description) != tc.wantDesc ||
				cfg.Repository.Homepage == nil || string(*cfg.Repository.Homepage) != tc.wantHomepage {
				t.Fatalf("Export = %+v, want desc=%q homepage=%q", cfg, tc.wantDesc, tc.wantHomepage)
			}
			if tc.name == "exports description, homepage, topics, and features" {
				f := cfg.Repository.Features
				if f == nil || f.Issues == nil || !*f.Issues || f.Wiki == nil || *f.Wiki || f.Projects == nil || !*f.Projects {
					t.Fatalf("exported features = %+v, want issues=true wiki=false projects=true", f)
				}
				if cfg.Repository.Topics == nil || len(*cfg.Repository.Topics) != 2 || (*cfg.Repository.Topics)[0] != "cli" {
					t.Fatalf("exported topics = %+v, want [cli go]", cfg.Repository.Topics)
				}
			}

			// Round-trip invariant: Marshal -> Parse -> Plan must produce zero changes.
			raw, err := config.Marshal(cfg)
			if err != nil {
				t.Fatalf("Marshal failed: %v", err)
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
	}

	t.Run("rejects unsafe live description", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"description":"line1\nline2"}`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Export(context.Background())
		if err == nil || !strings.Contains(err.Error(), "export kurtisvg/github-iac: repository.description:") {
			t.Fatalf("got %v, want export validation error", err)
		}
	})

	t.Run("rejects unsafe live homepage", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"description":"ok","homepage":"javascript:alert(1)"}`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Export(context.Background())
		if err == nil || !strings.Contains(err.Error(), "repository.homepage") {
			t.Fatalf("got %v, want homepage validation error", err)
		}
	})

	t.Run("rejects invalid live topic", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"description":"ok","topics":["bad_topic"]}`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Export(context.Background())
		if err == nil || !strings.Contains(err.Error(), "repository.topics") {
			t.Fatalf("got %v, want topics validation error", err)
		}
	})

	t.Run("propagates API error", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Export(context.Background()); err == nil || !strings.Contains(err.Error(), "Not Found") {
			t.Fatalf("got %v, want Not Found error", err)
		}
	})
}
