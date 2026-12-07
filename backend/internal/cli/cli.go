// Package cli is the command line delivery layer and composition root: it parses arguments, wires
// adapters to the use cases and runs one command.
//
//	shopping serve                          JSON API and web UI (applies migrations first)
//	shopping migrate                        apply migrations and exit
//	shopping index   [--store S]            refresh catalogues from the stores' sitemaps
//	shopping prices  [--store S] [--backfill N]
//	shopping scrape  URL [--save]           parse one product page (debugging, adding a product)
//	shopping daemon  [--hour 6] [--poll 10m]  daily prices, weekly catalogue, new favourites within minutes
//	shopping sitemaps --store S [--sample N] live check that a store's sitemaps are readable (or print N product URLs)
//
// Global flags go before the command: -v (debug logs), --delay (between requests, default 1.5s).
// Environment: DATABASE_URL (required except for scrape and sitemaps), PORT, MIGRATIONS_DIR,
// WEB_DIR, SCRAPER_USER_AGENT.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/stores"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/web"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/httpapi"
)

// Env is what a command may use from the outside world; tests replace parts of it.
type Env struct {
	Getenv     func(string) string
	Stdout     io.Writer
	Stderr     io.Writer
	HTTPClient *http.Client // for the scraper; nil = default
	Now        func() time.Time
}

// OSEnv is the real environment.
func OSEnv() Env {
	return Env{Getenv: os.Getenv, Stdout: os.Stdout, Stderr: os.Stderr, Now: time.Now}
}

// Exit codes.
const (
	ExitOK     = 0
	ExitFailed = 1 // the command ran but something failed (e.g. a store is unhealthy)
	ExitUsage  = 2
)

type runner struct {
	env   Env
	log   *slog.Logger
	delay time.Duration
	db    *postgres.DB
}

// Run executes the command in args (without the program name) and returns the exit code.
func Run(ctx context.Context, args []string, env Env) int {
	global := flag.NewFlagSet("shopping", flag.ContinueOnError)
	global.SetOutput(env.Stderr)
	verbose := global.Bool("v", false, "debug logs")
	delay := global.Duration("delay", 1500*time.Millisecond, "time between requests to a store")
	if err := global.Parse(args); err != nil {
		return ExitUsage
	}
	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	r := &runner{env: env, delay: *delay, log: slog.New(slog.NewTextHandler(env.Stderr, &slog.HandlerOptions{Level: level}))}
	defer r.close()

	rest := global.Args()
	if len(rest) == 0 {
		fmt.Fprintln(env.Stderr, "usage: shopping [-v] [--delay 1.5s] serve|migrate|index|prices|scrape|daemon|sitemaps [flags]")
		return ExitUsage
	}
	cmds := map[string]func(context.Context, []string) (int, error){
		"serve": r.serve, "migrate": r.migrate, "index": r.index, "prices": r.prices,
		"scrape": r.scrape, "daemon": r.daemon, "sitemaps": r.sitemaps,
	}
	cmd, ok := cmds[rest[0]]
	if !ok {
		fmt.Fprintf(env.Stderr, "unknown command %q\n", rest[0])
		return ExitUsage
	}
	code, err := cmd(ctx, rest[1:])
	if err != nil {
		var invalid *domain.ValidationError
		if errors.As(err, &invalid) {
			fmt.Fprintln(env.Stderr, invalid.Msg)
			return ExitUsage
		}
		r.log.Error(rest[0]+" failed", "err", err)
		return ExitFailed
	}
	return code
}

func (r *runner) close() {
	if r.db != nil {
		r.db.Close()
	}
}

func (r *runner) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(r.env.Stderr)
	return fs
}

func (r *runner) parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return domain.Invalid(err.Error())
	}
	return nil
}

func (r *runner) database(ctx context.Context) (*postgres.DB, error) {
	if r.db != nil {
		return r.db, nil
	}
	url := r.env.Getenv("DATABASE_URL")
	if url == "" {
		return nil, domain.Invalid("DATABASE_URL is required")
	}
	db, err := postgres.Open(ctx, url)
	r.db = db
	return db, err
}

func (r *runner) scraper(store app.ScrapeStore) *app.Scraper {
	f := web.New(r.delay, r.env.Getenv("SCRAPER_USER_AGENT"), r.log)
	if r.env.HTTPClient != nil {
		f.Client = r.env.HTTPClient
	}
	return &app.Scraper{Store: store, Fetch: f, Sources: stores.All(), Log: r.log}
}

func (r *runner) migrationsDir() string {
	return firstDir(r.env.Getenv("MIGRATIONS_DIR"), "../db/migrations", "db/migrations")
}

func (r *runner) migrate(ctx context.Context, args []string) (int, error) {
	if err := r.parse(r.flags("migrate"), args); err != nil {
		return 0, err
	}
	db, err := r.database(ctx)
	if err != nil {
		return 0, err
	}
	return ExitOK, db.Migrate(ctx, r.migrationsDir())
}

