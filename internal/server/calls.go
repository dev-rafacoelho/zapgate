package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
)

func callRoutes(r chi.Router, m Manager) {
	r.Post("/instances/{name}/calls", func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			To string `json:"to"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" {
			writeErr(w, 422, "invalid_body", "to is required")
			return
		}
		info, err := m.StartCall(req.Context(), chi.URLParam(req, "name"), body.To)
		if err != nil {
			mapErr(w, err)
			return
		}
		writeJSON(w, 201, info)
	})

	r.Get("/instances/{name}/calls/{id}", func(w http.ResponseWriter, req *http.Request) {
		info, err := m.GetCall(req.Context(), chi.URLParam(req, "name"), chi.URLParam(req, "id"))
		if err != nil {
			mapErr(w, err)
			return
		}
		writeJSON(w, 200, info)
	})

	action := func(path, status string, fn func(context.Context, string, string) error) {
		r.Post("/instances/{name}/calls/{id}/"+path, func(w http.ResponseWriter, req *http.Request) {
			if err := fn(req.Context(), chi.URLParam(req, "name"), chi.URLParam(req, "id")); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": status})
		})
	}
	action("answer", "answered", func(ctx context.Context, name, id string) error {
		return m.AnswerCall(ctx, name, id)
	})
	action("reject", "rejected", func(ctx context.Context, name, id string) error {
		return m.RejectCall(ctx, name, id)
	})
	action("hangup", "ended", func(ctx context.Context, name, id string) error {
		return m.HangupCall(ctx, name, id)
	})

	// Áudio ao vivo: mensagens binárias PCM s16le, mono, 16 kHz nos dois sentidos.
	r.Get("/instances/{name}/calls/{id}/audio", func(w http.ResponseWriter, req *http.Request) {
		audio, err := m.CallAudio(req.Context(), chi.URLParam(req, "name"), chi.URLParam(req, "id"))
		if err != nil {
			mapErr(w, err)
			return
		}
		conn, err := websocket.Accept(w, req, nil)
		if err != nil {
			return // Accept já respondeu
		}
		defer conn.CloseNow() //nolint:errcheck
		conn.SetReadLimit(64 << 10)
		frames, unsubscribe := audio.Listen()
		defer unsubscribe()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			defer cancel()
			for {
				typ, data, err := conn.Read(ctx)
				if err != nil {
					return
				}
				if typ == websocket.MessageBinary {
					audio.Write(data)
				}
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-audio.Done():
				conn.Close(websocket.StatusNormalClosure, "call ended") //nolint:errcheck
				return
			case f := <-frames:
				wctx, done := context.WithTimeout(ctx, 5*time.Second)
				err := conn.Write(wctx, websocket.MessageBinary, f)
				done()
				if err != nil {
					return
				}
			}
		}
	})
}
