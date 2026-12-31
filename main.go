// Command kanta is a web karaoke machine.
//
//	kanta serve           run the web server (default)
//	kanta migrate         create or update the database tables
//	kanta ingest [-dir D] import karaoke songs from a dataset .tar.gz on stdin, or a folder
//	kanta freemidis PAGE  download a freemidis.net page's karaoke MIDIs into a folder
//	kanta seed            import a few public-domain sample songs
//	kanta healthcheck     exit 0 when the local server answers /healthz
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"kanta/internal/admin"
	"kanta/internal/api"
	"kanta/internal/catalog"
	"kanta/internal/config"
	"kanta/internal/freemidis"
	"kanta/internal/ingest"
	"kanta/internal/realtime"
	"kanta/internal/session"
	"kanta/internal/webui"
)

var version = "dev"

func main() {
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	setupLogging(cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cmd {
	case "serve":
		err = serve(ctx, cfg)
	case "migrate":
		err = migrate(ctx, cfg)
	case "ingest":
		err = runIngest(ctx, cfg, args)
	case "freemidis":
		err = runFreemidis(ctx, args)
	case "seed":
		err = seed(ctx, cfg)
	case "healthcheck":
		err = healthcheck(cfg)
	default:
		err = fmt.Errorf("unknown command %q (serve, migrate, ingest, freemidis, seed, healthcheck)", cmd)
	}
	if err != nil {
		log.Error().Err(err).Str("command", cmd).Msg("failed")
		os.Exit(1)
	}
}

func setupLogging(cfg config.Config) {
	level, err := zerolog.ParseLevel(cfg.LogLevel)
	if err != nil {
		level = zerolog.InfoLevel
	}
	zerolog.SetGlobalLevel(level)
	if cfg.Dev {
		log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stderr})
	} else {
		log.Logger = zerolog.New(os.Stdout).With().Timestamp().Logger()
	}
}

type stores struct {
	catalog  catalog.Store
	sessions session.Store
	migrate  func(context.Context) error
}

// openStores connects to MySQL, or uses memory when no DSN is set.
func openStores(cfg config.Config) (stores, error) {
	if cfg.MySQLDSN == "" {
		log.Warn().Msg("KANTA_MYSQL_DSN is not set: using in-memory storage, data is lost on restart")
		return stores{
			catalog:  catalog.NewMemStore(),
			sessions: session.NewMemStore(),
			migrate:  func(context.Context) error { return nil },
		}, nil
	}
	db, err := gorm.Open(mysql.Open(cfg.MySQLDSN), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		return stores{}, fmt.Errorf("KANTA_MYSQL_DSN: connecting to MySQL: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return stores{}, err
	}
	sqlDB.SetMaxOpenConns(50)
	sqlDB.SetConnMaxLifetime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return stores{}, fmt.Errorf("KANTA_MYSQL_DSN: MySQL does not answer: %w", err)
	}

	cs, ss := catalog.NewMySQLStore(db), session.NewMySQLStore(db)
	return stores{
		catalog:  cs,
		sessions: ss,
		migrate: func(ctx context.Context) error {
			if err := cs.Migrate(ctx); err != nil {
				return err
			}
			return ss.Migrate(ctx)
		},
	}, nil
}

// openHub uses Redis when configured. A configured Redis that doesn't answer
// fails boot; only an unset address selects the in-memory hub.
func openHub(ctx context.Context, cfg config.Config) (realtime.Hub, error) {
	if cfg.RedisAddr == "" {
		log.Warn().Msg("KANTA_REDIS_ADDR is not set: using the in-memory hub, which only works with one replica")
		return realtime.NewMemHub(), nil
	}
	rdb := redis.NewClient(&redis.Options{Addr: cfg.RedisAddr, Password: cfg.RedisPassword})
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rdb.Ping(pctx).Err(); err != nil {
		return nil, fmt.Errorf("KANTA_REDIS_ADDR: Redis does not answer: %w", err)
	}
	return realtime.NewRedisHub(ctx, rdb)
}

