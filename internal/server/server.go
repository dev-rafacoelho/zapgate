package server

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zapprobr/zapgate/internal/media"
	"github.com/zapprobr/zapgate/internal/model"
)

// Manager is the full surface the HTTP server needs from a WhatsApp session
// manager (implemented by *wa.Manager).
type Manager interface {
	Health() (connected, total int)
	Create(ctx context.Context, name, webhookURL string) (model.Instance, error)
	List(ctx context.Context) ([]model.Instance, error)
	Get(ctx context.Context, name string) (model.Instance, error)
	QR(ctx context.Context, name string) (string, []byte, error)
	Logout(ctx context.Context, name string) error
	Delete(ctx context.Context, name string) error
	SetWebhook(ctx context.Context, name, url string) error
	Connect(ctx context.Context, name string) error
	ResyncLabels(ctx context.Context, name string) error
	RecoverLabels(ctx context.Context, name string) error
	SetLabel(ctx context.Context, name, labelID, labelName string, color int, deleted bool) error
	SetChatLabel(ctx context.Context, name, chatJID, labelID string, labeled bool) error
	SetChatArchive(ctx context.Context, name, chatJID string, archived bool) error
	ResyncArchive(ctx context.Context, name string) error
	SendText(ctx context.Context, name, to, text, quotedID string, linkPreview bool) (model.SendResult, error)
	SendMedia(ctx context.Context, name, to, mediaType, mimeType, caption, fileName string, data []byte) (model.SendResult, error)
	SendAudio(ctx context.Context, name, to string, data []byte) (model.SendResult, error)
	SendSticker(ctx context.Context, name, to string, data []byte) (model.SendResult, error)
	Media(ctx context.Context, name, messageID string) ([]byte, string, string, error)
	SendReaction(ctx context.Context, name, to, messageId string, fromMe bool, participant, emoji string) (model.SendResult, error)
	RevokeMessage(ctx context.Context, name, to, messageId string, fromMe bool, participant string) (model.SendResult, error)
	EditMessage(ctx context.Context, name, to, messageId, text string) (model.SendResult, error)
	SendContact(ctx context.Context, name, to, contactName, contactPhone string) (model.SendResult, error)
	SendPresence(ctx context.Context, name, to, state string) error
	MarkRead(ctx context.Context, name, to string, messageIds []string, participant string) error
	ProfilePicture(ctx context.Context, name, jid string) (model.ProfilePicture, error)
	Contacts(ctx context.Context, name string) ([]model.Contact, error)
	CheckNumber(ctx context.Context, name, number string) (model.NumberCheck, error)
	Groups(ctx context.Context, name string) ([]model.Group, error)
	GroupInfo(ctx context.Context, name, jid string) (model.Group, error)
	StartCall(ctx context.Context, name, to string) (model.CallInfo, error)
	GetCall(ctx context.Context, name, id string) (model.CallInfo, error)
	AnswerCall(ctx context.Context, name, id string) error
	RejectCall(ctx context.Context, name, id string) error
	HangupCall(ctx context.Context, name, id string) error
	CallAudio(ctx context.Context, name, id string) (model.CallAudio, error)
}

type Deps struct {
	APIKey  string
	Manager Manager
	Port    string
}

// Teto de corpo: precisa comportar o MAIOR upload que o backend aceita
// (50 MB de mídia) DEPOIS da inflação do base64 (~4/3 + envelope JSON).
// 64 MB cortava um PDF de ~48+ MB no meio e o decode falhava com o 422
// genérico "to and mediaType are required" — o corpo truncado nem parseava.
const maxBody = 96 << 20 // 96 MB (50 MB de mídia em base64, com folga)

// recoverer: um panic dentro de um handler fechava a conexão sem resposta —
// o proxy devolvia um 502 opaco (página HTML do EasyPanel) e o stack só
// existia no log do container. Aqui o panic vira 500 JSON com a mensagem
// (o backend guarda em wa_label_outbox.last_error, dá pra ler do banco) e
// slog.Error com o stack (sobe pro GlitchTip via sentrySlogHandler).
// http.ErrAbortHandler é o único panic "de protocolo" e segue o contrato.
func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				slog.Error("panic no handler", "method", req.Method, "path", req.URL.Path,
					"panic", fmt.Sprint(rec), "stack", string(debug.Stack()))
				writeErr(w, 500, "panic", fmt.Sprintf("panic: %v", rec))
			}
		}()
		next.ServeHTTP(w, req)
	})
}

