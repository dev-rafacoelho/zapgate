package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/zapprobr/zapgate/internal/model"
)

type fakeManager struct{ instances map[string]model.Instance }

func (f *fakeManager) Health() (int, int) { return 0, len(f.instances) }
func (f *fakeManager) Create(_ context.Context, name, url string) (model.Instance, error) {
	if _, ok := f.instances[name]; ok {
		return model.Instance{}, model.ErrAlreadyExists
	}
	inst := model.Instance{Name: name, WebhookURL: url, Status: model.StatusConnecting}
	f.instances[name] = inst
	return inst, nil
}
func (f *fakeManager) List(context.Context) ([]model.Instance, error) { return nil, nil }
func (f *fakeManager) Get(_ context.Context, name string) (model.Instance, error) {
	inst, ok := f.instances[name]
	if !ok {
		return inst, model.ErrNotFound
	}
	return inst, nil
}
func (f *fakeManager) QR(context.Context, string) (string, []byte, error) {
	return "", nil, model.ErrNoQR
}
func (f *fakeManager) Logout(_ context.Context, name string) error {
	if name == "ghost" {
		return model.ErrNotFound
	}
	return nil
}
func (f *fakeManager) Delete(context.Context, string) error             { return nil }
func (f *fakeManager) SetWebhook(context.Context, string, string) error { return nil }
func (f *fakeManager) Connect(_ context.Context, name string) error {
	if _, ok := f.instances[name]; !ok {
		return model.ErrNotFound
	}
	return nil
}
func (f *fakeManager) SendText(_ context.Context, name, to, text, q string, _ bool) (model.SendResult, error) {
	if name == "off" {
		return model.SendResult{}, model.ErrNotConnected
	}
	return model.SendResult{ID: "SENT1", Timestamp: 42}, nil
}
func (f *fakeManager) SendMedia(_ context.Context, name, to, mt, mime, cap, fn string, data []byte) (model.SendResult, error) {
	return model.SendResult{ID: "M1", Timestamp: 42}, nil
}
func (f *fakeManager) SendAudio(_ context.Context, name, to string, data []byte) (model.SendResult, error) {
	return model.SendResult{ID: "A1", Timestamp: 42}, nil
}
func (f *fakeManager) SendSticker(_ context.Context, name, to string, data []byte) (model.SendResult, error) {
	return model.SendResult{ID: "STK1", Timestamp: 42}, nil
}
func (f *fakeManager) Media(_ context.Context, name, id string) ([]byte, string, string, error) {
	if id == "gone" {
		return nil, "", "", model.ErrNotFound
	}
	return []byte("bytes"), "image/jpeg", "f.jpg", nil
}
func (f *fakeManager) SendReaction(_ context.Context, name, to, messageId string, fromMe bool, participant, emoji string) (model.SendResult, error) {
	if name == "off" {
		return model.SendResult{}, model.ErrNotConnected
	}
	return model.SendResult{ID: "REACT1", Timestamp: 42}, nil
}
func (f *fakeManager) RevokeMessage(_ context.Context, name, to, messageId string, fromMe bool, participant string) (model.SendResult, error) {
	if name == "off" {
		return model.SendResult{}, model.ErrNotConnected
	}
	return model.SendResult{ID: "REVOKE1", Timestamp: 42}, nil
}
func (f *fakeManager) EditMessage(_ context.Context, name, to, messageId, text string) (model.SendResult, error) {
	if name == "off" {
		return model.SendResult{}, model.ErrNotConnected
	}
	return model.SendResult{ID: "EDIT1", Timestamp: 42}, nil
}
func (f *fakeManager) SendContact(_ context.Context, name, to, contactName, contactPhone string) (model.SendResult, error) {
	if name == "off" {
		return model.SendResult{}, model.ErrNotConnected
	}
	return model.SendResult{ID: "CONTACT1", Timestamp: 42}, nil
}
func (f *fakeManager) SendPresence(_ context.Context, name, to, state string) error {
	if name == "off" {
		return model.ErrNotConnected
	}
	if state == "bogus" {
		return model.ErrBadRequest
	}
	return nil
}
func (f *fakeManager) MarkRead(_ context.Context, name, to string, messageIds []string, participant string) error {
	if name == "off" {
		return model.ErrNotConnected
	}
	return nil
}
func (f *fakeManager) ProfilePicture(_ context.Context, name, jid string) (model.ProfilePicture, error) {
	if jid == "nopic" {
		return model.ProfilePicture{}, model.ErrNotFound
	}
	return model.ProfilePicture{URL: "https://example.com/pic.jpg", ID: "PIC1"}, nil
}
func (f *fakeManager) Contacts(_ context.Context, name string) ([]model.Contact, error) {
	return []model.Contact{{JID: "5511999999999@s.whatsapp.net", FullName: "Jane Doe"}}, nil
}
func (f *fakeManager) CheckNumber(_ context.Context, name, number string) (model.NumberCheck, error) {
	if number == "000" {
		return model.NumberCheck{Query: number, Exists: false}, nil
	}
	return model.NumberCheck{Query: number, Exists: true, JID: number + "@s.whatsapp.net"}, nil
}
func (f *fakeManager) Groups(_ context.Context, name string) ([]model.Group, error) {
	return []model.Group{{
		JID:  "123456@g.us",
		Name: "Familia",
		Participants: []model.GroupParticipant{
			{JID: "5511999999999@s.whatsapp.net", IsAdmin: true},
		},
	}}, nil
}
func (f *fakeManager) RecoverLabels(_ context.Context, name string) error { return nil }

