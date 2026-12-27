package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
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
	pageSize         = 100
	// Cap paginated responses at 50 pages (5,000 items at per_page=100).
	maxPages = 50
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

// makeRequest sends one authenticated GitHub REST request with standard
// headers, path-traversal protection, redirect refusal, and a 1 MiB response cap.
func (c *Client) makeRequest(ctx context.Context, method, path string, query url.Values, reqBody any) ([]byte, error) {
	var bodyReader io.Reader
	if reqBody != nil {
		payload, err := json.Marshal(reqBody)
		if err != nil {
			return nil, fmt.Errorf("encode %s %s request: %w", method, path, err)
		}
		bodyReader = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL.String()+path, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build %s %s request: %w", method, path, err)
	}
	// Prevent "." or ".." path segments from resolving out of the target endpoint.
	if hasDotSegment(req.URL.Path) {
		return nil, fmt.Errorf("github %s %q: request path contains disallowed segments", method, path)
	}
	req.URL.RawQuery = query.Encode()

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", c.userAgent)
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, fmt.Errorf(
			"github %s %s redirected (%d); repository may have been renamed or transferred",
			method, path, resp.StatusCode,
		)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("github %s %s: read response: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, formatAPIError(method, path, resp.StatusCode, resp.Header, body)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("github %s %s: response exceeded %d bytes", method, path, maxResponseBytes)
	}
	return body, nil
}

// requestJSON sends a request and decodes its non-null JSON response into T.
func requestJSON[T any](ctx context.Context, c *Client, method, path string, query url.Values, reqBody any) (T, error) {
	var zero T
	body, err := c.makeRequest(ctx, method, path, query, reqBody)
	if err != nil {
		return zero, err
	}
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		return zero, fmt.Errorf("github %s %s: unexpected null JSON response", method, path)
	}
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		return zero, fmt.Errorf("github %s %s: decode response: %w", method, path, err)
	}
	return out, nil
}

// getPaginated fetches all pages of a GitHub list endpoint using page=1..maxPages
// with per_page=100, stopping once a page returns fewer than 100 items.
func getPaginated[T any](ctx context.Context, c *Client, path string, query url.Values) ([]T, error) {
	var all []T
	for page := 1; page <= maxPages; page++ {
		q := make(url.Values, len(query)+2)
		maps.Copy(q, query)
		q.Set("per_page", strconv.Itoa(pageSize))
		q.Set("page", strconv.Itoa(page))

		items, err := requestJSON[[]T](ctx, c, http.MethodGet, path, q, nil)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if len(items) < pageSize {
			return all, nil
		}
	}
	return nil, fmt.Errorf("github GET %s: pagination exceeded %d pages", path, maxPages)
}

func hasDotSegment(p string) bool {
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

type apiError struct {
	status      int
	rateLimited bool
	message     string
}

func (e *apiError) Error() string { return e.message }

func formatAPIError(method, path string, status int, headers http.Header, body []byte) error {
	var parsed struct {
		Message string `json:"message"`
	}
	msg := fmt.Sprintf("github %s %s failed (%d %s)", method, path, status, http.StatusText(status))
	if json.Unmarshal(body, &parsed) == nil && parsed.Message != "" {
		msg = fmt.Sprintf("%s: %q", msg, parsed.Message)
	}
	return &apiError{
		status:      status,
		rateLimited: isRateLimited(status, headers, parsed.Message),
		message:     msg,
	}
}

func isRateLimited(status int, headers http.Header, message string) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	if status != http.StatusForbidden {
		return false
	}
	if headers.Get("X-RateLimit-Remaining") == "0" || headers.Get("Retry-After") != "" {
		return true
	}
	lower := strings.ToLower(message)
	return strings.Contains(lower, "rate limit") || strings.Contains(lower, "abuse")
}