func New(d Deps) *http.Server {
	r := chi.NewRouter()
	r.Use(recoverer)

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		connected, total := 0, 0
		if d.Manager != nil {
			connected, total = d.Manager.Health()
		}
		writeJSON(w, 200, map[string]any{"status": "ok", "version": Version,
			"instances": map[string]int{"connected": connected, "total": total}})
	})

	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if subtle.ConstantTimeCompare([]byte(req.Header.Get("X-Api-Key")), []byte(d.APIKey)) != 1 {
					writeErr(w, 401, "unauthorized", "missing or invalid X-Api-Key")
					return
				}
				req.Body = http.MaxBytesReader(w, req.Body, maxBody)
				next.ServeHTTP(w, req)
			})
		})

		callRoutes(r, d.Manager)

		r.Post("/instances", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				Name       string `json:"name"`
				WebhookURL string `json:"webhookUrl"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Name == "" || body.WebhookURL == "" {
				writeErr(w, 422, "invalid_body", "name and webhookUrl are required")
				return
			}
			if !validWebhookURL(body.WebhookURL) {
				writeErr(w, 422, "invalid_body", "webhookUrl must be a valid http(s) URL")
				return
			}
			inst, err := d.Manager.Create(req.Context(), body.Name, body.WebhookURL)
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 201, inst)
		})

		r.Get("/instances", func(w http.ResponseWriter, req *http.Request) {
			list, err := d.Manager.List(req.Context())
			if err != nil {
				mapErr(w, err)
				return
			}
			if list == nil {
				list = []model.Instance{}
			}
			writeJSON(w, 200, list)
		})

		r.Get("/instances/{name}", func(w http.ResponseWriter, req *http.Request) {
			inst, err := d.Manager.Get(req.Context(), chi.URLParam(req, "name"))
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, inst)
		})

		r.Get("/instances/{name}/qr", func(w http.ResponseWriter, req *http.Request) {
			qr, png, err := d.Manager.QR(req.Context(), chi.URLParam(req, "name"))
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, model.QRData{QR: qr, PNG: base64.StdEncoding.EncodeToString(png)})
		})

		r.Post("/instances/{name}/logout", func(w http.ResponseWriter, req *http.Request) {
			if err := d.Manager.Logout(req.Context(), chi.URLParam(req, "name")); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "logged_out"})
		})

		r.Delete("/instances/{name}", func(w http.ResponseWriter, req *http.Request) {
			if err := d.Manager.Delete(req.Context(), chi.URLParam(req, "name")); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "deleted"})
		})

		r.Patch("/instances/{name}/webhook", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				WebhookURL string `json:"webhookUrl"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.WebhookURL == "" {
				writeErr(w, 422, "invalid_body", "webhookUrl is required")
				return
			}
			if !validWebhookURL(body.WebhookURL) {
				writeErr(w, 422, "invalid_body", "webhookUrl must be a valid http(s) URL")
				return
			}
			if err := d.Manager.SetWebhook(req.Context(), chi.URLParam(req, "name"), body.WebhookURL); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "updated"})
		})

		r.Post("/instances/{name}/connect", func(w http.ResponseWriter, req *http.Request) {
			if err := d.Manager.Connect(req.Context(), chi.URLParam(req, "name")); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "connecting"})
		})

		// Força um full re-sync da coleção de app-state onde ficam as etiquetas
		// (regular), reemitindo label.edit/chat.label para o backend materializar.
		// Necessário para números JÁ conectados, cujo reconnect faz só sync
		// incremental e não reemite o catálogo. Conexões novas já se resolvem
		// sozinhas via EmitAppStateEventsOnFullSync no full sync inicial.
		r.Post("/instances/{name}/labels/resync", func(w http.ResponseWriter, req *http.Request) {
			if err := d.Manager.ResyncLabels(req.Context(), chi.URLParam(req, "name")); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "resyncing"})
		})

		// Recuperação fatal da coleção de etiquetas: pede ao celular um
		// snapshot íntegro (ver wa.Manager.RecoverLabels). Assíncrono — a
		// resposta chega como mensagem peer e é aplicada pelo whatsmeow.
		r.Post("/instances/{name}/labels/recover", func(w http.ResponseWriter, req *http.Request) {
			if err := d.Manager.RecoverLabels(req.Context(), chi.URLParam(req, "name")); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 202, map[string]string{"status": "requested"})
		})
		r.Post("/instances/{name}/labels", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				LabelID string `json:"labelId"`
				Name    string `json:"name"`
				Color   int    `json:"color"`
				Deleted bool   `json:"deleted"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.LabelID == "" {
				writeErr(w, 422, "invalid_body", "labelId is required")
				return
			}
			if err := d.Manager.SetLabel(req.Context(), chi.URLParam(req, "name"), body.LabelID, body.Name, body.Color, body.Deleted); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "ok"})
		})

		r.Post("/instances/{name}/labels/chat", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				ChatJID string `json:"chatJid"`
				LabelID string `json:"labelId"`
				Labeled bool   `json:"labeled"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.ChatJID == "" || body.LabelID == "" {
				writeErr(w, 422, "invalid_body", "chatJid and labelId are required")
				return
			}
			if err := d.Manager.SetChatLabel(req.Context(), chi.URLParam(req, "name"), body.ChatJID, body.LabelID, body.Labeled); err != nil {
				if errors.Is(err, model.ErrBadRequest) {
					writeErr(w, 422, "invalid_body", "invalid chatJid")
					return
				}
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "ok"})
		})

		// Reemite o arquivamento de todos os chats (coleção regular_low) como
		// eventos "chat.archive" — o backend chama ao conectar.
		r.Post("/instances/{name}/chats/archive/resync", func(w http.ResponseWriter, req *http.Request) {
			if err := d.Manager.ResyncArchive(req.Context(), chi.URLParam(req, "name")); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "resyncing"})
		})

		r.Post("/instances/{name}/chats/archive", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				ChatJID  string `json:"chatJid"`
				Archived bool   `json:"archived"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.ChatJID == "" {
				writeErr(w, 422, "invalid_body", "chatJid is required")
				return
			}
			if err := d.Manager.SetChatArchive(req.Context(), chi.URLParam(req, "name"), body.ChatJID, body.Archived); err != nil {
				if errors.Is(err, model.ErrBadRequest) {
					writeErr(w, 422, "invalid_body", "invalid chatJid")
					return
				}
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "ok"})
		})

		r.Post("/instances/{name}/messages/text", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To       string `json:"to"`
				Text     string `json:"text"`
				QuotedID string `json:"quotedId"`
				// Cartão de link preview (título/descrição/miniatura) quando o
				// texto contém URL — ligado por padrão; false desliga. Ponteiro
				// para distinguir "ausente" (default true) de "false" explícito.
				LinkPreview *bool `json:"linkPreview"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" || body.Text == "" {
				writeErr(w, 422, "invalid_body", "to and text are required")
				return
			}
			preview := body.LinkPreview == nil || *body.LinkPreview
			res, err := d.Manager.SendText(req.Context(), chi.URLParam(req, "name"), body.To, body.Text, body.QuotedID, preview)
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, res)
		})

		r.Post("/instances/{name}/messages/media", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To        string `json:"to"`
				MediaType string `json:"mediaType"`
				Base64    string `json:"base64"`
				URL       string `json:"url"`
				Caption   string `json:"caption"`
				FileName  string `json:"fileName"`
				MimeType  string `json:"mimeType"`
			}
			// Decode e validação SEPARADOS: um corpo truncado pelo maxBody
			// falha no decode, e responder "to and mediaType are required"
			// mandava quem debugava para o campo errado.
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				writeErr(w, 422, "invalid_body", "malformed or truncated JSON body (too large?): "+err.Error())
				return
			}
			if body.To == "" || body.MediaType == "" {
				writeErr(w, 422, "invalid_body", "to and mediaType are required")
				return
			}
			data, errCode, errMsg := loadPayload(body.Base64, body.URL)
			if errCode != "" {
				writeErr(w, 422, errCode, errMsg)
				return
			}
			mime := body.MimeType
			if mime == "" {
				mime = http.DetectContentType(data)
			}
			res, err := d.Manager.SendMedia(req.Context(), chi.URLParam(req, "name"), body.To,
				body.MediaType, mime, body.Caption, body.FileName, data)
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, res)
		})

		r.Post("/instances/{name}/messages/audio", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To     string `json:"to"`
				Base64 string `json:"base64"`
				URL    string `json:"url"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" {
				writeErr(w, 422, "invalid_body", "to is required")
				return
			}
			data, errCode, errMsg := loadPayload(body.Base64, body.URL)
			if errCode != "" {
				writeErr(w, 422, errCode, errMsg)
				return
			}
			ogg, err := media.ConvertToOpus(req.Context(), data)
			if err != nil {
				mapErr(w, err)
				return
			}
			res, err := d.Manager.SendAudio(req.Context(), chi.URLParam(req, "name"), body.To, ogg)
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, res)
		})

		r.Post("/instances/{name}/messages/sticker", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To     string `json:"to"`
				Base64 string `json:"base64"`
				URL    string `json:"url"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" {
				writeErr(w, 422, "invalid_body", "to is required")
				return
			}
			data, errCode, errMsg := loadPayload(body.Base64, body.URL)
			if errCode != "" {
				writeErr(w, 422, errCode, errMsg)
				return
			}
			res, err := d.Manager.SendSticker(req.Context(), chi.URLParam(req, "name"), body.To, data)
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, res)
		})

		r.Get("/instances/{name}/messages/{messageId}/media", func(w http.ResponseWriter, req *http.Request) {
			data, mime, fileName, err := d.Manager.Media(req.Context(),
				chi.URLParam(req, "name"), chi.URLParam(req, "messageId"))
			if err != nil {
				mapErr(w, err)
				return
			}
			w.Header().Set("Content-Type", mime)
			if fileName != "" {
				w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fileName))
			}
			w.WriteHeader(200)
			_, _ = w.Write(data)
		})

		r.Post("/instances/{name}/messages/reaction", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To          string `json:"to"`
				MessageID   string `json:"messageId"`
				FromMe      bool   `json:"fromMe"`
				Participant string `json:"participant"`
				Emoji       string `json:"emoji"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" || body.MessageID == "" {
				writeErr(w, 422, "invalid_body", "to and messageId are required")
				return
			}
			res, err := d.Manager.SendReaction(req.Context(), chi.URLParam(req, "name"),
				body.To, body.MessageID, body.FromMe, body.Participant, body.Emoji)
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, res)
		})

		r.Post("/instances/{name}/messages/{messageId}/revoke", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To          string `json:"to"`
				FromMe      bool   `json:"fromMe"`
				Participant string `json:"participant"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" {
				writeErr(w, 422, "invalid_body", "to is required")
				return
			}
			res, err := d.Manager.RevokeMessage(req.Context(), chi.URLParam(req, "name"),
				body.To, chi.URLParam(req, "messageId"), body.FromMe, body.Participant)
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, res)
		})

		r.Patch("/instances/{name}/messages/{messageId}", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To   string `json:"to"`
				Text string `json:"text"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" || body.Text == "" {
				writeErr(w, 422, "invalid_body", "to and text are required")
				return
			}
			res, err := d.Manager.EditMessage(req.Context(), chi.URLParam(req, "name"),
				body.To, chi.URLParam(req, "messageId"), body.Text)
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, res)
		})

		r.Post("/instances/{name}/messages/contact", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To           string `json:"to"`
				ContactName  string `json:"contactName"`
				ContactPhone string `json:"contactPhone"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil ||
				body.To == "" || body.ContactName == "" || body.ContactPhone == "" {
				writeErr(w, 422, "invalid_body", "to, contactName and contactPhone are required")
				return
			}
			res, err := d.Manager.SendContact(req.Context(), chi.URLParam(req, "name"),
				body.To, body.ContactName, body.ContactPhone)
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, res)
		})

		r.Post("/instances/{name}/presence", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To    string `json:"to"`
				State string `json:"state"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.State == "" {
				writeErr(w, 422, "invalid_body", "state is required")
				return
			}
			switch body.State {
			case "composing", "recording", "paused":
				if body.To == "" {
					writeErr(w, 422, "invalid_body", "to is required for this state")
					return
				}
			}
			if err := d.Manager.SendPresence(req.Context(), chi.URLParam(req, "name"), body.To, body.State); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "sent"})
		})

		r.Post("/instances/{name}/messages/read", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To          string   `json:"to"`
				MessageIds  []string `json:"messageIds"`
				Participant string   `json:"participant"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" || len(body.MessageIds) == 0 {
				writeErr(w, 422, "invalid_body", "to and messageIds are required")
				return
			}
			if err := d.Manager.MarkRead(req.Context(), chi.URLParam(req, "name"), body.To, body.MessageIds, body.Participant); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "read"})
		})

		r.Get("/instances/{name}/contacts/{jid}/picture", func(w http.ResponseWriter, req *http.Request) {
			pic, err := d.Manager.ProfilePicture(req.Context(), chi.URLParam(req, "name"), chi.URLParam(req, "jid"))
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, pic)
		})

		r.Get("/instances/{name}/contacts", func(w http.ResponseWriter, req *http.Request) {
			list, err := d.Manager.Contacts(req.Context(), chi.URLParam(req, "name"))
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, list)
		})

		r.Get("/instances/{name}/check/{number}", func(w http.ResponseWriter, req *http.Request) {
			res, err := d.Manager.CheckNumber(req.Context(), chi.URLParam(req, "name"), chi.URLParam(req, "number"))
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, res)
		})

		r.Get("/instances/{name}/groups", func(w http.ResponseWriter, req *http.Request) {
			list, err := d.Manager.Groups(req.Context(), chi.URLParam(req, "name"))
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, list)
		})

		r.Get("/instances/{name}/groups/{jid}", func(w http.ResponseWriter, req *http.Request) {
			g, err := d.Manager.GroupInfo(req.Context(), chi.URLParam(req, "name"), chi.URLParam(req, "jid"))
			if err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, g)
		})
	})

	return &http.Server{Addr: ":" + d.Port, Handler: r}
}

