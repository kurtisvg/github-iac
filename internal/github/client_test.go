package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewClientValidation(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}

	t.Run("defaults and nil option ignored", func(t *testing.T) {
		t.Parallel()
		c, err := New("ghp_testtoken", repo, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if c.baseURL.String() != defaultBaseURL || c.httpClient.Timeout != defaultTimeout {
			t.Fatalf("unexpected defaults: url=%s timeout=%v", c.baseURL, c.httpClient.Timeout)
		}
	})

	tests := []struct {
		name  string
		token string
		repo  Repo
		opts  []Option
	}{
		{"empty token", "", repo, nil},
		{"token with newline", "abc\ndef", repo, nil},
		{"token with space", "abc def", repo, nil},
		{"token with non-ascii", "abc\u200fdef", repo, nil},
		{"token with invalid utf8", "abc\xff", repo, nil},
		{"invalid repo", "tok", Repo{Owner: "../evil", Name: "repo"}, nil},
		{"http base URL", "tok", repo, []Option{WithBaseURL("http://api.github.com")}},
		{"empty hostname with port", "tok", repo, []Option{WithBaseURL("https://:443")}},
		{"invalid base URL", "tok", repo, []Option{WithBaseURL("https://[::1")}},
		{"base URL with query", "tok", repo, []Option{WithBaseURL("https://api.github.com?x=1")}},
		{"base URL trailing question", "tok", repo, []Option{WithBaseURL("https://api.github.com?")}},
		{"base URL with creds", "tok", repo, []Option{WithBaseURL("https://u:p@api.github.com")}},
		{"nil http client", "tok", repo, []Option{WithHTTPClient(nil)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := New(tc.token, tc.repo, tc.opts...); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestClientMakeRequest(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}

	t.Run("sends required headers and decodes JSON", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/repos/kurtisvg/github-iac" {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer secret-tok" {
				t.Errorf("Authorization = %q", got)
			}
			if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
				t.Errorf("Accept = %q", got)
			}
			if got := r.Header.Get("X-GitHub-Api-Version"); got != apiVersion {
				t.Errorf("X-GitHub-Api-Version = %q", got)
			}
			if !strings.HasPrefix(r.Header.Get("User-Agent"), "gh-iac/") {
				t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
			}
			_, _ = w.Write([]byte(`{"description":"ok"}`))
		}))
		defer srv.Close()

		c, err := New("secret-tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Description string `json:"description"`
		}
		if err := c.makeRequest(context.Background(), http.MethodGet, "/repos/"+repo.String(), nil, &out); err != nil || out.Description != "ok" {
			t.Fatalf("makeRequest = (%+v, %v), want ok", out, err)
		}
	})

	t.Run("refuses redirects without leaking Location or token", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "https://user:pass@api.github.com/repos/other/repo?secret=1")
			w.WriteHeader(http.StatusMovedPermanently)
		}))
		defer srv.Close()

		c, err := New("super-secret-token", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		err = c.makeRequest(context.Background(), http.MethodGet, "/repos/"+repo.String(), nil, &out)
		if err == nil || !strings.Contains(err.Error(), "redirected (301)") {
			t.Fatalf("got %v, want 301 redirect error", err)
		}
		for _, leaked := range []string{"super-secret-token", "user:pass", "secret=1"} {
			if strings.Contains(err.Error(), leaked) {
				t.Fatalf("error leaked %q: %v", leaked, err)
			}
		}
	})

	t.Run("enforces response size, null rejection, JSON decode, and error sanitization", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/big":
				_, _ = w.Write([]byte(strings.Repeat("a", maxResponseBytes+10)))
			case "/big-err":
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(strings.Repeat("x", maxResponseBytes+10)))
			case "/null":
				_, _ = w.Write([]byte(" null "))
			case "/badjson":
				_, _ = w.Write([]byte("{bad"))
			case "/forbidden":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("{\"message\":\"bad \\u001b[31m\\u200f\"}"))
			}
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := c.makeRequest(context.Background(), http.MethodGet, "/big", nil, &out); err == nil || !strings.Contains(err.Error(), "exceeded") {
			t.Fatalf("/big got %v", err)
		}
		if err := c.makeRequest(context.Background(), http.MethodGet, "/big-err", nil, &out); err == nil || !strings.Contains(err.Error(), "502 Bad Gateway") {
			t.Fatalf("/big-err got %v", err)
		}
		if err := c.makeRequest(context.Background(), http.MethodGet, "/null", nil, &out); err == nil || !strings.Contains(err.Error(), "unexpected null") {
			t.Fatalf("/null got %v", err)
		}
		if err := c.makeRequest(context.Background(), http.MethodGet, "/badjson", nil, &out); err == nil || !strings.Contains(err.Error(), "decode response") {
			t.Fatalf("/badjson got %v", err)
		}
		err = c.makeRequest(context.Background(), http.MethodGet, "/forbidden", nil, &out)
		if err == nil || !strings.Contains(err.Error(), "403 Forbidden") ||
			!strings.Contains(err.Error(), `"bad \x1b[31m\u200f"`) {
			t.Fatalf("/forbidden got %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := c.makeRequest(ctx, http.MethodGet, "/forbidden", nil, &out); err == nil {
			t.Fatal("expected error for cancelled context")
		}
		if err := c.makeRequest(context.Background(), http.MethodPatch, "/badbody", make(chan int), nil); err == nil {
			t.Fatal("expected encode error for unmarshalable body")
		}
	})
}