func (r *runner) serve(ctx context.Context, args []string) (int, error) {
	if code, err := r.migrate(ctx, args); err != nil {
		return code, err
	}
	srv := &http.Server{
		Addr: ":" + envOr(r.env.Getenv("PORT"), "8080"),
		Handler: (&httpapi.Server{
			App:    app.NewShopping(r.db, r.db),
			WebDir: firstDir(r.env.Getenv("WEB_DIR"), "../web", "web"),
			Log:    r.log,
		}).Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	r.log.Info("listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return 0, err
	}
	return ExitOK, nil
}

func (r *runner) index(ctx context.Context, args []string) (int, error) {
	fs := r.flags("index")
	store := fs.String("store", "", "only this store")
	if err := r.parse(fs, args); err != nil {
		return 0, err
	}
	db, err := r.database(ctx)
	if err != nil {
		return 0, err
	}
	s := r.scraper(db)
	sources, err := s.SourcesFor(*store)
	if err != nil {
		return 0, err
	}
	failed, err := s.IndexCatalogues(ctx, sources)
	return exitIf(failed > 0), err
}

func (r *runner) prices(ctx context.Context, args []string) (int, error) {
	fs := r.flags("prices")
	store := fs.String("store", "", "only this store")
	backfill := fs.Int("backfill", 0, "also scrape up to N never-scraped products per store")
	if err := r.parse(fs, args); err != nil {
		return 0, err
	}
	db, err := r.database(ctx)
	if err != nil {
		return 0, err
	}
	s := r.scraper(db)
	sources, err := s.SourcesFor(*store)
	if err != nil {
		return 0, err
	}
	unhealthy, err := s.RefreshPrices(ctx, sources, app.PriceOptions{Backfill: *backfill})
	return exitIf(unhealthy > 0), err
}

func (r *runner) scrape(ctx context.Context, args []string) (int, error) {
	fs := r.flags("scrape")
	save := fs.Bool("save", false, "also store the product and its price")
	if err := r.parse(fs, args); err != nil {
		return 0, err
	}
	if fs.NArg() != 1 {
		return 0, domain.Invalid("usage: shopping scrape URL [--save]")
	}
	url := fs.Arg(0)
	var store app.ScrapeStore
	if *save {
		db, err := r.database(ctx)
		if err != nil {
			return 0, err
		}
		store = db
	}
	snap, id, err := r.scraper(store).ScrapeURL(ctx, url, *save)
	if err != nil {
		return 0, err
	}
	enc := json.NewEncoder(r.env.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(toJSON(snap)); err != nil {
		return 0, err
	}
	if *save {
		fmt.Fprintf(r.env.Stderr, "saved as product %d\n", id)
	}
	return ExitOK, nil
}

func (r *runner) sitemaps(ctx context.Context, args []string) (int, error) {
	fs := r.flags("sitemaps")
	store := fs.String("store", "", "store to check")
	sample := fs.Int("sample", 0, "print this many product URLs from the sitemaps instead of the counts")
	if err := r.parse(fs, args); err != nil {
		return 0, err
	}
	if *store == "" {
		return 0, domain.Invalid("usage: shopping sitemaps --store S")
	}
	s := r.scraper(nil)
	sources, err := s.SourcesFor(*store)
	if err != nil {
		return 0, err
	}
	if *sample > 0 {
		urls, err := s.SampleProductURLs(ctx, sources[0], *sample)
		if err != nil {
			return 0, err
		}
		fmt.Fprintln(r.env.Stdout, strings.Join(urls, "\n"))
		return ExitOK, nil
	}
	all, products, err := s.CountProductSitemaps(ctx, sources[0])
	if err != nil {
		return 0, err
	}
	fmt.Fprintf(r.env.Stdout, "%s sitemaps: %d product sitemaps: %d\n", *store, all, products)
	return exitIf(products == 0), nil
}

func (r *runner) daemon(ctx context.Context, args []string) (int, error) {
	fs := r.flags("daemon")
	hour := fs.Int("hour", 6, "local hour (Europe/Lisbon) after which the daily price run starts")
	poll := fs.Duration("poll", 10*time.Minute, "time between checks")
	if err := r.parse(fs, args); err != nil {
		return 0, err
	}
	lisbon, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		return 0, err
	}
	for {
		wait := *poll
		if err := r.tick(ctx, *hour, lisbon); err != nil {
			// e.g. the database is still starting or the API has not applied migrations yet
			r.log.Error("scheduler tick failed; retrying soon", "err", err)
			wait = min(*poll, time.Minute)
		}
		select {
		case <-ctx.Done():
			return ExitOK, nil
		case <-time.After(wait):
		}
	}
}

func (r *runner) tick(ctx context.Context, hour int, loc *time.Location) error {
	db, err := r.database(ctx)
	if err != nil {
		r.db = nil // try connecting again next time
		return err
	}
	_, err = r.scraper(db).Tick(ctx, r.env.Now(), hour, loc)
	return err
}

func exitIf(failed bool) int {
	if failed {
		return ExitFailed
	}
	return ExitOK
}

func envOr(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

func firstDir(candidates ...string) string {
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}