// validWebhookURL reports whether s parses as an absolute http(s) URL.
func validWebhookURL(s string) bool {
	u, err := url.ParseRequestURI(s)
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// mediaFetchClient bounds how long the server waits on a caller-supplied
// media URL before giving up, so a slow/unresponsive host can't hang a
// request indefinitely.
var mediaFetchClient = &http.Client{Timeout: 30 * time.Second}

// loadPayload resolves exactly-one-of base64|url into raw bytes.
func loadPayload(b64, url string) (data []byte, errCode, errMsg string) {
	switch {
	case b64 != "" && url != "":
		return nil, "invalid_body", "provide exactly one of base64 or url"
	case b64 != "":
		d, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, "invalid_base64", err.Error()
		}
		return d, "", ""
	case url != "":
		resp, err := mediaFetchClient.Get(url)
		if err != nil {
			return nil, "url_fetch_failed", err.Error()
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, "url_fetch_failed", fmt.Sprintf("status %d", resp.StatusCode)
		}
		d, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		if err != nil {
			return nil, "url_fetch_failed", err.Error()
		}
		return d, "", ""
	default:
		return nil, "invalid_body", "provide base64 or url"
	}
}

func mapErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeErr(w, 404, "not_found", err.Error())
	case errors.Is(err, model.ErrAlreadyExists):
		writeErr(w, 409, "instance_already_exists", err.Error())
	case errors.Is(err, model.ErrNotConnected):
		writeErr(w, 409, "instance_not_connected", err.Error())
	case errors.Is(err, model.ErrCallsDisabled):
		writeErr(w, 409, "calls_disabled", err.Error())
	case errors.Is(err, model.ErrCallBusy):
		writeErr(w, 409, "call_busy", err.Error())
	case errors.Is(err, model.ErrNoQR):
		writeErr(w, 404, "no_qr_pending", err.Error())
	case errors.Is(err, model.ErrAudioConversion):
		writeErr(w, 422, "audio_conversion_failed", err.Error())
	case errors.Is(err, model.ErrBadRequest):
		writeErr(w, 422, "invalid_body", err.Error())
	default:
		// 500, não 502: o proxy do EasyPanel substitui respostas 502/503 pela
		// página HTML dele e ENGOLE a mensagem — foi assim que um "mismatching
		// LTHash" do app-state ficou invisível por dias. 500 passa intacto.
		writeErr(w, 500, "upstream_error", err.Error())
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}