func (f *fakeManager) ResyncLabels(_ context.Context, name string) error {
	if name == "ghost" {
		return model.ErrNotFound
	}
	if name == "off" {
		return model.ErrNotConnected
	}
	return nil
}
func (f *fakeManager) SetLabel(_ context.Context, name, labelID, labelName string, color int, deleted bool) error {
	if name == "ghost" {
		return model.ErrNotFound
	}
	if name == "off" {
		return model.ErrNotConnected
	}
	return nil
}
func (f *fakeManager) SetChatLabel(_ context.Context, name, chatJID, labelID string, labeled bool) error {
	if name == "ghost" {
		return model.ErrNotFound
	}
	if chatJID == "bad" {
		return model.ErrBadRequest
	}
	return nil
}
func (f *fakeManager) SetChatArchive(ctx context.Context, name, chatJID string, archived bool) error {
	return nil
}
func (f *fakeManager) ResyncArchive(_ context.Context, name string) error { return nil }
func (f *fakeManager) GroupInfo(_ context.Context, name, jid string) (model.Group, error) {
	if jid == "ghost@g.us" {
		return model.Group{}, model.ErrNotFound
	}
	return model.Group{
		JID:  jid,
		Name: "Familia",
		Participants: []model.GroupParticipant{
			{JID: "5511999999999@s.whatsapp.net", IsAdmin: true},
			{JID: "5511988888888@s.whatsapp.net"},
		},
	}, nil
}

func newTestServer() (*fakeManager, *httptest.Server) {
	fm := &fakeManager{instances: map[string]model.Instance{}}
	srv := New(Deps{APIKey: "secret", Manager: fm, Port: "0"})
	return fm, httptest.NewServer(srv.Handler)
}

func do(t *testing.T, ts *httptest.Server, method, path, key string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	if key != "" {
		req.Header.Set("X-Api-Key", key)
	}
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	var m map[string]any
	if strings.Contains(rec.Header().Get("Content-Type"), "json") {
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
	}
	return rec, m
}

func TestAuthRequired(t *testing.T) {
	_, ts := newTestServer()
	defer ts.Close()
	rec, body := do(t, ts, "GET", "/instances", "", nil)
	if rec.Code != 401 {
		t.Fatalf("want 401, got %d", rec.Code)
	}
	if body["error"].(map[string]any)["code"] != "unauthorized" {
		t.Fatalf("bad envelope: %v", body)
	}
	rec, _ = do(t, ts, "GET", "/instances", "wrong", nil)
	if rec.Code != 401 {
		t.Fatalf("want 401 for wrong key, got %d", rec.Code)
	}
}

