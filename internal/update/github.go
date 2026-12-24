package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultAPI is GitHub's REST API.
const DefaultAPI = "https://api.github.com"

// EnvURL names an environment variable that replaces DefaultAPI, for tests
// against a local fake release server. Only loopback addresses are
// honoured (see APIBase): it can never send Moraina to another server.
const EnvURL = "MORAINA_UPDATE_URL"

// APIBase returns the API to ask: $MORAINA_UPDATE_URL if it is an http(s)
// URL on a loopback address, else DefaultAPI.
func APIBase() string {
	if s := os.Getenv(EnvURL); s != "" && isLoopbackURL(s) {
		return strings.TrimRight(s, "/")
	}
	return DefaultAPI
}

// isLoopbackURL reports whether s is an http(s) URL of localhost or a
// loopback IP.
func isLoopbackURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Release is what Moraina reads of a GitHub release.
type Release struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []Asset   `json:"assets"`
}

// Asset is a file attached to a release.
type Asset struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"browser_download_url"`
}

// Version returns the release's version, from its tag.
func (r *Release) Version() (Version, error) { return ParseVersion(r.TagName) }

// Asset returns the release's file called name.
func (r *Release) Asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// Errors of the client.
var (
	// ErrNotModified: the latest release did not change since the ETag.
	ErrNotModified = errors.New("not modified")
	// ErrNoRelease: no published release can be seen without signing in:
	// the repository has none yet, or it is private (GitHub answers 404,
	// or 401, for both).
	ErrNoRelease = errors.New("no published release can be seen")
)

// RateLimitError is returned when GitHub refuses more requests for now.
type RateLimitError struct {
	// Reset is when requests are allowed again.
	Reset time.Time
}

func (e *RateLimitError) Error() string {
	return "GitHub's limit on update checks was reached; try again after " + e.Reset.Local().Format("15:04")
}

// Client asks GitHub for releases, without authentication.
type Client struct {
	// Base is the API (DefaultAPI); Repo is "owner/name".
	Base, Repo string
	// UserAgent is sent with every request ("Moraina/2026.12.0"): GitHub
	// requires one. Nothing else about the user is sent.
	UserAgent string
	HTTP      *http.Client
}

// requestTimeout bounds an API request.
const requestTimeout = 30 * time.Second

// maxReleaseJSON caps the response read.
const maxReleaseJSON = 4 << 20

// Latest returns the latest published release (GitHub's "latest" is
// never a draft nor a pre-release). With the ETag of an earlier answer it
// returns ErrNotModified if nothing changed; such a request does not count
// against the rate limit. It also returns the answer's ETag.
func (c *Client) Latest(ctx context.Context, etag string) (*Release, string, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	u := strings.TrimRight(c.Base, "/") + "/repos/" + c.Repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", c.UserAgent)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotModified:
		return nil, etag, ErrNotModified
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized:
		return nil, "", ErrNoRelease
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		if rl := rateLimit(resp.Header, time.Now()); rl != nil {
			return nil, "", rl
		}
		return nil, "", fmt.Errorf("GitHub answered %s", resp.Status)
	case resp.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var r Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseJSON)).Decode(&r); err != nil {
		return nil, "", fmt.Errorf("reading the release: %w", err)
	}
	return &r, resp.Header.Get("ETag"), nil
}

// rateLimit reads a refusal for too many requests: the primary limit
// (X-RateLimit-Remaining 0, X-RateLimit-Reset) or a secondary one
// (Retry-After). nil if the answer is not about the rate limit.
func rateLimit(h http.Header, now time.Time) *RateLimitError {
	if s := h.Get("Retry-After"); s != "" {
		if secs, err := strconv.Atoi(s); err == nil && secs >= 0 {
			return &RateLimitError{Reset: now.Add(time.Duration(secs) * time.Second)}
		}
	}
	if h.Get("X-RateLimit-Remaining") == "0" {
		reset := now.Add(time.Hour)
		if secs, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			reset = time.Unix(secs, 0)
		}
		return &RateLimitError{Reset: reset}
	}
	return nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}
