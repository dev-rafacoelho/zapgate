package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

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
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})))

	ctx := context.Background()
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("store open (fail-fast)", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	disp := webhook.New(cfg.APIKey)
	mgr, err := wa.NewManager(st, disp, cfg.DatabaseURL)
	if err != nil {
		slog.Error("manager", "err", err)
		os.Exit(1)
	}
	mgr.BootReconnect(ctx)

	// daily purge of expired media keys
	go func() {
		for {
			time.Sleep(24 * time.Hour)
			if n, err := st.PurgeOldMediaKeys(context.Background()); err != nil {
				slog.Error("purge media keys", "err", err)
			} else if n > 0 {
				slog.Info("purged media keys", "count", n)
			}
		}
	}()

	srv := server.New(server.Deps{APIKey: cfg.APIKey, Manager: mgr, Port: cfg.Port})
	go func() {
		slog.Info("zapgate listening", "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("http server", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	slog.Info("shutting down")

	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	disp.Shutdown(shutCtx) // drain webhook queues (up to remaining timeout)
	mgr.Shutdown()         // disconnect whatsmeow clients cleanly
	slog.Info("bye")
}
