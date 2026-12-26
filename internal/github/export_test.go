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
		name     string
		liveJSON string
		wantDesc *string
	}{
		{
			name:     "exports non-empty description",
			liveJSON: `{"description":"Decentralized CLI"}`,
			wantDesc: ptr("Decentralized CLI"),
		},
		{
			name:     "omits repository when description is null",
			liveJSON: `{"description":null}`,
			wantDesc: nil,
		},
		{
			name:     "omits repository when description is empty",
			liveJSON: `{"description":""}`,
			wantDesc: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/repos/kurtisvg/github-iac" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				_, _ = w.Write([]byte(tc.liveJSON))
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
			if cfg.Version != 1 {
				t.Fatalf("Version = %d, want 1", cfg.Version)
			}
			if tc.wantDesc == nil {
				if cfg.Repository != nil {
					t.Fatalf("Repository = %+v, want nil", cfg.Repository)
				}
			} else if cfg.Repository == nil || cfg.Repository.Description == nil ||
				string(*cfg.Repository.Description) != *tc.wantDesc {
				t.Fatalf("Repository = %+v, want description %q", cfg.Repository, *tc.wantDesc)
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

func ptr(s string) *string { return &s }
