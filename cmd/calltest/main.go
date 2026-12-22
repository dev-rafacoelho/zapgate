// Comando calltest serve uma página local para testar ligações no zapgate.
// Ele repassa as chamadas com o X-Api-Key, que o navegador não consegue
// enviar num WebSocket, e guarda os webhooks de ligação para a página.
// Só para desenvolvimento.
package main

import (
	_ "embed"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sync"
)

//go:embed index.html
var page []byte

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	addr := env("CALLTEST_ADDR", "127.0.0.1:8090")
	target, err := url.Parse(env("ZAPGATE_URL", "http://127.0.0.1:8080"))
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("abra http://%s", addr)
	log.Fatal(http.ListenAndServe(addr, handler(addr, target, env("API_KEY", "dev"))))
}

func handler(addr string, target *url.URL, apiKey string) http.Handler {
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Header.Set("X-Api-Key", apiKey)
		r.Out.Header.Del("Origin") // a origem já foi conferida abaixo
	}}
	var (
		mu     sync.Mutex
		events []json.RawMessage
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page) //nolint:errcheck
	})
	mux.HandleFunc("POST /webhook", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != apiKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		var evt struct {
			Event string `json:"event"`
		}
		// Só os eventos de ligação: mensagens não interessam aqui.
		if err == nil && json.Unmarshal(body, &evt) == nil && len(evt.Event) > 5 && evt.Event[:5] == "call." {
			mu.Lock()
			events = append(events, body)
			if len(events) > 50 {
				events = events[1:]
			}
			mu.Unlock()
		}
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(events) //nolint:errcheck
	})
	mux.Handle("/instances", proxy)
	mux.Handle("/instances/", proxy)

	// Como o proxy acrescenta a chave, nenhum outro site pode usá-lo.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		// O webhook vem do zapgate, sem Origin, e é autenticado pela chave.
		if r.Host != addr || (origin != "" && origin != "http://"+addr) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
