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
		if err := c.Apply(context.Background(), cs); err == nil || !strings.Contains(err.Error(), "still differ") {
			t.Fatalf("got %v, want mismatch error", err)
		}
	})

	t.Run("applies homepage update/clear and verifies redacted mismatch", func(t *testing.T) {
		t.Parallel()
		var gotBody map[string]any
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"description":"old","homepage":"https://old.example"}`))
				return
			}
			raw, _ := io.ReadAll(r.Body)
			gotBody = nil
			_ = json.Unmarshal(raw, &gotBody)
			if gotBody["homepage"] == "https://bad.example" {
				_, _ = w.Write([]byte(`{"homepage":"https://u:pw@other.example"}`))
				return
			}
			_, _ = w.Write(raw)
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		desc := config.Description("new")
		hp := config.Homepage("https://example.com")
		cs, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Description: &desc, Homepage: &hp},
		})
		if err != nil || c.Apply(context.Background(), cs) != nil {
			t.Fatalf("combined Apply failed: %v", err)
		}
		if len(gotBody) != 2 || gotBody["description"] != "new" || gotBody["homepage"] != "https://example.com" {
			t.Fatalf("PATCH body = %v", gotBody)
		}

		clearHP := config.Homepage("")
		clearCS, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Homepage: &clearHP},
		})
		if err != nil || c.Apply(context.Background(), clearCS) != nil || len(gotBody) != 1 || gotBody["homepage"] != "" {
			t.Fatalf("clear homepage err=%v body=%v", err, gotBody)
		}

		badHP := config.Homepage("https://bad.example")
		hpCS, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Homepage: &badHP},
		})
		if err != nil {
			t.Fatal(err)
		}
		err = c.Apply(context.Background(), hpCS)
		if err == nil || !strings.Contains(err.Error(), "https://redacted@other.example") || strings.Contains(err.Error(), "u:pw") {
			t.Fatalf("got %v, want redacted homepage mismatch", err)
		}
	})

	t.Run("applies feature toggles and verifies mismatch or omission", func(t *testing.T) {
		t.Parallel()
		var gotBody map[string]any
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"has_issues":true,"has_wiki":true,"has_projects":true}`))
				return
			}
			raw, _ := io.ReadAll(r.Body)
			gotBody = nil
			_ = json.Unmarshal(raw, &gotBody)
			if gotBody["has_projects"] == false {
				_, _ = w.Write([]byte(`{"has_projects":true}`))
				return
			}
			if gotBody["has_issues"] == false {
				_, _ = w.Write([]byte(`{}`))
				return
			}
			_, _ = w.Write(raw)
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		wiki := config.Bool(false)
		cs, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Features: &config.FeaturesConfig{Wiki: &wiki}},
		})
		if err != nil || c.Apply(context.Background(), cs) != nil || len(gotBody) != 1 || gotBody["has_wiki"] != false {
			t.Fatalf("apply wiki err=%v body=%v", err, gotBody)
		}

		proj := config.Bool(false)
		badCS, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Features: &config.FeaturesConfig{Projects: &proj}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(context.Background(), badCS); err == nil || !strings.Contains(err.Error(), "features.projects: true -> false") {
			t.Fatalf("got %v, want features.projects mismatch", err)
		}

		issues := config.Bool(false)
		omitCS, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Features: &config.FeaturesConfig{Issues: &issues}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(context.Background(), omitCS); err == nil || !strings.Contains(err.Error(), "omitted has_issues") {
			t.Fatalf("got %v, want omitted has_issues", err)
		}
	})

	t.Run("applies homepage and topics separately, clears topics, and fails closed", func(t *testing.T) {
		t.Parallel()
		var gotPatch map[string]any
		var gotPutRaw string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/kurtisvg/github-iac":
				_, _ = w.Write([]byte(`{"homepage":"","topics":["go"]}`))
			case r.Method == http.MethodPatch && r.URL.Path == "/repos/kurtisvg/github-iac":
				raw, _ := io.ReadAll(r.Body)
				gotPatch = nil
				_ = json.Unmarshal(raw, &gotPatch)
				_, _ = w.Write([]byte(`{"homepage":"https://example.com"}`))
			case r.Method == http.MethodPut && r.URL.Path == "/repos/kurtisvg/github-iac/topics":
				raw, _ := io.ReadAll(r.Body)
				gotPutRaw = string(raw)
				switch gotPutRaw {
				case `{"names":["bad"]}`:
					_, _ = w.Write([]byte(`{"names":["other"]}`))
				case `{"names":["omit"]}`:
					_, _ = w.Write([]byte(`{}`))
				case `{"names":["fail"]}`:
					w.WriteHeader(http.StatusForbidden)
				default:
					_, _ = w.Write(raw)
				}
			default:
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		hp := config.Homepage("https://example.com")
		topics := config.Topics{"iac", "go"}
		cs, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Homepage: &hp, Topics: &topics},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(context.Background(), cs); err != nil {
			t.Fatalf("combined Apply failed: %v", err)
		}
		if len(gotPatch) != 1 || gotPatch["homepage"] != "https://example.com" || gotPutRaw != `{"names":["go","iac"]}` {
			t.Fatalf("patch=%v put=%s", gotPatch, gotPutRaw)
		}

		clearTopics := config.Topics{}
		clearCS, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Topics: &clearTopics},
		})
		if err != nil || c.Apply(context.Background(), clearCS) != nil || gotPutRaw != `{"names":[]}` {
			t.Fatalf("clear topics err=%v put=%s", err, gotPutRaw)
		}

		for _, tc := range []struct {
			topic      config.Topic
			wantSubstr string
		}{
			{"bad", "do not match desired"},
			{"omit", "omitted names"},
			{"fail", "403 Forbidden"},
		} {
			ts := config.Topics{tc.topic}
			fcs, err := c.Plan(context.Background(), config.Config{
				Version:    1,
				Repository: &config.RepositoryConfig{Topics: &ts},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Apply(context.Background(), fcs); err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("topic=%s got %v, want %q", tc.topic, err, tc.wantSubstr)
			}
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
