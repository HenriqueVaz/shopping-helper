package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
)

type recorder struct{ waits []time.Duration }

func (r *recorder) sleep(_ context.Context, d time.Duration) error {
	r.waits = append(r.waits, d)
	return nil
}

func newFetcher(delay time.Duration) (*Fetcher, *recorder) {
	f := New(delay, "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	rec := &recorder{}
	f.Sleep = rec.sleep
	return f, rec
}

func server(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s.URL
}

func TestPageSendsPoliteHeaders(t *testing.T) {
	url := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != DefaultUserAgent || r.Header.Get("Accept-Language") != "pt-PT,pt;q=0.9" {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte("<html>ok</html>"))
	})
	f, _ := newFetcher(0)
	if got, err := f.Page(context.Background(), url); err != nil || got != "<html>ok</html>" {
		t.Fatalf("got %q, %v", got, err)
	}
	if New(0, "custom", nil).UserAgent != "custom" {
		t.Fatal("user agent override")
	}
}

func TestPageStatuses(t *testing.T) {
	cases := []struct {
		status int
		body   string
		header string
		want   error
		msg    string
	}{
		{404, "", "", app.ErrProductGone, "HTTP 404"},
		{403, "<title>Just a moment...</title>", "", app.ErrBlocked, "HTTP 403"},
		{403, "", "challenge", app.ErrBlocked, "HTTP 403"},
		{503, "<div id=\"cf-chl-widget\">", "", app.ErrBlocked, "HTTP 503"},
		{403, "forbidden", "", nil, "HTTP 403"},
		{500, "oops", "", nil, "HTTP 500"},
	}
	for _, c := range cases {
		url := server(t, func(w http.ResponseWriter, _ *http.Request) {
			if c.header != "" {
				w.Header().Set("cf-mitigated", c.header)
			}
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body + strings.Repeat(" ", 6000)))
		})
		f, _ := newFetcher(0)
		_, err := f.Page(context.Background(), url)
		if err == nil || !strings.Contains(err.Error(), c.msg) || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("%d %q: got %v", c.status, c.body, err)
		}
		if c.want == nil && (errors.Is(err, app.ErrBlocked) || errors.Is(err, app.ErrProductGone)) {
			t.Errorf("%d %q: should be a plain error, got %v", c.status, c.body, err)
		}
	}
}

func TestRetriesWithBackoffThenSucceeds(t *testing.T) {
	var calls atomic.Int32
	url := server(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("fine"))
	})
	f, rec := newFetcher(0)
	if got, err := f.Page(context.Background(), url); err != nil || got != "fine" {
		t.Fatalf("got %q, %v", got, err)
	}
	if len(rec.waits) != 2 || rec.waits[0] != 5*time.Second || rec.waits[1] != 10*time.Second {
		t.Fatalf("backoff waits = %v", rec.waits)
	}
}

func TestNetworkErrorsAreRetriedThenReturned(t *testing.T) {
	f, rec := newFetcher(0)
	_, err := f.Page(context.Background(), "http://127.0.0.1:1/x")
	if err == nil || len(rec.waits) != 2 {
		t.Fatalf("got %v after %v", err, rec.waits)
	}
	if _, err := f.Page(context.Background(), "::bad"); err == nil {
		t.Fatal("bad URL should fail")
	}
}

func TestDelayBetweenRequests(t *testing.T) {
	url := server(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) })
	f, rec := newFetcher(time.Hour)
	ctx := context.Background()
	_, _ = f.Page(ctx, url)
	_, _ = f.Page(ctx, url)
	if len(rec.waits) != 1 || rec.waits[0] < 59*time.Minute || rec.waits[0] > 90*time.Minute {
		t.Fatalf("waits = %v", rec.waits)
	}
}

func TestCancelledWhileWaiting(t *testing.T) {
	url := server(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) })
	f := New(0, "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Page(ctx, url); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	f.Delay, f.last = time.Hour, time.Now()
	if _, err := f.Page(ctx, url); !errors.Is(err, context.Canceled) {
		t.Fatalf("delay: got %v", err)
	}
	if err := sleep(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func TestSitemapURLs(t *testing.T) {
	xml := `<urlset><url><loc> https://x/p/a-1.html?x=1&amp;y=2 </loc></url><url><loc>https://x/p/b-2.html</loc></url></urlset>`
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(xml))
	_ = zw.Close()
	url := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/plain.xml":
			_, _ = w.Write([]byte(xml))
		case "/zipped.xml.gz":
			_, _ = w.Write(gz.Bytes())
		case "/broken.xml.gz":
			_, _ = w.Write([]byte{0x1f, 0x8b, 0, 0})
		default:
			w.WriteHeader(404)
		}
	})
	f, _ := newFetcher(0)
	ctx := context.Background()
	for _, path := range []string{"/plain.xml", "/zipped.xml.gz"} {
		got, err := f.SitemapURLs(ctx, url+path)
		if err != nil || len(got) != 2 || got[0] != "https://x/p/a-1.html?x=1&y=2" {
			t.Errorf("%s: %v, %v", path, got, err)
		}
	}
	if _, err := f.SitemapURLs(ctx, url+"/broken.xml.gz"); err == nil {
		t.Error("broken gzip should fail")
	}
	if _, err := f.SitemapURLs(ctx, url+"/missing.xml"); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Errorf("missing: %v", err)
	}
	if _, err := f.SitemapURLs(ctx, "http://127.0.0.1:1/x"); err == nil {
		t.Error("unreachable should fail")
	}
	if got := Locs("no urls"); got == nil || len(got) != 0 {
		t.Errorf("empty: %#v", got)
	}
}

func TestTruncatedGzipBody(t *testing.T) {
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(strings.Repeat("<loc>https://x</loc>", 100)))
	_ = zw.Close()
	cut := gz.Bytes()[:gz.Len()-12] // valid header, missing the end of the stream
	url := server(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(cut) })
	f, _ := newFetcher(0)
	if _, err := f.SitemapURLs(context.Background(), url); err == nil {
		t.Fatal("truncated gzip should fail")
	}
}

func TestBodyReadError(t *testing.T) {
	url := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	})
	f, _ := newFetcher(0)
	if _, err := f.Page(context.Background(), url); err == nil {
		t.Fatal("short body should fail")
	}
}
