package github

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurtisvg/github-iac/internal/config"
)

func TestClientApply(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}

	t.Run("skips PATCH when changeset is empty", func(t *testing.T) {
		t.Parallel()
		var called atomic.Bool
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			called.Store(true)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(context.Background(), ChangeSet{Repo: repo}); err != nil || called.Load() {
			t.Fatalf("Apply(empty) = (%v, called=%v), want nil without API call", err, called.Load())
		}
	})

	t.Run("rejects mismatched or inconsistent changesets", func(t *testing.T) {
		t.Parallel()
		c, err := New("tok", repo)
		if err != nil {
			t.Fatal(err)
		}
		other := Repo{Owner: "other", Name: "repo"}
		if err := c.Apply(context.Background(), ChangeSet{Repo: other}); err == nil || !strings.Contains(err.Error(), "other/repo") {
			t.Fatalf("empty mismatch got %v", err)
		}
		forged := ChangeSet{Repo: repo, Changes: []Change{{Resource: "repository", Name: "description", Kind: ChangeUpdate}}}
		if err := c.Apply(context.Background(), forged); err == nil || !strings.Contains(err.Error(), "inconsistent") {
			t.Fatalf("forged got %v", err)
		}
	})

	for _, tc := range []struct {
		name         string
		desired      string
		responseJSON string
	}{
		{"update description", "new description", `{"description":"new description"}`},
		{"clear description", "", `{"description":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotBody map[string]any
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodGet:
					_, _ = w.Write([]byte(`{"description":"old"}`))
				case http.MethodPatch:
					if r.URL.Path != "/repos/kurtisvg/github-iac" {
						t.Errorf("unexpected PATCH path: %s", r.URL.Path)
					}
					if ct := r.Header.Get("Content-Type"); ct != "application/json" {
						t.Errorf("Content-Type = %q, want application/json", ct)
					}
					raw, err := io.ReadAll(r.Body)
					if err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(raw, &gotBody); err != nil {
						t.Fatalf("invalid JSON body %q: %v", raw, err)
					}
					_, _ = w.Write([]byte(tc.responseJSON))
				default:
					t.Errorf("unexpected method: %s", r.Method)
				}
			}))
			defer srv.Close()

			c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
			if err != nil {
				t.Fatal(err)
			}
			desc := config.Description(tc.desired)
			cs, err := c.Plan(context.Background(), config.Config{
				Version:    1,
				Repository: &config.RepositoryConfig{Description: &desc},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Apply(context.Background(), cs); err != nil {
				t.Fatalf("Apply failed: %v", err)
			}
			if len(gotBody) != 1 || gotBody["description"] != tc.desired {
				t.Fatalf("PATCH body = %v, want only description=%q", gotBody, tc.desired)
			}
		})
	}

	t.Run("fails when PATCH response does not match desired description", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"description":"old"}`))
				return
			}
			_, _ = w.Write([]byte(`{"description":"different"}`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		desc := config.Description("new")
		cs, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Description: &desc},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(context.Background(), cs); err == nil || !strings.Contains(err.Error(), "does not match desired") {
			t.Fatalf("got %v, want mismatch error", err)
		}
	})

	t.Run("refuses redirects on PATCH without following", func(t *testing.T) {
		t.Parallel()
		var movedHit atomic.Bool
		var srvURL string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/moved/repo" {
				movedHit.Store(true)
				w.WriteHeader(http.StatusOK)
				return
			}
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"description":"old"}`))
				return
			}
			w.Header().Set("Location", srvURL+"/repos/moved/repo")
			w.WriteHeader(http.StatusTemporaryRedirect)
		}))
		defer srv.Close()
		srvURL = srv.URL

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		desc := config.Description("new")
		cs, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Description: &desc},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(context.Background(), cs); err == nil || !strings.Contains(err.Error(), "PATCH") || !strings.Contains(err.Error(), "307") {
			t.Fatalf("got %v, want PATCH 307 redirect error", err)
		}
		if movedHit.Load() {
			t.Fatal("redirect target was contacted")
		}
	})
}
