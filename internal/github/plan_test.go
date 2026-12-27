package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurtisvg/github-iac/internal/config"
)

func TestClientPlan(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}

	t.Run("skips API when repository description is omitted", func(t *testing.T) {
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
		cs, err := c.Plan(context.Background(), config.Config{Version: 1})
		if err != nil || !cs.Empty() || called.Load() {
			t.Fatalf("got (%+v, %v, called=%v), want empty without API call", cs, err, called.Load())
		}
	})

	tests := []struct {
		name     string
		liveJSON string
		desired  string
		wantDiff string
	}{
		{
			name:     "update description",
			liveJSON: `{"description":"old"}`,
			desired:  "new",
			wantDiff: `~ repository.description: "old" -> "new"`,
		},
		{
			name:     "clear description",
			liveJSON: `{"description":"old"}`,
			desired:  "",
			wantDiff: `~ repository.description: "old" -> ""`,
		},
		{
			name:     "escapes unsafe live description",
			liveJSON: "{\"description\":\"bad \\u001b[31m\\u200f\"}",
			desired:  "clean",
			wantDiff: `~ repository.description: "bad \x1b[31m\u200f" -> "clean"`,
		},
		{
			name:     "null live matches empty desired",
			liveJSON: `{"description":null}`,
			desired:  "",
			wantDiff: "",
		},
		{
			name:     "matching description is no-op",
			liveJSON: `{"description":"same"}`,
			desired:  "same",
			wantDiff: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.liveJSON))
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
				t.Fatalf("Plan failed: %v", err)
			}
			if tc.wantDiff == "" {
				if !cs.Empty() {
					t.Fatalf("expected no changes, got %v", cs.Changes)
				}
				return
			}
			if len(cs.Changes) != 1 || cs.Changes[0].String() != tc.wantDiff {
				t.Fatalf("changes = %v, want [%q]", cs.Changes, tc.wantDiff)
			}
		})
	}

	failCases := []struct {
		name, body, wantSubstr string
	}{
		{"top-level null", `null`, "unexpected null"},
		{"non-string description", `{"description":123}`, "decode response"},
		{"invalid JSON", `{bad`, "decode response"},
	}
	for _, tc := range failCases {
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
			desc := config.Description("")
			_, err = c.Plan(context.Background(), config.Config{
				Version:    1,
				Repository: &config.RepositoryConfig{Description: &desc},
			})
			if err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("got %v, want substring %q", err, tc.wantSubstr)
			}
		})
	}

	t.Run("plans homepage and redacts URL credentials", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"homepage":"https://user:secret@example.com"}`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		hp := config.Homepage("https://example.com")
		cs, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Homepage: &hp},
		})
		if err != nil {
			t.Fatalf("Plan failed: %v", err)
		}
		if len(cs.Changes) != 1 ||
			cs.Changes[0].String() != `~ repository.homepage: "https://redacted@example.com" -> "https://example.com"` {
			t.Fatalf("changes = %v", cs.Changes)
		}
		if strings.Contains(cs.Changes[0].String(), "secret") {
			t.Fatalf("diff leaked homepage credentials: %s", cs.Changes[0])
		}

		for _, opaque := range []string{"https://[::1", "https:user:secret@example.com", "user:secret@example.com", "token@example.com"} {
			if got := redactURL(opaque); got != "<invalid-url>" {
				t.Errorf("redactURL(%q) = %q, want <invalid-url>", opaque, got)
			}
		}
		if redactURL("") != "" || redactURL("https://example.com") != "https://example.com" {
			t.Fatalf("unexpected redactURL output")
		}
	})

	t.Run("plans feature toggles and fails closed when omitted", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"has_issues":true,"has_wiki":true}`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		issues := config.Bool(true)
		wiki := config.Bool(false)
		cs, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Features: &config.FeaturesConfig{Issues: &issues, Wiki: &wiki}},
		})
		if err != nil || len(cs.Changes) != 1 || cs.Changes[0].String() != `~ repository.features.wiki: true -> false` {
			t.Fatalf("changes = (%v, %v)", cs.Changes, err)
		}

		proj := config.Bool(false)
		_, err = c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Features: &config.FeaturesConfig{Projects: &proj}},
		})
		if err == nil || !strings.Contains(err.Error(), "omitted has_projects") {
			t.Fatalf("got %v, want missing has_projects error", err)
		}
	})

	t.Run("plans topics as normalized sets and fails closed when omitted", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"topics":["cli","go"]}`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		same := config.Topics{"go", "cli"}
		cs, err := c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Topics: &same},
		})
		if err != nil || !cs.Empty() {
			t.Fatalf("same set got (%+v, %v), want empty", cs, err)
		}

		updated := config.Topics{"iac", "go"}
		cs, err = c.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Topics: &updated},
		})
		if err != nil || len(cs.Changes) != 1 ||
			cs.Changes[0].String() != `~ repository.topics: ["cli" "go"] -> ["go" "iac"]` {
			t.Fatalf("updated topics got (%+v, %v)", cs.Changes, err)
		}

		missingSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		defer missingSrv.Close()
		mc, err := New("tok", repo, WithBaseURL(missingSrv.URL), WithHTTPClient(missingSrv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mc.Plan(context.Background(), config.Config{
			Version:    1,
			Repository: &config.RepositoryConfig{Topics: &same},
		}); err == nil || !strings.Contains(err.Error(), "omitted topics") {
			t.Fatalf("missing topics got %v", err)
		}
	})

	t.Run("change kind zero value and string", func(t *testing.T) {
		t.Parallel()
		var zero ChangeKind
		if ChangeUpdate.String() != "update" || zero.Symbol() != "?" {
			t.Fatalf("unexpected ChangeKind behavior")
		}
	})
}
