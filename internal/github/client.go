package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/kurtisvg/github-iac/internal/version"
)

const (
	defaultBaseURL = "https://api.github.com"
	apiVersion     = "2022-11-28"
	defaultTimeout = 30 * time.Second
	// Cap API response bodies at 1 MiB to bound memory use against broken
	// proxies or unexpectedly large responses.
	maxResponseBytes = 1 << 20
)

// Printable non-space ASCII bytes (0x21-0x7e) keep Authorization headers valid
// for HTTP/1.1 and HTTP/2.
var tokenPattern = regexp.MustCompile(`^[\x21-\x7e]+$`)

type clientConfig struct {
	baseURL    *url.URL
	httpClient *http.Client
}

// Option changes one optional setting of New.
type Option func(*clientConfig) error

// WithBaseURL overrides the GitHub API base URL (must be HTTPS).
// The default is "https://api.github.com".
func WithBaseURL(rawURL string) Option {
	return func(c *clientConfig) error {
		u, err := url.Parse(rawURL)
		if err != nil {
			return fmt.Errorf("invalid base URL: %w", err)
		}
		if !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
			return errors.New("base URL must be an https URL with a host")
		}
		if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return errors.New("base URL must not contain credentials, query, or fragment")
		}
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawPath = ""
		c.baseURL = u
		return nil
	}
}

// WithHTTPClient overrides the HTTP client used for API requests.
// The default uses a 30-second timeout.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *clientConfig) error {
		if hc == nil {
			return errors.New("HTTP client must not be nil")
		}
		c.httpClient = hc
		return nil
	}
}

// Client talks to the GitHub REST API for a single validated repository.
type Client struct {
	token      string
	repo       Repo
	baseURL    *url.URL
	httpClient *http.Client
	userAgent  string
}

// New validates token and repo and returns a hardened GitHub REST client.
func New(token string, repo Repo, opts ...Option) (*Client, error) {
	if !tokenPattern.MatchString(token) {
		return nil, errors.New("github token is invalid")
	}
	validated, err := ParseRepo(repo.String())
	if err != nil {
		return nil, err
	}

	defaultURL, _ := url.Parse(defaultBaseURL)
	cfg := clientConfig{
		baseURL:    defaultURL,
		httpClient: &http.Client{Timeout: defaultTimeout},
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&cfg); err != nil {
			return nil, err
		}
	}

	// Clone the caller's HTTP client so we never mutate shared state.
	hc := *cfg.httpClient
	if hc.Timeout <= 0 {
		hc.Timeout = defaultTimeout
	}
	// Stop redirects without letting net/http wrap the raw Location header in *url.Error.
	hc.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}

	return &Client{
		token:      token,
		repo:       validated,
		baseURL:    cfg.baseURL,
		httpClient: &hc,
		userAgent:  "gh-iac/" + version.Version,
	}, nil
}

func (c *Client) makeRequest(ctx context.Context, path string, dst any) error {
	target := c.baseURL.JoinPath(path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return fmt.Errorf("build request for %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("github GET %s: %w", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Errorf(
			"github GET %s redirected (%d); repository may have been renamed or transferred",
			path, resp.StatusCode,
		)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("github GET %s: read response: %w", path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return formatAPIError(http.MethodGet, path, resp.StatusCode, body)
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("github GET %s: response exceeded %d bytes", path, maxResponseBytes)
	}
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		return fmt.Errorf("github GET %s: unexpected null JSON response", path)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("github GET %s: decode response: %w", path, err)
	}
	return nil
}

func formatAPIError(method, path string, status int, body []byte) error {
	var apiErr struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &apiErr) == nil && apiErr.Message != "" {
		return fmt.Errorf(
			"github %s %s failed (%d %s): %q",
			method, path, status, http.StatusText(status), apiErr.Message,
		)
	}
	return fmt.Errorf("github %s %s failed (%d %s)", method, path, status, http.StatusText(status))
}