func TestCreateInstanceAndDup(t *testing.T) {
	_, ts := newTestServer()
	defer ts.Close()
	rec, _ := do(t, ts, "POST", "/instances", "secret", map[string]string{"name": "a", "webhookUrl": "http://h"})
	if rec.Code != 201 {
		t.Fatalf("want 201, got %d: %s", rec.Code, rec.Body)
	}
	rec, body := do(t, ts, "POST", "/instances", "secret", map[string]string{"name": "a", "webhookUrl": "http://h"})
	if rec.Code != 409 || body["error"].(map[string]any)["code"] != "instance_already_exists" {
		t.Fatalf("want 409, got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances", "secret", map[string]string{"name": "", "webhookUrl": ""})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing fields, got %d: %s", rec.Code, rec.Body)
	}
}

func TestCreateInstanceInvalidWebhookURL(t *testing.T) {
	_, ts := newTestServer()
	defer ts.Close()
	rec, body := do(t, ts, "POST", "/instances", "secret", map[string]string{"name": "a", "webhookUrl": "http://[::1]:namedport"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body, got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances", "secret", map[string]string{"name": "b", "webhookUrl": "not-a-url"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for scheme-less url, got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances", "secret", map[string]string{"name": "c", "webhookUrl": "ftp://host/path"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for non-http(s) scheme, got %d: %s", rec.Code, rec.Body)
	}
}

func TestSetWebhookInvalidWebhookURL(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "PATCH", "/instances/a/webhook", "secret", map[string]string{"webhookUrl": "http://[::1]:namedport"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body, got %d: %s", rec.Code, rec.Body)
	}
}

func TestConnectRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, _ := do(t, ts, "POST", "/instances/ghost/connect", "secret", nil)
	if rec.Code != 404 {
		t.Fatalf("want 404 for unknown instance, got %d: %s", rec.Code, rec.Body)
	}
	rec, body := do(t, ts, "POST", "/instances/a/connect", "secret", nil)
	if rec.Code != 200 || body["status"] != "connecting" {
		t.Fatalf("want 200 status=connecting, got %d: %s", rec.Code, rec.Body)
	}
}

func TestSendTextRoutes(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["on"] = model.Instance{Name: "on"}
	fm.instances["off"] = model.Instance{Name: "off"}
	rec, body := do(t, ts, "POST", "/instances/on/messages/text", "secret", map[string]string{"to": "5511999999999", "text": "oi"})
	if rec.Code != 200 || body["id"] != "SENT1" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/off/messages/text", "secret", map[string]string{"to": "5511999999999", "text": "oi"})
	if rec.Code != 409 || body["error"].(map[string]any)["code"] != "instance_not_connected" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/on/messages/text", "secret", map[string]string{"to": "", "text": ""})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body, got %d: %s", rec.Code, rec.Body)
	}
}

func TestQRNotPendingIs404(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "GET", "/instances/a/qr", "secret", nil)
	if rec.Code != 404 || body["error"].(map[string]any)["code"] != "no_qr_pending" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
}

