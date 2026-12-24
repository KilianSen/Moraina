package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MaxDownload caps the size of a downloaded update.
const MaxDownload = 512 << 20

// downloadTimeout bounds one download.
const downloadTimeout = 30 * time.Minute

// ErrTooLarge refuses a download over MaxDownload or over its stated size.
var ErrTooLarge = errors.New("the update is larger than expected")

// fetch downloads url to the file dest, through a temporary file beside
// it: at most limit bytes, exactly size if size > 0. progress, if not nil,
// is called with the bytes read so far.
func fetch(ctx context.Context, c *http.Client, userAgent, url, dest string, size, limit int64,
	progress func(int64),
) error {
	if size > limit {
		return ErrTooLarge
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return err
	}
	if !allowedURL(req.URL) {
		return fmt.Errorf("%w: %s", errUntrustedHost, req.URL.Redacted())
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := githubOnly(c).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: %s", filepath.Base(dest), resp.Status)
	}
	if resp.ContentLength > limit || (size > 0 && resp.ContentLength > 0 && resp.ContentLength != size) {
		return ErrTooLarge
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), "."+filepath.Base(dest)+"-*.part")
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	n, err := io.Copy(tmp, &countingReader{r: io.LimitReader(resp.Body, limit+1), progress: progress})
	if err != nil {
		return err
	}
	if n > limit || (size > 0 && n != size) {
		return ErrTooLarge
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), dest); err != nil {
		return err
	}
	ok = true
	return nil
}

// errUntrustedHost refuses a download from anywhere but GitHub.
var errUntrustedHost = errors.New("updates are only downloaded from GitHub over HTTPS")

// maxRedirects bounds the redirects of one download.
const maxRedirects = 10

// allowedURL reports whether updates may be downloaded from u: GitHub
// over HTTPS (release downloads redirect to *.githubusercontent.com), or
// a loopback address (tests and a local fake release server, see
// EnvURL). The files are verified against the signed checksums anyway;
// this keeps a redirect from sending DiskVis elsewhere, or over plain
// HTTP.
func allowedURL(u *neturl.URL) bool {
	if isLoopbackURL(u.String()) {
		return true
	}
	if u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "github.com" || h == "api.github.com" || strings.HasSuffix(h, ".githubusercontent.com")
}

// githubOnly returns c refusing redirects that allowedURL refuses.
func githubOnly(c *http.Client) *http.Client {
	cc := *c
	prev := c.CheckRedirect
	cc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !allowedURL(req.URL) {
			return fmt.Errorf("%w: redirected to %s", errUntrustedHost, req.URL.Redacted())
		}
		if prev != nil {
			return prev(req, via)
		}
		if len(via) >= maxRedirects {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &cc
}

// countingReader reports the bytes read through it.
type countingReader struct {
	r        io.Reader
	n        int64
	last     time.Time
	progress func(int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.progress != nil && (time.Since(c.last) > 250*time.Millisecond || err != nil) {
		c.last = time.Now()
		c.progress(c.n)
	}
	return n, err
}
