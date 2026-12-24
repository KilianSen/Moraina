package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestLatest(t *testing.T) {
	var gotUA, gotINM string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA, gotINM = r.Header.Get("User-Agent"), r.Header.Get("If-None-Match")
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			if gotINM == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte(`{"tag_name":"v2026.12.3","html_url":"https://github.com/o/r/releases/tag/v2026.12.3",
				"published_at":"2026-12-20T10:00:00Z","assets":[{"name":"SHA256SUMS","size":10,"browser_download_url":"x"}]}`))
		case "/repos/o/none/releases/latest":
			http.NotFound(w, r)
		case "/repos/o/limited/releases/latest":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
		case "/repos/o/secondary/releases/latest":
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/repos/o/denied/releases/latest":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL, Repo: "o/r", UserAgent: "Moraina/2026.12.0", HTTP: srv.Client()}
	ctx := context.Background()

	rel, etag, err := c.Latest(ctx, "")
	if err != nil || etag != `"v1"` || rel.TagName != "v2026.12.3" || len(rel.Assets) != 1 {
		t.Fatalf("Latest = %+v, %q, %v", rel, etag, err)
	}
	if gotUA != "Moraina/2026.12.0" || gotINM != "" {
		t.Errorf("headers: UA %q, If-None-Match %q", gotUA, gotINM)
	}
	if v, _ := rel.Version(); v != (Version{2026, 12, 3}) || rel.PublishedAt.Year() != 2026 {
		t.Errorf("release read as %v, %v", v, rel.PublishedAt)
	}

	if _, etag, err := c.Latest(ctx, `"v1"`); !errors.Is(err, ErrNotModified) || etag != `"v1"` {
		t.Errorf("with the ETag: %q, %v", etag, err)
	}

	c.Repo = "o/none"
	if _, _, err := c.Latest(ctx, ""); !errors.Is(err, ErrNoRelease) {
		t.Errorf("no release: %v", err)
	}

	c.Repo = "o/limited"
	var rl *RateLimitError
	if _, _, err := c.Latest(ctx, ""); !errors.As(err, &rl) || rl.Reset.Year() != 2030 {
		t.Errorf("rate limited: %v", err)
	}
	c.Repo = "o/secondary"
	if _, _, err := c.Latest(ctx, ""); !errors.As(err, &rl) || time.Until(rl.Reset) < time.Minute {
		t.Errorf("secondary limit: %v", err)
	}
	c.Repo = "o/denied"
	if _, _, err := c.Latest(ctx, ""); err == nil || errors.As(err, &rl) {
		t.Errorf("plain 403: %v", err)
	}
	c.Repo = "o/broken"
	if _, _, err := c.Latest(ctx, ""); err == nil {
		t.Error("500 accepted")
	}
}

func TestAPIBase(t *testing.T) {
	for url, want := range map[string]string{
		"":                       DefaultAPI,
		"http://127.0.0.1:8080/": "http://127.0.0.1:8080",
		"http://localhost:1234":  "http://localhost:1234",
		"http://[::1]:9":         "http://[::1]:9",
		"https://evil.example":   DefaultAPI,
		"http://10.0.0.1":        DefaultAPI,
		"file:///etc":            DefaultAPI,
	} {
		t.Setenv(EnvURL, url)
		if got := APIBase(); got != want {
			t.Errorf("APIBase with %q = %q, want %q", url, got, want)
		}
	}
}