func TestMediaDownload(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, _ := do(t, ts, "GET", "/instances/a/messages/m1/media", "secret", nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Body.String() != "bytes" {
		t.Fatalf("got %d %s %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "f.jpg") {
		t.Fatalf("bad Content-Disposition: %q", rec.Header().Get("Content-Disposition"))
	}
	rec, _ = do(t, ts, "GET", "/instances/a/messages/gone/media", "secret", nil)
	if rec.Code != 404 {
		t.Fatalf("want 404, got %d", rec.Code)
	}
}

// silentWAV builds a minimal valid WAV (44-byte header + silence) so the
// audio route test can exercise the real ffmpeg conversion path.
func silentWAV() []byte {
	var b bytes.Buffer
	data := make([]byte, 3200)
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint32(16000))
	binary.Write(&b, binary.LittleEndian, uint32(32000))
	binary.Write(&b, binary.LittleEndian, uint16(2))
	binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

func TestSendAudioRoute(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	b64 := base64.StdEncoding.EncodeToString(silentWAV())
	rec, body := do(t, ts, "POST", "/instances/a/messages/audio", "secret", map[string]string{"to": "5511999999999", "base64": b64})
	if rec.Code != 200 || body["id"] != "A1" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
}

func TestSendAudioRouteInvalidPayload(t *testing.T) {
	_, ts := newTestServer()
	defer ts.Close()
	rec, body := do(t, ts, "POST", "/instances/a/messages/audio", "secret", map[string]string{"to": "5511999999999"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing payload, got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/a/messages/audio", "secret", map[string]string{})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing to, got %d: %s", rec.Code, rec.Body)
	}
}

func TestSendStickerRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	b64 := base64.StdEncoding.EncodeToString([]byte("fake-webp-bytes"))
	rec, body := do(t, ts, "POST", "/instances/a/messages/sticker", "secret", map[string]string{"to": "5511999999999", "base64": b64})
	if rec.Code != 200 || body["id"] != "STK1" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
}

func TestSendStickerRouteInvalidPayload(t *testing.T) {
	_, ts := newTestServer()
	defer ts.Close()
	rec, body := do(t, ts, "POST", "/instances/a/messages/sticker", "secret", map[string]string{})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing to, got %d: %s", rec.Code, rec.Body)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte("x"))
	rec, body = do(t, ts, "POST", "/instances/a/messages/sticker", "secret",
		map[string]string{"to": "5511999999999", "base64": b64, "url": "http://example.com/s.webp"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for both base64 and url, got %d: %s", rec.Code, rec.Body)
	}
}

func TestListInstancesEmptyIsEmptyArray(t *testing.T) {
	_, ts := newTestServer()
	defer ts.Close()
	rec, _ := do(t, ts, "GET", "/instances", "secret", nil)
	if rec.Code != 200 {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Fatalf("want body \"[]\", got %q", got)
	}
}

func TestLogoutRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "POST", "/instances/a/logout", "secret", nil)
	if rec.Code != 200 || body["status"] != "logged_out" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/ghost/logout", "secret", nil)
	if rec.Code != 404 || body["error"].(map[string]any)["code"] != "not_found" {
		t.Fatalf("want 404 not_found, got %d: %s", rec.Code, rec.Body)
	}
}

func TestDeleteRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "DELETE", "/instances/a", "secret", nil)
	if rec.Code != 200 || body["status"] != "deleted" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
}

func TestSetWebhookRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "PATCH", "/instances/a/webhook", "secret", map[string]string{"webhookUrl": "http://new-hook"})
	if rec.Code != 200 || body["status"] != "updated" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
}

func TestSendMediaRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}

	b64 := base64.StdEncoding.EncodeToString([]byte{0xFF, 0xD8, 0xFF, 0x01, 0x02})
	rec, body := do(t, ts, "POST", "/instances/a/messages/media", "secret",
		map[string]string{"to": "5511999999999", "mediaType": "image", "base64": b64})
	if rec.Code != 200 || body["id"] != "M1" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	if _, ok := body["timestamp"]; !ok {
		t.Fatalf("missing timestamp in response: %s", rec.Body)
	}

	rec, body = do(t, ts, "POST", "/instances/a/messages/media", "secret",
		map[string]string{"to": "5511999999999", "mediaType": "image", "base64": b64, "url": "http://x"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for both base64+url, got %d: %s", rec.Code, rec.Body)
	}

	rec, body = do(t, ts, "POST", "/instances/a/messages/media", "secret",
		map[string]string{"to": "5511999999999", "mediaType": "image", "base64": "not-valid-base64!!"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_base64" {
		t.Fatalf("want 422 invalid_base64, got %d: %s", rec.Code, rec.Body)
	}
}

func TestSendReactionRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "POST", "/instances/a/messages/reaction", "secret",
		map[string]string{"to": "5511999999999", "messageId": "MSGID", "emoji": "👍"})
	if rec.Code != 200 || body["id"] != "REACT1" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/a/messages/reaction", "secret",
		map[string]string{"messageId": "MSGID"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing to, got %d: %s", rec.Code, rec.Body)
	}
	// An explicitly empty emoji is the documented way to remove a reaction,
	// and must not be rejected as a missing field.
	rec, body = do(t, ts, "POST", "/instances/a/messages/reaction", "secret",
		map[string]string{"to": "5511999999999", "messageId": "MSGID", "emoji": ""})
	if rec.Code != 200 || body["id"] != "REACT1" {
		t.Fatalf("want 200 for empty emoji (remove reaction), got %d: %s", rec.Code, rec.Body)
	}
}

func TestRevokeMessageRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "POST", "/instances/a/messages/MSGID/revoke", "secret",
		map[string]string{"to": "5511999999999"})
	if rec.Code != 200 || body["id"] != "REVOKE1" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/a/messages/MSGID/revoke", "secret", map[string]string{})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing to, got %d: %s", rec.Code, rec.Body)
	}
}

func TestEditMessageRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "PATCH", "/instances/a/messages/MSGID", "secret",
		map[string]string{"to": "5511999999999", "text": "novo texto"})
	if rec.Code != 200 || body["id"] != "EDIT1" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "PATCH", "/instances/a/messages/MSGID", "secret",
		map[string]string{"to": "5511999999999"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing text, got %d: %s", rec.Code, rec.Body)
	}
}

func TestSendContactRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "POST", "/instances/a/messages/contact", "secret",
		map[string]string{"to": "5511999999999", "contactName": "Jane Doe", "contactPhone": "5511988888888"})
	if rec.Code != 200 || body["id"] != "CONTACT1" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/a/messages/contact", "secret",
		map[string]string{"to": "5511999999999", "contactName": "Jane Doe"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing contactPhone, got %d: %s", rec.Code, rec.Body)
	}
}

func TestSendPresenceRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "POST", "/instances/a/presence", "secret",
		map[string]string{"to": "5511999999999", "state": "composing"})
	if rec.Code != 200 || body["status"] != "sent" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/a/presence", "secret",
		map[string]string{"to": "5511999999999", "state": "bogus"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for invalid state, got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/a/presence", "secret", map[string]string{"to": "5511999999999"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing state, got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/a/presence", "secret", map[string]string{"state": "available"})
	if rec.Code != 200 || body["status"] != "sent" {
		t.Fatalf("want 200 for available with no to, got %d: %s", rec.Code, rec.Body)
	}
}

func TestMarkReadRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "POST", "/instances/a/messages/read", "secret",
		map[string]any{"to": "5511999999999", "messageIds": []string{"MSGID"}})
	if rec.Code != 200 || body["status"] != "read" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/a/messages/read", "secret", map[string]string{"to": "5511999999999"})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("want 422 invalid_body for missing messageIds, got %d: %s", rec.Code, rec.Body)
	}
}

func TestProfilePictureRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "GET", "/instances/a/contacts/5511999999999@s.whatsapp.net/picture", "secret", nil)
	if rec.Code != 200 || body["url"] != "https://example.com/pic.jpg" || body["id"] != "PIC1" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "GET", "/instances/a/contacts/nopic/picture", "secret", nil)
	if rec.Code != 404 || body["error"].(map[string]any)["code"] != "not_found" {
		t.Fatalf("want 404 not_found, got %d: %s", rec.Code, rec.Body)
	}
}

func TestContactsRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, _ := do(t, ts, "GET", "/instances/a/contacts", "secret", nil)
	if rec.Code != 200 {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var list []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("bad body: %s", rec.Body)
	}
	if len(list) != 1 || list[0]["jid"] != "5511999999999@s.whatsapp.net" || list[0]["fullName"] != "Jane Doe" {
		t.Fatalf("unexpected contacts: %v", list)
	}
}

func TestCheckNumberRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "GET", "/instances/a/check/5511999999999", "secret", nil)
	if rec.Code != 200 || body["exists"] != true || body["jid"] != "5511999999999@s.whatsapp.net" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "GET", "/instances/a/check/000", "secret", nil)
	if rec.Code != 200 || body["exists"] != false {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
}

func TestGroupsRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, _ := do(t, ts, "GET", "/instances/a/groups", "secret", nil)
	if rec.Code != 200 {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var list []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("bad body: %s", rec.Body)
	}
	if len(list) != 1 || list[0]["jid"] != "123456@g.us" || list[0]["name"] != "Familia" {
		t.Fatalf("unexpected groups: %v", list)
	}
	parts, ok := list[0]["participants"].([]any)
	if !ok || len(parts) != 1 {
		t.Fatalf("unexpected participants: %v", list[0]["participants"])
	}
}

func TestGroupInfoRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "GET", "/instances/a/groups/123456@g.us", "secret", nil)
	if rec.Code != 200 || body["jid"] != "123456@g.us" || body["name"] != "Familia" {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	parts, ok := body["participants"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("unexpected participants: %v", body["participants"])
	}
	rec, body = do(t, ts, "GET", "/instances/a/groups/ghost@g.us", "secret", nil)
	if rec.Code != 404 || body["error"].(map[string]any)["code"] != "not_found" {
		t.Fatalf("want 404 not_found, got %d: %s", rec.Code, rec.Body)
	}
}

func TestResyncLabelsRoute(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}
	rec, body := do(t, ts, "POST", "/instances/a/labels/resync", "secret", nil)
	if rec.Code != 200 || body["status"] != "resyncing" {
		t.Fatalf("want 200 status=resyncing, got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/ghost/labels/resync", "secret", nil)
	if rec.Code != 404 || body["error"].(map[string]any)["code"] != "not_found" {
		t.Fatalf("want 404 not_found, got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/off/labels/resync", "secret", nil)
	if rec.Code != 409 || body["error"].(map[string]any)["code"] != "instance_not_connected" {
		t.Fatalf("want 409 instance_not_connected, got %d: %s", rec.Code, rec.Body)
	}
}

func TestLabelWriteRoutes(t *testing.T) {
	fm, ts := newTestServer()
	defer ts.Close()
	fm.instances["a"] = model.Instance{Name: "a"}

	rec, body := do(t, ts, "POST", "/instances/a/labels", "secret",
		map[string]any{"labelId": "5", "name": "VENDAS", "color": 12})
	if rec.Code != 200 || body["status"] != "ok" {
		t.Fatalf("SetLabel: got %d: %s", rec.Code, rec.Body)
	}
	rec, _ = do(t, ts, "POST", "/instances/ghost/labels", "secret",
		map[string]any{"labelId": "5", "name": "X"})
	if rec.Code != 404 {
		t.Fatalf("SetLabel ghost: want 404, got %d", rec.Code)
	}
	rec, body = do(t, ts, "POST", "/instances/a/labels/chat", "secret",
		map[string]any{"chatJid": "5511999999999@s.whatsapp.net", "labelId": "5", "labeled": true})
	if rec.Code != 200 || body["status"] != "ok" {
		t.Fatalf("SetChatLabel: got %d: %s", rec.Code, rec.Body)
	}
	rec, body = do(t, ts, "POST", "/instances/a/labels/chat", "secret",
		map[string]any{"chatJid": "bad", "labelId": "5", "labeled": true})
	if rec.Code != 422 || body["error"].(map[string]any)["code"] != "invalid_body" {
		t.Fatalf("SetChatLabel bad jid: want 422, got %d: %s", rec.Code, rec.Body)
	}
}

func TestHealthRoute(t *testing.T) {
	_, ts := newTestServer()
	defer ts.Close()
	rec, _ := do(t, ts, "GET", "/health", "", nil)
	if rec.Code != 200 {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"status":"ok"`) || !strings.Contains(body, `"instances"`) {
		t.Fatalf("bad health body: %s", body)
	}
}

func (f *fakeManager) StartCall(_ context.Context, name, to string) (model.CallInfo, error) {
	return model.CallInfo{ID: "c1", Instance: name, Peer: to}, nil
}
func (f *fakeManager) GetCall(context.Context, string, string) (model.CallInfo, error) {
	return model.CallInfo{}, model.ErrNotFound
}
func (f *fakeManager) AnswerCall(context.Context, string, string) error { return model.ErrCallBusy }
func (f *fakeManager) RejectCall(context.Context, string, string) error { return nil }
func (f *fakeManager) HangupCall(context.Context, string, string) error { return nil }
func (f *fakeManager) CallAudio(context.Context, string, string) (model.CallAudio, error) {
	return nil, model.ErrNotFound
}
