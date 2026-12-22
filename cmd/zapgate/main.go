package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sentryhttp "github.com/getsentry/sentry-go/http"

	"github.com/zapprobr/zapgate/internal/call"
	"github.com/zapprobr/zapgate/internal/config"
	"github.com/zapprobr/zapgate/internal/server"
	"github.com/zapprobr/zapgate/internal/store"
	"github.com/zapprobr/zapgate/internal/wa"
	"github.com/zapprobr/zapgate/internal/webhook"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	lvl := slog.LevelInfo
	if cfg.LogLevel == "debug" {
		lvl = slog.LevelDebug
	}
	var logHandler slog.Handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})
	// Com SENTRY_DSN setado, todo slog.Error também vira evento no
	// GlitchTip (ver sentrylog.go); sem a env, nada muda.
	sentryOn := initSentry(cfg.SentryDSN, cfg.SentryEnv)
	if sentryOn {
		defer flushSentry()
		logHandler = sentrySlogHandler{inner: logHandler}
	}
	slog.SetDefault(slog.New(logHandler))
	if sentryOn {
		slog.Info("sentry error tracking enabled")
	}

	ctx := context.Background()
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("store open (fail-fast)", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	disp := webhook.New(cfg.APIKey)
	mgr, err := wa.NewManager(st, disp, cfg.DatabaseURL, cfg.DeviceName)
	if err != nil {
		slog.Error("manager", "err", err)
		os.Exit(1)
	}
	if cfg.CallsEnabled {
		err := mgr.EnableCalls(wa.CallOptions{
			Dir:       cfg.CallsDir,
			KeepAudio: cfg.CallKeepAudio,

			MaxPerInstance: cfg.CallsMax,
			Transcriber: call.NewTranscriber(cfg.TranscriptionURL, cfg.TranscriptionAPIKey,
				cfg.TranscriptionModel, cfg.TranscriptionLanguage),
		})
		if err != nil {
			slog.Error("calls", "err", err)
			os.Exit(1)
		}
		slog.Info("calls enabled", "transcription", cfg.TranscriptionURL != "")
	}
	mgr.BootReconnect(ctx)

	// daily purge of expired media keys; ticker + done channel so the
	// goroutine exits deterministically on shutdown instead of leaking.
	purgeDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if n, err := st.PurgeOldMediaKeys(context.Background()); err != nil {
					slog.Error("purge media keys", "err", err)
				} else if n > 0 {
					slog.Info("purged media keys", "count", n)
				}
			case <-purgeDone:
				return
			}
		}
	}()

	srv := server.New(server.Deps{APIKey: cfg.APIKey, Manager: mgr, Port: cfg.Port})
	if sentryOn {
		// Panic em handler vira evento com stack trace; Repanic devolve o
		// panic pro net/http, que já responde/loga como sempre fez.
		srv.Handler = sentryhttp.New(sentryhttp.Options{Repanic: true}).Handle(srv.Handler)
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("zapgate listening", "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	// Wait for either an OS shutdown signal or a fatal server error. Either
	// way we run the same graceful shutdown sequence below (so defers,
	// webhook draining, and client disconnects always happen); we only
	// os.Exit(1) afterwards if we got here via a server error.
	fatal := false
	select {
	case <-stop:
		slog.Info("shutting down")
	case err := <-errCh:
		slog.Error("http server", "err", err)
		fatal = true
	}

	close(purgeDone)

	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	disp.Shutdown(shutCtx) // drain webhook queues (up to remaining timeout)

	// mgr.Shutdown() disconnects whatsmeow clients cleanly; bound it so a
	// stuck client can't hang the process shutdown indefinitely.
	mgrDone := make(chan struct{})
	go func() {
		mgr.Shutdown()
		close(mgrDone)
	}()
	select {
	case <-mgrDone:
	case <-time.After(10 * time.Second):
		slog.Warn("manager shutdown timed out")
	}

	slog.Info("bye")
	if fatal {
		os.Exit(1)
	}
}
