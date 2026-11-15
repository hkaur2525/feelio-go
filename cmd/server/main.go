// Command server runs the Feelio API, WebSocket and static frontend server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hkaur2525/feelio/frontend"
	"github.com/hkaur2525/feelio/internal/api"
	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/config"
	"github.com/hkaur2525/feelio/internal/db"
	"github.com/hkaur2525/feelio/internal/live"
	"github.com/hkaur2525/feelio/internal/logging"
	"github.com/hkaur2525/feelio/internal/memory/insights"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/realtime"
	"github.com/hkaur2525/feelio/internal/server"
	"github.com/hkaur2525/feelio/internal/store"
	"github.com/hkaur2525/feelio/internal/web"
)

// unavailableSummarizer is used when no summary model is configured: calls are
// still saved, and their summary is marked failed so it can be retried later.
type unavailableSummarizer struct{}

func (unavailableSummarizer) Summarize(context.Context, live.SummaryInput) (json.RawMessage, error) {
	return nil, errors.New("no summary model configured")
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run() error {
	if err := loadDotEnv(); err != nil {
		return err
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "migrate":
			// Migrations only need database settings, not the JWT secret etc.
			return runMigrate(config.LoadMigration(os.Getenv), os.Args[2:])
		case "serve", "kg":
		default:
			return fmt.Errorf("unknown command %q (use: serve | migrate up|down [n]|version|force N | kg status|enqueue|ingest)", os.Args[1])
		}
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	log := logging.New(os.Stdout, cfg.LogLevel)
	slog.SetDefault(log)
	log.Info("starting feelio", "config", cfg)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	pool, err := db.Connect(ctx, log, db.Options{URL: cfg.DatabaseURL, SimpleProtocol: cfg.DatabaseSimpleProtocol})
	if err != nil {
		return err
	}
	defer pool.Close()
	if len(os.Args) > 1 && os.Args[1] == "kg" {
		return runKG(ctx, cfg, pool, log, os.Args[2:])
	}
	queries := store.New(pool)

	// The knowledge-graph memory feature is off unless KG_ENABLED=true; with it
	// off, kgRT stays nil and nothing below changes behaviour.
	kgRT, err := buildKG(cfg, pool, log, false)
	if err != nil {
		return fmt.Errorf("knowledge graph: %w", err)
	}
	var kgAPI live.KnowledgeGraph // an interface holding a nil pointer would not be nil
	if kgRT != nil {
		kgAPI = kgRT
	}

	tokens := auth.NewTokens(cfg.JWTSecret)
	profileCfg := profile.MustLoad()
	apiHandler := api.New(queries, tokens, log, cfg.IsProduction()).WithFamily(queries, profileCfg)
	apiHandler.LiveVoice = cfg.ActiveVoice()
	if kgRT != nil {
		apiHandler.WithInsights(insights.New(pool))
	}

	// Calls need the Gemini key. Without it the rest of the app still runs.
	// appCtx outlives the signal context so calls can be drained gracefully on SIGTERM.
	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()
	var (
		mgr    *live.Manager
		wsHand http.Handler
	)
	switch {
	case cfg.IsRealtime():
		// Browser WebRTC straight to OpenAI / Azure OpenAI. The server mints tokens
		// and runs the same finalise + summary + memory pipeline on the transcript the
		// browser reports. Summaries still use Gemini when a key is available.
		minter, err := realtime.New(cfg.LiveProvider, cfg.Realtime, nil)
		if err != nil {
			return err
		}
		var summarizer live.Summarizer = unavailableSummarizer{}
		if cfg.GeminiAPIKey == "" {
			log.Warn("GEMINI_API_KEY is not set: call summaries are disabled")
		} else if summarizer, err = live.NewGeminiSummarizer(appCtx, cfg.GeminiAPIKey, append([]string{cfg.SummaryModel}, cfg.SummaryFallbackModels...)); err != nil {
			return err
		}
		// No Client: the Manager is only used to finalise calls, summarise and sweep.
		mgr = live.NewManager(appCtx, live.Deps{
			Store: queries, Summarizer: summarizer, Profile: profileCfg, Log: log,
			Opts: live.Options{MaxConcurrent: cfg.MaxConcurrentCalls, MaxCallDuration: cfg.MaxCallDuration},
			KG:   kgAPI,
		})
		apiHandler.WithCalls(queries, mgr, minter.ModelLabel()).WithRealtime(api.RealtimeService{
			Minter:    minter,
			Prep:      live.RealtimePreparer{Loader: live.DBLoader{Store: queries, KG: kgAPI, Log: log}, Profile: profileCfg},
			Runtime:   mgr,
			SecretTTL: cfg.Realtime.SecretTTL,
			MaxCall:   cfg.MaxCallDuration,
		})
		go mgr.RunSweeper(appCtx, time.Minute)
		log.Info("realtime voice provider enabled", "provider", cfg.LiveProvider, "model", cfg.Realtime.Model)
	case cfg.GeminiAPIKey == "":
		log.Warn("GEMINI_API_KEY is not set: voice calls are disabled")
	default:
		liveClient, err := live.NewGeminiClient(appCtx, cfg.GeminiAPIKey, cfg.LiveModel, cfg.LiveVoice)
		if err != nil {
			return err
		}
		summarizer, err := live.NewGeminiSummarizer(appCtx, cfg.GeminiAPIKey, append([]string{cfg.SummaryModel}, cfg.SummaryFallbackModels...))
		if err != nil {
			return err
		}
		mgr = live.NewManager(appCtx, live.Deps{
			Client: liveClient, Store: queries, Summarizer: summarizer, Profile: profileCfg, Log: log,
			Opts: live.Options{MaxConcurrent: cfg.MaxConcurrentCalls, MaxCallDuration: cfg.MaxCallDuration},
			KG:   kgAPI,
		})
		apiHandler.WithCalls(queries, mgr, cfg.LiveModel)
		wsHand = &live.Handler{Mgr: mgr, Tokens: tokens, Loader: live.DBLoader{Store: queries, KG: kgAPI, Log: log}, AllowedOrigins: cfg.AllowedOrigins, Log: log}
		go mgr.RunSweeper(appCtx, time.Minute)
	}

	// The extraction worker runs in this process (like the summary sweeper, it
	// needs CPU between requests: Cloud Run runs with CPU always allocated).
	workerDone := make(chan struct{})
	if kgRT != nil {
		go func() { defer close(workerDone); kgRT.Worker.Run(appCtx) }()
	} else {
		close(workerDone)
	}

	srv := &http.Server{
		Addr: ":" + cfg.Port,
		Handler: server.New(server.Deps{
			Config:   cfg,
			Log:      log,
			API:      apiHandler.Routes(nil),
			WS:       wsHand,
			Site:     frontend.Dist(),
			Security: web.SecurityOptions{CSP: web.CSPMode(cfg.CSPMode), HSTS: cfg.IsProduction(), ConnectOrigins: connectOrigins(cfg)},
			Ready: func() error {
				c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				return pool.Ping(c)
			},
		}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No Read/WriteTimeout: WebSocket calls are long-lived.
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutdown signal received")
	}

	// Cloud Run allows ~10 s after SIGTERM: first checkpoint active calls and tell
	// browsers to reconnect (close code 1012), then stop the HTTP server.
	if mgr != nil {
		drainCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		if err := mgr.Shutdown(drainCtx); err != nil {
			log.Warn("some calls did not drain in time", "error", err)
		}
		cancel()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	appCancel()
	select { // let a running extraction step finish; unfinished jobs are re-queued on the next start
	case <-workerDone:
	case <-time.After(2 * time.Second):
	}
	return err
}

// connectOrigins lists extra origins the page may connect to: the WebRTC provider
// the browser talks to directly in realtime modes.
func connectOrigins(cfg *config.Config) []string {
	if o := cfg.RealtimeOrigin(); o != "" {
		return []string{o}
	}
	return nil
}
