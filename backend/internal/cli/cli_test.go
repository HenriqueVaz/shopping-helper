package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres/pgtest"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/cli"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

const (
	lidlURL     = "https://www.lidl.pt/p/gallo-azeite-subtil/p11511675"
	lidlSitemap = "https://www.lidl.pt/static/sitemap.xml"
	lidlProduct = "https://www.lidl.pt/static/product_sitemap_1.xml"
)

// siteTransport answers requests from a map of URL -> body; anything else is a 404, or a 403
// when the map has the key "forbidden".
type siteTransport map[string]string

func (s siteTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, ok := s[r.URL.String()]
	status := http.StatusOK
	if _, forbidden := s["forbidden"]; !ok && forbidden {
		status = http.StatusForbidden
	} else if !ok {
		status = http.StatusNotFound
	}
	rec := &http.Response{StatusCode: status, Header: http.Header{}, Request: r,
		Body: http.NoBody}
	if ok {
		rec.Body = readCloser{strings.NewReader(body)}
	}
	return rec, nil
}

type readCloser struct{ *strings.Reader }

func (readCloser) Close() error { return nil }

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "adapters", "stores", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func lidlSite(t *testing.T) siteTransport {
	return siteTransport{
		lidlSitemap: `<sitemapindex><sitemap><loc>` + lidlProduct + `</loc></sitemap><sitemap><loc>https://www.lidl.pt/static/category.xml</loc></sitemap></sitemapindex>`,
		lidlProduct: `<urlset><url><loc>` + lidlURL + `</loc></url></urlset>`,
		lidlURL:     fixture(t, "lidl_promo.html"),
	}
}

type result struct {
	code           int
	stdout, stderr string
}

func run(ctx context.Context, env map[string]string, site siteTransport, args ...string) result {
	var out, errOut bytes.Buffer
	e := cli.Env{
		Getenv: func(k string) string { return env[k] },
		Stdout: &out, Stderr: &errOut,
		Now: time.Now,
	}
	if site != nil {
		e.HTTPClient = &http.Client{Transport: site}
	}
	code := cli.Run(ctx, append([]string{"--delay", "0"}, args...), e)
	return result{code, out.String(), errOut.String()}
}

func TestUsageErrors(t *testing.T) {
	ctx := context.Background()
	cases := [][]string{
		{},
		{"nope"},
		{"--bogus"},
		{"index", "--bogus"},
		{"scrape"},
		{"scrape", "https://www.aldi.pt/p/1"},
		{"sitemaps"},
		{"sitemaps", "--store", "aldi"},
		{"migrate"},                   // no DATABASE_URL
		{"scrape", "--save", lidlURL}, // no DATABASE_URL
	}
	for _, args := range cases {
		if r := run(ctx, nil, siteTransport{}, args...); r.code != cli.ExitUsage || r.stderr == "" {
			t.Errorf("%v: %+v", args, r)
		}
	}
}

func TestScrapePrintsTheSnapshot(t *testing.T) {
	r := run(context.Background(), nil, lidlSite(t), "-v", "scrape", lidlURL)
	if r.code != 0 {
		t.Fatalf("%+v", r)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, r.stdout)
	}
	if got["name"] != "GALLO Azeite Subtil" || got["sku"] != "11511675" || got["price"] != "3.79" ||
		got["unit_price"] != "5.05" || got["unit"] != "l" || got["promo_ends"] != nil {
		t.Fatalf("got %v", got)
	}
	if r := run(context.Background(), nil, siteTransport{}, "scrape", lidlURL); r.code != cli.ExitFailed {
		t.Fatalf("404 page: %+v", r)
	}
}

func TestScrapeShowsPromoEndDates(t *testing.T) {
	url := "https://www.auchan.pt/pt/alimentacao/bolacha-cuetara/2479.html"
	r := run(context.Background(), nil, siteTransport{url: fixture(t, "auchan_promo.html")}, "scrape", url)
	if r.code != 0 || !strings.Contains(r.stdout, `"promo_ends": "2026-12-02"`) {
		t.Fatalf("%+v", r)
	}
}

func TestSitemapsLiveCheck(t *testing.T) {
	ctx := context.Background()
	r := run(ctx, nil, lidlSite(t), "sitemaps", "--store", "lidl")
	if r.code != 0 || r.stdout != "lidl sitemaps: 2 product sitemaps: 1\n" {
		t.Fatalf("%+v", r)
	}
	if r := run(ctx, nil, lidlSite(t), "sitemaps", "--store", "lidl", "--sample", "3"); r.code != 0 || r.stdout != lidlURL+"\n" {
		t.Fatalf("sample: %+v", r)
	}
	site := lidlSite(t)
	site[lidlSitemap] = "<sitemapindex></sitemapindex>"
	if r := run(ctx, nil, site, "sitemaps", "--store", "lidl"); r.code != cli.ExitFailed {
		t.Fatalf("no product sitemaps: %+v", r)
	}
	if r := run(ctx, nil, siteTransport{}, "sitemaps", "--store", "lidl"); r.code != cli.ExitFailed {
		t.Fatalf("unreachable: %+v", r)
	}
	if r := run(ctx, nil, siteTransport{}, "sitemaps", "--store", "lidl", "--sample", "3"); r.code != cli.ExitFailed {
		t.Fatalf("sample unreachable: %+v", r)
	}
}

func dbEnv(t *testing.T) map[string]string {
	return map[string]string{"DATABASE_URL": pgtest.NewURL(t), "MIGRATIONS_DIR": pgtest.MigrationsDir()}
}

