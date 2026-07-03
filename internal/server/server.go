package server

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// Manager is defined fully in Task 9; nil is allowed until then.
type Manager interface {
	Health() (connected, total int)
}

type Deps struct {
	APIKey  string
	Manager Manager
	Port    string
}

func New(d Deps) *http.Server {
	r := chi.NewRouter()
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		connected, total := 0, 0
		if d.Manager != nil {
			connected, total = d.Manager.Health()
		}
		writeJSON(w, 200, map[string]any{
			"status":    "ok",
			"instances": map[string]int{"connected": connected, "total": total},
		})
	})
	return &http.Server{Addr: ":" + d.Port, Handler: r}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}
