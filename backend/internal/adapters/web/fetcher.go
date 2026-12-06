// Package web is the polite HTTP client the scraper uses: an honest user agent, one request at a
// time with a delay, retries with backoff, and recognition of 404s and bot checks.
package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
)

// DefaultUserAgent says who we are; override it with SCRAPER_USER_AGENT.
const DefaultUserAgent = "Mozilla/5.0 (compatible; shopping-helper/0.1; personal price comparison)"

const maxBody = 50 << 20 // sitemaps can be large; product pages are far smaller

var _ app.Fetcher = (*Fetcher)(nil)

// Fetcher implements app.Fetcher over HTTP.
type Fetcher struct {
	Client    *http.Client
	UserAgent string
	Delay     time.Duration // minimum gap between requests, plus up to half of it at random
	Retries   int           // attempts per URL for network errors, 429 and 5xx
	Backoff   time.Duration // wait after a failed attempt, doubling each time
	Log       *slog.Logger
	// Sleep waits or returns early when ctx ends; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	last time.Time
}

// New returns a Fetcher with the scraper's defaults.
func New(delay time.Duration, userAgent string, log *slog.Logger) *Fetcher {
	if userAgent == "" {
		userAgent = DefaultUserAgent
	}
	return &Fetcher{
		Client:    &http.Client{Timeout: 30 * time.Second},
		UserAgent: userAgent,
		Delay:     delay,
		Retries:   3,
		Backoff:   5 * time.Second,
		Log:       log,
		Sleep:     sleep,
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500 && status <= 504
}

// get fetches url, retrying network errors and retryable statuses. After the last attempt it
// returns the last response, or the last error.
func (f *Fetcher) get(ctx context.Context, url string) (response, error) {
	f.mu.Lock() // one request at a time, so the delay holds across goroutines
	defer f.mu.Unlock()
	var lastErr error
	var last response
	for attempt := 0; attempt < f.Retries; attempt++ {
		if attempt > 0 {
			if err := f.Sleep(ctx, f.Backoff<<(attempt-1)); err != nil {
				return response{}, err
			}
		}
		if wait := f.Delay - time.Since(f.last); wait > 0 {
			jitter := time.Duration(rand.Int64N(int64(f.Delay/2) + 1))
			if err := f.Sleep(ctx, wait+jitter); err != nil {
				return response{}, err
			}
		}
		f.last = time.Now()
		r, err := f.once(ctx, url)
		switch {
		case err != nil:
			lastErr, last = err, response{}
			f.Log.Warn("GET failed", "url", url, "err", err, "attempt", attempt+1)
		case retryable(r.status):
			lastErr, last = nil, r
			f.Log.Warn("GET retry", "url", url, "status", r.status, "attempt", attempt+1)
		default:
			return r, nil
		}
	}
	if lastErr != nil {
		return response{}, lastErr
	}
	return last, nil
}

func (f *Fetcher) once(ctx context.Context, url string) (response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return response{}, err
	}
	req.Header.Set("User-Agent", f.UserAgent)
	req.Header.Set("Accept-Language", "pt-PT,pt;q=0.9")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	resp, err := f.Client.Do(req)
	if err != nil {
		return response{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return response{}, err
	}
	return response{status: resp.StatusCode, header: resp.Header, body: body}, nil
}

// isChallenge recognises a bot-check page (Cloudflare's "Just a moment...").
func isChallenge(r response) bool {
	head := r.body
	if len(head) > 5000 {
		head = head[:5000]
	}
	lower := strings.ToLower(string(head))
	return strings.Contains(lower, "just a moment") || strings.Contains(lower, "cf-chl") ||
		r.header.Get("cf-mitigated") == "challenge"
}

// Page implements app.Fetcher.
func (f *Fetcher) Page(ctx context.Context, url string) (string, error) {
	r, err := f.get(ctx, url)
	if err != nil {
		return "", err
	}
	switch {
	case r.status == http.StatusNotFound:
		return "", fmt.Errorf("%w: HTTP 404", app.ErrProductGone)
	case (r.status == http.StatusForbidden || r.status == http.StatusTooManyRequests || r.status == http.StatusServiceUnavailable) && isChallenge(r):
		return "", fmt.Errorf("%w: HTTP %d", app.ErrBlocked, r.status)
	case r.status >= 400:
		return "", fmt.Errorf("HTTP %d", r.status)
	}
	return string(r.body), nil
}

var locRe = regexp.MustCompile(`<loc>\s*([^<\s]+)\s*</loc>`)

// SitemapURLs implements app.Fetcher.
func (f *Fetcher) SitemapURLs(ctx context.Context, url string) ([]string, error) {
	r, err := f.get(ctx, url)
	if err != nil {
		return nil, err
	}
	if r.status >= 400 {
		return nil, fmt.Errorf("%s: HTTP %d", url, r.status)
	}
	body := r.body
	if bytes.HasPrefix(body, []byte{0x1f, 0x8b}) {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		if body, err = io.ReadAll(io.LimitReader(zr, maxBody)); err != nil {
			return nil, err
		}
	}
	return Locs(string(body)), nil
}

// Locs extracts the <loc> URLs of a sitemap.
func Locs(xml string) []string {
	out := []string{}
	for _, m := range locRe.FindAllStringSubmatch(xml, -1) {
		out = append(out, strings.ReplaceAll(m[1], "&amp;", "&"))
	}
	return out
}