func count(t *testing.T, url, sql string) int {
	t.Helper()
	db, err := postgres.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.Pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestIndexPricesAndSave(t *testing.T) {
	ctx := context.Background()
	env := dbEnv(t)
	if r := run(ctx, env, nil, "migrate"); r.code != 0 {
		t.Fatalf("migrate: %+v", r)
	}
	if r := run(ctx, env, lidlSite(t), "index", "--store", "lidl"); r.code != 0 {
		t.Fatalf("index: %+v", r)
	}
	if n := count(t, env["DATABASE_URL"], `SELECT count(*) FROM products WHERE store_id = 'lidl'`); n != 1 {
		t.Fatalf("%d lidl products", n)
	}
	if r := run(ctx, env, lidlSite(t), "prices", "--store", "lidl", "--backfill", "5"); r.code != 0 {
		t.Fatalf("prices: %+v", r)
	}
	if n := count(t, env["DATABASE_URL"], `SELECT count(*) FROM prices`); n != 1 {
		t.Fatalf("%d prices", n)
	}
	r := run(ctx, env, lidlSite(t), "scrape", "--save", lidlURL)
	if r.code != 0 || !strings.Contains(r.stderr, "saved as product 1") {
		t.Fatalf("save: %+v", r)
	}
	// a store whose pages all fail is unhealthy; its index fails too
	if r := run(ctx, env, siteTransport{"forbidden": ""}, "prices", "--store", "lidl"); r.code != cli.ExitFailed {
		t.Fatalf("failing prices: %+v", r)
	}
	if r := run(ctx, env, siteTransport{}, "index", "--store", "lidl"); r.code != cli.ExitFailed {
		t.Fatalf("failing index: %+v", r)
	}
	if r := run(ctx, env, nil, "prices", "--store", "aldi"); r.code != cli.ExitUsage {
		t.Fatalf("unknown store: %+v", r)
	}
	if r := run(ctx, env, nil, "index", "--store", "aldi"); r.code != cli.ExitUsage {
		t.Fatalf("unknown store: %+v", r)
	}
	for _, cmd := range []string{"prices", "index"} {
		if r := run(ctx, nil, nil, cmd); r.code != cli.ExitUsage {
			t.Fatalf("%s without database: %+v", cmd, r)
		}
		if r := run(ctx, env, nil, cmd, "--bogus"); r.code != cli.ExitUsage {
			t.Fatalf("%s bad flag: %+v", cmd, r)
		}
	}
	bad := map[string]string{"DATABASE_URL": env["DATABASE_URL"], "MIGRATIONS_DIR": t.TempDir()}
	if r := run(ctx, bad, nil, "migrate"); r.code != cli.ExitFailed {
		t.Fatalf("no migrations: %+v", r)
	}
}

func TestDaemonRunsTicksUntilStopped(t *testing.T) {
	env := dbEnv(t)
	if r := run(context.Background(), env, nil, "migrate"); r.code != 0 {
		t.Fatal(r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	// lidl's sitemap is the only reachable one, so the first tick indexes and prices lidl
	r := run(ctx, env, lidlSite(t), "daemon", "--poll", "50ms", "--hour", "0")
	if r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if n := count(t, env["DATABASE_URL"], `SELECT count(*) FROM scrape_runs WHERE store_id = 'lidl' AND kind = 'index'`); n != 1 {
		t.Fatalf("%d lidl index runs: %s", n, r.stderr)
	}
	if n := count(t, env["DATABASE_URL"], `SELECT count(*) FROM prices`); n != 1 {
		t.Fatalf("%d prices", n)
	}
}

func TestDaemonKeepsRetryingWithoutADatabase(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	r := run(ctx, map[string]string{"DATABASE_URL": "postgres://nobody@127.0.0.1:1/x?connect_timeout=1"}, nil, "daemon", "--poll", "10ms")
	if r.code != 0 || !strings.Contains(r.stderr, "scheduler tick failed") {
		t.Fatalf("%+v", r)
	}
	if r := run(ctx, nil, nil, "daemon", "--bogus"); r.code != cli.ExitUsage {
		t.Fatalf("%+v", r)
	}
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

func TestServe(t *testing.T) {
	env := dbEnv(t)
	env["PORT"] = freePort(t)
	env["WEB_DIR"] = t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan result)
	go func() { done <- run(ctx, env, nil, "serve") }()
	var resp *http.Response
	var err error
	for i := 0; i < 100; i++ {
		if resp, err = http.Get("http://127.0.0.1:" + env["PORT"] + "/api/stores"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /api/stores: %v %v", resp, err)
	}
	resp.Body.Close()
	cancel()
	if r := <-done; r.code != 0 {
		t.Fatalf("%+v", r)
	}

	// a port that is already taken
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, env["PORT"], _ = net.SplitHostPort(l.Addr().String())
	if r := run(context.Background(), env, nil, "serve"); r.code != cli.ExitFailed {
		t.Fatalf("port in use: %+v", r)
	}
	if r := run(context.Background(), nil, nil, "serve"); r.code != cli.ExitUsage {
		t.Fatalf("no database: %+v", r)
	}
}

func TestOSEnv(t *testing.T) {
	e := cli.OSEnv()
	if e.Stdout != os.Stdout || e.Getenv("PATH") == "" || e.Now().IsZero() {
		t.Fatal("OSEnv should use the process environment")
	}
}
