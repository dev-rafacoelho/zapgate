package main

// Ponte slog -> Sentry/GlitchTip. Em vez de instrumentar cada ponto de falha
// um a um, espelha TODO registro de nível Error do logger padrão como evento
// — o código já loga falhas consistentemente via slog.Error (envio, conexão,
// webhook), então isso dá cobertura completa de graça e novos slog.Error
// entram no rastreamento sozinhos. A mensagem do record vira o título do
// evento (é estática nos call sites, então o agrupamento do Sentry funciona);
// os attrs viram Extra.

import (
	"context"
	"log/slog"
	"time"

	"github.com/getsentry/sentry-go"
)

type sentrySlogHandler struct {
	inner slog.Handler
}

func (h sentrySlogHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h sentrySlogHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelError {
		event := sentry.NewEvent()
		event.Level = sentry.LevelError
		event.Message = r.Message
		// v0.48 não tem mais Event.Extra — os attrs do record vão num
		// Context próprio, que o GlitchTip mostra como seção "log attrs".
		attrs := sentry.Context{}
		r.Attrs(func(a slog.Attr) bool {
			attrs[a.Key] = a.Value.String()
			return true
		})
		if len(attrs) > 0 {
			event.Contexts = map[string]sentry.Context{"log attrs": attrs}
		}
		sentry.CaptureEvent(event)
	}
	return h.inner.Handle(ctx, r)
}

func (h sentrySlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return sentrySlogHandler{inner: h.inner.WithAttrs(attrs)}
}

func (h sentrySlogHandler) WithGroup(name string) slog.Handler {
	return sentrySlogHandler{inner: h.inner.WithGroup(name)}
}

// initSentry liga o rastreamento quando há DSN. Devolve true para o main
// saber se deve embrulhar o logger/HTTP e dar flush no shutdown.
func initSentry(dsn, environment string) bool {
	if dsn == "" {
		return false
	}
	err := sentry.Init(sentry.ClientOptions{
		Dsn:         dsn,
		Environment: environment,
	})
	if err != nil {
		slog.Warn("sentry init failed", "err", err)
		return false
	}
	return true
}

func flushSentry() {
	sentry.Flush(3 * time.Second)
}
