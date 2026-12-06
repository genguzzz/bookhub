// bookhub: the bookhub server. One binary: API, SSE, OPDS, KOSync, scanner, sources, web UI, reader.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"bookhub/internal/ai"
	"bookhub/internal/api"
	"bookhub/internal/auth"
	"bookhub/internal/config"
	"bookhub/internal/covers"
	"bookhub/internal/db"
	"bookhub/internal/kosync"
	"bookhub/internal/library"
	"bookhub/internal/logx"
	"bookhub/internal/metadata"
	"bookhub/internal/model"
	"bookhub/internal/opds"
	"bookhub/internal/sources"
	"bookhub/internal/store"
	"bookhub/internal/tasks"
	"bookhub/internal/updates"
)

var version = "0.1.0-dev" // set with -ldflags "-X main.version=…"

func main() {
	cfg, err := config.Load()
	if err != nil {
		logx.Setup("info")
		logx.Logger("main").Error("config", "err", err)
		os.Exit(1)
	}
	logx.Setup(cfg.LogLevel)
	log := logx.Logger("main")
	if len(os.Args) > 1 && os.Args[1] == "migrate-library" {
		if err := migrateLibrary(cfg, os.Args[2:]); err != nil {
			log.Error("migrate-library", "err", err)
			os.Exit(1)
		}
		return
	}
	if err := run(cfg); err != nil {
		log.Error("exit", "err", err)
		os.Exit(1)
	}
}

// migrateLibrary: bookhub migrate-library --library <id> --to-openlist <path>
// Moves a local library's files into OpenList (library.MigrateToOpenList). Stop the server first.
func migrateLibrary(cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("migrate-library", flag.ContinueOnError)
	id := fs.Int64("library", 0, "library id")
	to := fs.String("to-openlist", "", "OpenList folder, e.g. /115/书库/书籍")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *id <= 0 || *to == "" {
		fs.Usage()
		return errors.New("--library and --to-openlist are required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	database, err := db.Open(cfg.Path("bookhub.db"))
	if err != nil {
		return err
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		return err
	}
	return library.MigrateToOpenList(ctx, cfg, database, *id, *to, func(f string, a ...any) { fmt.Printf(f+"\n", a...) })
}

func run(cfg *config.Config) error {
	log := logx.Logger("main")
	for _, d := range []string{"", "covers", "cache", "staging", "inbox", "sources"} {
		if err := os.MkdirAll(cfg.Path(d), 0o755); err != nil {
			return err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.Open(cfg.Path("bookhub.db"))
	if err != nil {
		return err
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		return err
	}

	hub := tasks.NewHub(version)
	src := sources.New(sources.Deps{
		Config: cfg,
		Store:  store.NewSourceStore(database),
		DataDir: func(id string) string {
			p := cfg.Path("sources", id)
			os.MkdirAll(p, 0o700)
			return p
		},
		OnStatus: func(id string, st model.SourceStatus) {
			hub.Publish(0, model.Event{Type: "source.status", Data: map[string]any{"sourceId": id, "status": st}})
		},
		Log: logx.Logger("sources"),
	})
	meta := metadata.NewRegistry(cfg, database)
	tm := tasks.NewManager(cfg, database, hub, src)
	lib := library.NewManager(cfg, database, hub, tm, meta, covers.New(cfg.Path("covers"), database), src)
	authSvc := auth.New(database, cfg.DefaultQuota)

	srv := &api.Server{
		Version: version, StartedAt: time.Now(), Cfg: cfg, DB: database,
		Auth: authSvc, Hub: hub, Tasks: tm, Library: lib, Meta: meta, Sources: src,
		OPDS: opds.New(cfg, lib), KOSync: kosync.New(database, authSvc),
		Updates: updates.New(cfg.Path("updates"), cfg.BaseURL),
		AI:      ai.New(cfg, database),
	}

	if err := tm.Start(ctx); err != nil {
		return err
	}
	if err := lib.Start(ctx); err != nil {
		return err
	}
	defer lib.Stop()

	// Fill the recommendation lists in the background, so the first reader after a start does not wait for
	// Douban / Open Library and friends (sources.Registry.Warm).
	go src.Warm(ctx)

	// BaseContext ends long-lived requests (SSE) when the server stops.
	hs := &http.Server{Addr: cfg.Listen, Handler: srv.Router(), ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("listening", "addr", cfg.Listen, "data", cfg.DataDir, "version", version, "proxy", cfg.Proxy != "", "flaresolverr", cfg.FlareSolverrURL != "", "ai", cfg.AgentdToken != "")

	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return hs.Shutdown(shutdown)
}