func serve(ctx context.Context, cfg config.Config) error {
	st, err := openStores(cfg)
	if err != nil {
		return err
	}
	if cfg.MySQLDSN == "" {
		// Memory storage starts empty, so give it something to sing.
		if err := ingest.NewImporter(st.catalog, cfg.MediaDir).Samples(ctx); err != nil {
			return fmt.Errorf("loading sample songs: %w", err)
		}
	}
	hub, err := openHub(ctx, cfg)
	if err != nil {
		return err
	}

	catalogSvc := catalog.NewService(st.catalog, cfg.MediaDir, cfg.SoundFont)
	sessionSvc := session.NewService(st.sessions, catalogSvc, hub, cfg.PublicURL)
	origins := cfg.AllowedOrigins
	if cfg.Dev {
		origins = append(origins, "localhost:*", "127.0.0.1:*")
	}
	var adminHandlers *admin.Handlers
	if cfg.AdminPassword != "" {
		if len(cfg.AdminPassword) < 12 {
			log.Warn().Msg("KANTA_ADMIN_PASSWORD is shorter than 12 characters: use a longer one, the admin panel is reachable by anyone who can open the site")
		}
		adminSvc := admin.NewService(st.catalog, cfg.MediaDir, cfg.AdminPassword)
		adminHandlers = admin.NewHandlers(adminSvc, strings.HasPrefix(cfg.PublicURL, "https://"))
	} else {
		log.Info().Msg("KANTA_ADMIN_PASSWORD is not set: the admin panel is off")
	}
	engine, err := api.NewEngine(api.Deps{
		Admin:          adminHandlers,
		Catalog:        catalogSvc,
		Sessions:       session.NewHandlers(sessionSvc, origins),
		Web:            webui.FS(),
		DevProxy:       cfg.DevProxy,
		TrustedProxies: cfg.TrustedProxies,
	})
	if err != nil {
		return err
	}

	go sessionSvc.RunCleanup(ctx, time.Duration(cfg.SessionTTLHours)*time.Hour, 15*time.Minute)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           engine,
		ReadHeaderTimeout: 10 * time.Second,
		// No WriteTimeout: long-polls and WebSockets stay open on purpose.
		IdleTimeout: 120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info().Str("addr", cfg.Addr).Str("version", version).Msg("listening")
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	log.Info().Msg("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func migrate(ctx context.Context, cfg config.Config) error {
	if cfg.MySQLDSN == "" {
		return errors.New("KANTA_MYSQL_DSN is required to migrate")
	}
	st, err := openStores(cfg)
	if err != nil {
		return err
	}
	if err := st.migrate(ctx); err != nil {
		return err
	}
	log.Info().Msg("database is up to date")
	return nil
}

func runIngest(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	dir := fs.String("dir", "", "import from this folder instead of a .tar.gz on stdin")
	plainTar := fs.Bool("tar", false, "stdin is an uncompressed tar")
	metaOnly := fs.Bool("metadata-only", false, "only re-apply saved dataset metadata")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if cfg.MySQLDSN == "" {
		return errors.New("KANTA_MYSQL_DSN is required to ingest (memory storage would be lost)")
	}
	st, err := openStores(cfg)
	if err != nil {
		return err
	}
	if err := st.migrate(ctx); err != nil {
		return err
	}

	im := ingest.NewImporter(st.catalog, cfg.MediaDir)
	switch {
	case *metaOnly:
		err = im.ApplyMetadata(ctx)
	case *dir != "":
		err = im.FromDir(ctx, *dir)
	case *plainTar:
		err = im.FromTar(ctx, os.Stdin)
	default:
		err = im.FromTarGz(ctx, os.Stdin)
	}
	s := im.Stats
	log.Info().
		Int64("midi_files", s.Files).
		Int64("imported", s.Imported).
		Int64("no_lyrics", s.NoLyrics).
		Int64("broken", s.Broken).
		Int64("too_big", s.TooBig).
		Int64("metadata_files", s.Metadata).
		Int64("metadata_rows_applied", s.MetaRows).
		Dur("took", time.Since(s.Started).Round(time.Second)).
		Msg("import finished")
	return err
}

func runFreemidis(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("freemidis", flag.ContinueOnError)
	out := fs.String("out", "data/freemidis", "folder to download into; each page gets its own folder")
	delay := fs.Duration("delay", 3*time.Second, "pause before every request")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("name at least one page, such as: kanta freemidis Pilipino_Music")
	}
	d := freemidis.New()
	d.Delay = *delay
	for _, page := range fs.Args() {
		s, err := d.Run(ctx, page, *out)
		log.Info().Str("page", page).
			Int("listed", s.Listed).
			Int("downloaded", s.Downloaded).
			Int("already_there", s.Skipped).
			Int("failed", s.Failed).
			Msg("download finished")
		if err != nil {
			return err
		}
	}
	return nil
}

func seed(ctx context.Context, cfg config.Config) error {
	if cfg.MySQLDSN == "" {
		return errors.New("KANTA_MYSQL_DSN is required to seed (serve already loads samples into memory storage)")
	}
	st, err := openStores(cfg)
	if err != nil {
		return err
	}
	if err := st.migrate(ctx); err != nil {
		return err
	}
	im := ingest.NewImporter(st.catalog, cfg.MediaDir)
	if err := im.Samples(ctx); err != nil {
		return err
	}
	log.Info().Int64("songs", im.Stats.Imported).Msg("sample songs imported")
	return nil
}

func healthcheck(cfg config.Config) error {
	addr := cfg.Addr
	if len(addr) > 0 && addr[0] == ':' {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz returned %d", resp.StatusCode)
	}
	return nil
}
