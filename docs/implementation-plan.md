# ZapGate MVP Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build ZapGate — a minimal, fast WhatsApp gateway in Go (whatsmeow) exposing a clean REST API + webhooks, replacing Evolution API for the ZapPro backend (MVP scope).

**Architecture:** Single Go process. `server` (HTTP) → `manager` (whatsmeow sessions in memory) → WhatsApp. Incoming events flow `manager` → `webhook` dispatcher → ZapPro backend. PostgreSQL stores whatsmeow session keys (via sqlstore), instance registry, and media keys. Hot send path never touches the database.

**Tech Stack:** Go 1.23+, `go.mau.fi/whatsmeow`, `github.com/go-chi/chi/v5`, `github.com/jackc/pgx/v5` (our tables), `github.com/lib/pq` (whatsmeow sqlstore driver), `github.com/skip2/go-qrcode`, ffmpeg (container), Docker multi-stage.

**Spec:** `zapproBr/docs/superpowers/specs/2026-07-03-zapgate-design.md`

## Global Constraints

- New repository at `c:\Users\rcoel\OneDrive\Documentos\GitHub\zapgate`, module `github.com/zapprobr/zapgate`.
- Go 1.23+. All routes require header `X-Api-Key` except `GET /health`.
- Error envelope everywhere: `{"error": {"code": "<snake_case>", "message": "..."}}`.
- Instance status values exactly: `disconnected | connecting | qr_pending | connected`.
- Webhook envelope exactly: `{"event", "instance", "timestamp", "data"}`; events: `message.received | message.sent | message.status | connection.update | qr.updated`.
- Webhook retry schedule: 1s, 5s, 25s; then drop with error log. Ordered per instance.
- Envs: `DATABASE_URL`, `API_KEY` (required); `PORT` (default `8080`), `LOG_LEVEL` (default `info`).
- Integration tests that need Postgres read `TEST_DATABASE_URL` and `t.Skip` when unset. Audio tests `t.Skip` when ffmpeg is not on PATH.
- Commit after every task (conventional commits, `Co-Authored-By: Claude Fable 5 <noreply@anthropic.com>` footer).

## File Structure

```
zapgate/
  go.mod
  cmd/zapgate/main.go            # wiring, boot reconnect, graceful shutdown
  internal/config/config.go      # env parsing
  internal/model/model.go        # DTOs, statuses, sentinel errors
  internal/store/store.go        # pgx pool, instances + media_keys CRUD
  internal/store/migrate.go      # embedded SQL migrations
  internal/wa/jid.go             # JID normalization (pure)
  internal/wa/build.go           # proto message builders (pure)
  internal/wa/events.go          # whatsmeow event → model.Event mapping (pure)
  internal/wa/manager.go         # session registry + whatsmeow lifecycle
  internal/webhook/dispatcher.go # per-instance ordered delivery + retry
  internal/media/audio.go        # ffmpeg ogg/opus conversion
  internal/server/server.go      # chi router, middleware, handlers
  Dockerfile
  docker-compose.dev.yml         # local Postgres for dev/tests
  .env.example
  README.md
```

---

### Task 1: Repo scaffold + config + /health

**Files:**
- Create: `go.mod`, `internal/config/config.go`, `internal/config/config_test.go`, `internal/server/server.go`, `internal/server/server_test.go`, `cmd/zapgate/main.go`, `.gitignore`

**Interfaces:**
- Produces: `config.Load() (*Config, error)` with fields `DatabaseURL, APIKey, Port, LogLevel string`; `server.New(deps Deps) *http.Server` skeleton with `GET /health`.

- [ ] **Step 1: Init repo and module**

```powershell
mkdir c:\Users\rcoel\OneDrive\Documentos\GitHub\zapgate; cd c:\Users\rcoel\OneDrive\Documentos\GitHub\zapgate
git init; go mod init github.com/zapprobr/zapgate
go get github.com/go-chi/chi/v5
```

`.gitignore`: `zapgate.exe`, `zapgate`, `.env`, `*.log`.

- [ ] **Step 2: Write failing config test** — `internal/config/config_test.go`

```go
package config

import "testing"

func TestLoadRequiresDatabaseURLAndAPIKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("API_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when required envs missing")
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("API_KEY", "k")
	t.Setenv("PORT", "")
	t.Setenv("LOG_LEVEL", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != "8080" || c.LogLevel != "info" {
		t.Fatalf("bad defaults: %+v", c)
	}
}
```

- [ ] **Step 3: Run to verify fail** — `go test ./internal/config/` → FAIL (Load undefined)

- [ ] **Step 4: Implement** — `internal/config/config.go`

```go
package config

import (
	"errors"
	"os"
)

type Config struct {
	DatabaseURL string
	APIKey      string
	Port        string
	LogLevel    string
}

func Load() (*Config, error) {
	c := &Config{
		DatabaseURL: os.Getenv("DATABASE_URL"),
		APIKey:      os.Getenv("API_KEY"),
		Port:        os.Getenv("PORT"),
		LogLevel:    os.Getenv("LOG_LEVEL"),
	}
	if c.DatabaseURL == "" || c.APIKey == "" {
		return nil, errors.New("DATABASE_URL and API_KEY are required")
	}
	if c.Port == "" {
		c.Port = "8080"
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	return c, nil
}
```

- [ ] **Step 5: Write failing /health test** — `internal/server/server_test.go`

```go
package server

import (
	"net/http/httptest"
	"testing"
)

func TestHealthNoAuth(t *testing.T) {
	srv := New(Deps{APIKey: "secret", Manager: nil})
	req := httptest.NewRequest("GET", "/health", nil)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("want 200, got %d", rec.Code)
	}
}
```

- [ ] **Step 6: Implement server skeleton** — `internal/server/server.go`

```go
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
```

`cmd/zapgate/main.go` (minimal for now, rewired in Task 11):

```go
package main

import (
	"log"

	"github.com/zapprobr/zapgate/internal/config"
	"github.com/zapprobr/zapgate/internal/server"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	srv := server.New(server.Deps{APIKey: cfg.APIKey, Port: cfg.Port})
	log.Printf("zapgate listening on :%s", cfg.Port)
	log.Fatal(srv.ListenAndServe())
}
```

- [ ] **Step 7: Verify** — `go test ./...` PASS; `go build ./...` OK.

- [ ] **Step 8: Commit** — `git add -A; git commit -m "feat: scaffold zapgate with config and /health"`

---

### Task 2: model package (DTOs, statuses, sentinel errors)

**Files:**
- Create: `internal/model/model.go`, `internal/model/model_test.go`

**Interfaces:**
- Produces (used by every later task):

```go
type Status string // StatusDisconnected, StatusConnecting, StatusQRPending, StatusConnected
type Instance struct{ Name, WebhookURL string; Status Status; Phone string; ConnectedAt *time.Time }
type SendResult struct{ ID string; Timestamp int64 }
type Event struct{ Event, Instance string; Timestamp int64; Data any }
type MediaInfo struct{ MimeType, FileName string; Size uint64 }
type MessageData struct{ ID, From, To string; IsGroup bool; SenderName, Type, Text string; Media *MediaInfo; QuotedID string; Timestamp int64 }
type MediaKeys struct{ MessageID, Instance, DirectPath string; MediaKey, FileEncSHA256, FileSHA256 []byte; FileLength uint64; MediaType, MimeType, FileName string }
var ErrNotFound, ErrAlreadyExists, ErrNotConnected, ErrNoQR, ErrAudioConversion, ErrBadRequest error
```

- [ ] **Step 1: Failing test (JSON contract)** — `internal/model/model_test.go`

```go
package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEventJSONShape(t *testing.T) {
	e := Event{Event: "message.received", Instance: "a", Timestamp: 1, Data: MessageData{ID: "x", Type: "text"}}
	b, _ := json.Marshal(e)
	s := string(b)
	for _, want := range []string{`"event":"message.received"`, `"instance":"a"`, `"timestamp":1`, `"id":"x"`, `"type":"text"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
	if strings.Contains(s, `"media"`) {
		t.Fatalf("nil media must be omitted: %s", s)
	}
}
```

- [ ] **Step 2: Run fail, then implement** — `internal/model/model.go`

```go
package model

import (
	"errors"
	"time"
)

type Status string

const (
	StatusDisconnected Status = "disconnected"
	StatusConnecting   Status = "connecting"
	StatusQRPending    Status = "qr_pending"
	StatusConnected    Status = "connected"
)

type Instance struct {
	Name        string     `json:"name"`
	WebhookURL  string     `json:"webhookUrl"`
	Status      Status     `json:"status"`
	Phone       string     `json:"phone,omitempty"`
	ConnectedAt *time.Time `json:"connectedAt,omitempty"`
}

type SendResult struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
}

type Event struct {
	Event     string `json:"event"`
	Instance  string `json:"instance"`
	Timestamp int64  `json:"timestamp"`
	Data      any    `json:"data"`
}

type MediaInfo struct {
	MimeType string `json:"mimeType"`
	FileName string `json:"fileName,omitempty"`
	Size     uint64 `json:"size"`
}

type MessageData struct {
	ID         string     `json:"id"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	IsGroup    bool       `json:"isGroup"`
	SenderName string     `json:"senderName,omitempty"`
	Type       string     `json:"type"`
	Text       string     `json:"text,omitempty"`
	Media      *MediaInfo `json:"media,omitempty"`
	QuotedID   string     `json:"quotedId,omitempty"`
	Timestamp  int64      `json:"timestamp"`
}

type StatusData struct {
	ID     string `json:"id"`
	To     string `json:"to"`
	Status string `json:"status"` // delivered | read
}

type ConnectionData struct {
	Status Status `json:"status"`
	Phone  string `json:"phone,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type QRData struct {
	QR  string `json:"qr"`
	PNG string `json:"png"` // base64
}

type MediaKeys struct {
	MessageID     string
	Instance      string
	DirectPath    string
	MediaKey      []byte
	FileEncSHA256 []byte
	FileSHA256    []byte
	FileLength    uint64
	MediaType     string // image|video|audio|document|sticker
	MimeType      string
	FileName      string
}

var (
	ErrNotFound        = errors.New("not found")
	ErrAlreadyExists   = errors.New("already exists")
	ErrNotConnected    = errors.New("instance not connected")
	ErrNoQR            = errors.New("no qr pending")
	ErrAudioConversion = errors.New("audio conversion failed")
	ErrBadRequest      = errors.New("bad request")
)
```

- [ ] **Step 3: Verify** — `go test ./internal/model/` PASS.
- [ ] **Step 4: Commit** — `git add -A; git commit -m "feat: model DTOs, statuses and sentinel errors"`

---

### Task 3: store (Postgres via pgx) + migrations

**Files:**
- Create: `internal/store/migrate.go`, `internal/store/store.go`, `internal/store/store_test.go`, `docker-compose.dev.yml`

**Interfaces:**
- Consumes: `model.Instance`, `model.MediaKeys`, `model.ErrNotFound`, `model.ErrAlreadyExists`.
- Produces:

```go
func Open(ctx context.Context, databaseURL string) (*Store, error) // runs migrations
func (s *Store) Close()
func (s *Store) CreateInstance(ctx, name, webhookURL string) error            // ErrAlreadyExists on dup
func (s *Store) ListInstances(ctx) ([]InstanceRow, error)                     // InstanceRow{Name, WebhookURL, DeviceJID string}
func (s *Store) GetInstance(ctx, name string) (InstanceRow, error)            // ErrNotFound
func (s *Store) SetWebhook(ctx, name, url string) error                       // ErrNotFound
func (s *Store) SetDeviceJID(ctx, name, jid string) error
func (s *Store) DeleteInstance(ctx, name string) error                        // also deletes media_keys
func (s *Store) SaveMediaKeys(ctx, mk model.MediaKeys) error                  // upsert
func (s *Store) GetMediaKeys(ctx, instance, messageID string) (model.MediaKeys, error) // ErrNotFound
func (s *Store) PurgeOldMediaKeys(ctx context.Context) (int64, error)         // older than 30 days
```

- [ ] **Step 1: dev compose** — `docker-compose.dev.yml`

```yaml
services:
  postgres:
    image: postgres:16-alpine
    environment:
      POSTGRES_USER: zapgate
      POSTGRES_PASSWORD: zapgate
      POSTGRES_DB: zapgate
    ports: ["5433:5432"]
```

Dev/test DSN: `postgres://zapgate:zapgate@localhost:5433/zapgate?sslmode=disable`.

- [ ] **Step 2: Failing integration test** — `internal/store/store_test.go`

```go
package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/zapprobr/zapgate/internal/model"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	s, err := Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM media_keys; DELETE FROM instances`)
		s.Close()
	})
	return s
}

func TestInstanceCRUD(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.CreateInstance(ctx, "a", "http://hook"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateInstance(ctx, "a", "http://hook"); !errors.Is(err, model.ErrAlreadyExists) {
		t.Fatalf("want ErrAlreadyExists, got %v", err)
	}
	if err := s.SetDeviceJID(ctx, "a", "5511@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	row, err := s.GetInstance(ctx, "a")
	if err != nil || row.DeviceJID != "5511@s.whatsapp.net" {
		t.Fatalf("row=%+v err=%v", row, err)
	}
	if err := s.SetWebhook(ctx, "missing", "x"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := s.DeleteInstance(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetInstance(ctx, "a"); !errors.Is(err, model.ErrNotFound) {
		t.Fatal("expected gone")
	}
}

func TestMediaKeysRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	_ = s.CreateInstance(ctx, "a", "http://hook")
	mk := model.MediaKeys{MessageID: "m1", Instance: "a", DirectPath: "/v/x", MediaKey: []byte{1},
		FileEncSHA256: []byte{2}, FileSHA256: []byte{3}, FileLength: 10, MediaType: "image",
		MimeType: "image/jpeg", FileName: "f.jpg"}
	if err := s.SaveMediaKeys(ctx, mk); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetMediaKeys(ctx, "a", "m1")
	if err != nil || got.MimeType != "image/jpeg" || got.FileLength != 10 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if _, err := s.GetMediaKeys(ctx, "a", "nope"); !errors.Is(err, model.ErrNotFound) {
		t.Fatal("expected ErrNotFound")
	}
}
```

- [ ] **Step 3: Implement migrations** — `internal/store/migrate.go`

```go
package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

const schema = `
CREATE TABLE IF NOT EXISTS instances (
	name        TEXT PRIMARY KEY,
	webhook_url TEXT NOT NULL,
	device_jid  TEXT NOT NULL DEFAULT '',
	created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS media_keys (
	instance        TEXT NOT NULL,
	message_id      TEXT NOT NULL,
	direct_path     TEXT NOT NULL,
	media_key       BYTEA NOT NULL,
	file_enc_sha256 BYTEA NOT NULL,
	file_sha256     BYTEA NOT NULL,
	file_length     BIGINT NOT NULL,
	media_type      TEXT NOT NULL,
	mime_type       TEXT NOT NULL,
	file_name       TEXT NOT NULL DEFAULT '',
	created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
	PRIMARY KEY (instance, message_id)
);
CREATE INDEX IF NOT EXISTS idx_media_keys_created ON media_keys (created_at);
`

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, schema)
	return err
}
```

- [ ] **Step 4: Implement store** — `internal/store/store.go`

```go
package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zapprobr/zapgate/internal/model"
)

type Store struct{ pool *pgxpool.Pool }

type InstanceRow struct {
	Name       string
	WebhookURL string
	DeviceJID  string
}

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		return nil, err
	}
	if err := migrate(ctx, pool); err != nil {
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) CreateInstance(ctx context.Context, name, webhookURL string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO instances (name, webhook_url) VALUES ($1,$2)`, name, webhookURL)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return model.ErrAlreadyExists
	}
	return err
}

func (s *Store) ListInstances(ctx context.Context) ([]InstanceRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, webhook_url, device_jid FROM instances ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InstanceRow
	for rows.Next() {
		var r InstanceRow
		if err := rows.Scan(&r.Name, &r.WebhookURL, &r.DeviceJID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetInstance(ctx context.Context, name string) (InstanceRow, error) {
	var r InstanceRow
	err := s.pool.QueryRow(ctx, `SELECT name, webhook_url, device_jid FROM instances WHERE name=$1`, name).
		Scan(&r.Name, &r.WebhookURL, &r.DeviceJID)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, model.ErrNotFound
	}
	return r, err
}

func (s *Store) SetWebhook(ctx context.Context, name, url string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE instances SET webhook_url=$2 WHERE name=$1`, name, url)
	if err == nil && tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return err
}

func (s *Store) SetDeviceJID(ctx context.Context, name, jid string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE instances SET device_jid=$2 WHERE name=$1`, name, jid)
	if err == nil && tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return err
}

func (s *Store) DeleteInstance(ctx context.Context, name string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM media_keys WHERE instance=$1`, name); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM instances WHERE name=$1`, name)
	return err
}

func (s *Store) SaveMediaKeys(ctx context.Context, mk model.MediaKeys) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO media_keys (instance, message_id, direct_path, media_key, file_enc_sha256, file_sha256, file_length, media_type, mime_type, file_name)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (instance, message_id) DO UPDATE SET direct_path=EXCLUDED.direct_path`,
		mk.Instance, mk.MessageID, mk.DirectPath, mk.MediaKey, mk.FileEncSHA256, mk.FileSHA256,
		mk.FileLength, mk.MediaType, mk.MimeType, mk.FileName)
	return err
}

func (s *Store) GetMediaKeys(ctx context.Context, instance, messageID string) (model.MediaKeys, error) {
	mk := model.MediaKeys{Instance: instance, MessageID: messageID}
	err := s.pool.QueryRow(ctx, `
		SELECT direct_path, media_key, file_enc_sha256, file_sha256, file_length, media_type, mime_type, file_name
		FROM media_keys WHERE instance=$1 AND message_id=$2`, instance, messageID).
		Scan(&mk.DirectPath, &mk.MediaKey, &mk.FileEncSHA256, &mk.FileSHA256, &mk.FileLength, &mk.MediaType, &mk.MimeType, &mk.FileName)
	if errors.Is(err, pgx.ErrNoRows) {
		return mk, model.ErrNotFound
	}
	return mk, err
}

func (s *Store) PurgeOldMediaKeys(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM media_keys WHERE created_at < now() - interval '30 days'`)
	return tag.RowsAffected(), err
}
```

- [ ] **Step 5: Verify** — `docker compose -f docker-compose.dev.yml up -d`; then

```powershell
$env:TEST_DATABASE_URL='postgres://zapgate:zapgate@localhost:5433/zapgate?sslmode=disable'; go test ./internal/store/ -v
```

Expected: PASS (or SKIP without the env).

- [ ] **Step 6: Commit** — `git commit -am "feat: postgres store for instances and media keys"`

---

### Task 4: JID normalization (pure)

**Files:**
- Create: `internal/wa/jid.go`, `internal/wa/jid_test.go`

**Interfaces:**
- Produces: `wa.ToJID(to string) (types.JID, error)` — accepts `5511999999999`, `+55 11 99999-9999`, `5511...@s.whatsapp.net`, `123456@g.us`; returns `model.ErrBadRequest`-wrapped error for empty/garbage.

- [ ] **Step 1: Failing test** — `internal/wa/jid_test.go`

```go
package wa

import "testing"

func TestToJID(t *testing.T) {
	cases := []struct{ in, want string; ok bool }{
		{"5511999999999", "5511999999999@s.whatsapp.net", true},
		{"+55 (11) 99999-9999", "5511999999999@s.whatsapp.net", true},
		{"5511999999999@s.whatsapp.net", "5511999999999@s.whatsapp.net", true},
		{"120363@g.us", "120363@g.us", true},
		{"", "", false},
		{"abc", "", false},
	}
	for _, c := range cases {
		jid, err := ToJID(c.in)
		if c.ok && (err != nil || jid.String() != c.want) {
			t.Fatalf("ToJID(%q) = %v, %v; want %s", c.in, jid, err, c.want)
		}
		if !c.ok && err == nil {
			t.Fatalf("ToJID(%q) should fail", c.in)
		}
	}
}
```

- [ ] **Step 2: Implement** — `internal/wa/jid.go` (run `go get go.mau.fi/whatsmeow` first)

```go
package wa

import (
	"fmt"
	"strings"

	"go.mau.fi/whatsmeow/types"

	"github.com/zapprobr/zapgate/internal/model"
)

func ToJID(to string) (types.JID, error) {
	to = strings.TrimSpace(to)
	if to == "" {
		return types.JID{}, fmt.Errorf("%w: empty 'to'", model.ErrBadRequest)
	}
	if strings.Contains(to, "@") {
		jid, err := types.ParseJID(to)
		if err != nil {
			return types.JID{}, fmt.Errorf("%w: %v", model.ErrBadRequest, err)
		}
		return jid, nil
	}
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, to)
	if len(digits) < 8 {
		return types.JID{}, fmt.Errorf("%w: invalid number %q", model.ErrBadRequest, to)
	}
	return types.NewJID(digits, types.DefaultUserServer), nil
}
```

- [ ] **Step 3: Verify** — `go test ./internal/wa/` PASS.
- [ ] **Step 4: Commit** — `git commit -am "feat: JID normalization"`

---

### Task 5: webhook dispatcher (ordered per instance, retry 1s/5s/25s)

**Files:**
- Create: `internal/webhook/dispatcher.go`, `internal/webhook/dispatcher_test.go`

**Interfaces:**
- Consumes: `model.Event`.
- Produces:

```go
func New(apiKey string, opts ...Option) *Dispatcher
func WithSleep(fn func(time.Duration)) Option   // test hook
func WithHTTPClient(c *http.Client) Option
func (d *Dispatcher) Enqueue(instance, url string, evt model.Event)
func (d *Dispatcher) Shutdown(ctx context.Context) // drains queues until ctx done
```

- [ ] **Step 1: Failing tests** — `internal/webhook/dispatcher_test.go`

```go
package webhook

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zapprobr/zapgate/internal/model"
)

func TestDeliversWithAPIKeyHeader(t *testing.T) {
	var gotKey atomic.Value
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey.Store(r.Header.Get("X-Api-Key"))
		var e model.Event
		_ = json.NewDecoder(r.Body).Decode(&e)
		if e.Event != "message.received" {
			t.Errorf("bad body event %q", e.Event)
		}
	}))
	defer ts.Close()
	d := New("k123", WithSleep(func(time.Duration) {}))
	d.Enqueue("a", ts.URL, model.Event{Event: "message.received", Instance: "a"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d.Shutdown(ctx)
	if gotKey.Load() != "k123" {
		t.Fatalf("X-Api-Key = %v", gotKey.Load())
	}
}

func TestRetrySchedule(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(500)
		}
	}))
	defer ts.Close()
	var mu sync.Mutex
	var slept []time.Duration
	d := New("k", WithSleep(func(t time.Duration) { mu.Lock(); slept = append(slept, t); mu.Unlock() }))
	d.Enqueue("a", ts.URL, model.Event{Event: "x", Instance: "a"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d.Shutdown(ctx)
	if calls.Load() != 3 {
		t.Fatalf("want 3 attempts, got %d", calls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(slept) != 2 || slept[0] != time.Second || slept[1] != 5*time.Second {
		t.Fatalf("bad sleeps %v", slept)
	}
}

func TestDropsAfterThreeFailures(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(500)
	}))
	defer ts.Close()
	d := New("k", WithSleep(func(time.Duration) {}))
	d.Enqueue("a", ts.URL, model.Event{Event: "x", Instance: "a"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d.Shutdown(ctx)
	if calls.Load() != 3 {
		t.Fatalf("want exactly 3 attempts, got %d", calls.Load())
	}
}
```

- [ ] **Step 2: Implement** — `internal/webhook/dispatcher.go`

```go
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/zapprobr/zapgate/internal/model"
)

var retrySchedule = []time.Duration{time.Second, 5 * time.Second, 25 * time.Second}

type job struct {
	url string
	evt model.Event
}

type Dispatcher struct {
	apiKey string
	client *http.Client
	sleep  func(time.Duration)

	mu     sync.Mutex
	queues map[string]chan job
	wg     sync.WaitGroup
	closed bool
}

type Option func(*Dispatcher)

func WithSleep(fn func(time.Duration)) Option { return func(d *Dispatcher) { d.sleep = fn } }
func WithHTTPClient(c *http.Client) Option    { return func(d *Dispatcher) { d.client = c } }

func New(apiKey string, opts ...Option) *Dispatcher {
	d := &Dispatcher{
		apiKey: apiKey,
		client: &http.Client{Timeout: 15 * time.Second},
		sleep:  time.Sleep,
		queues: map[string]chan job{},
	}
	for _, o := range opts {
		o(d)
	}
	return d
}

func (d *Dispatcher) Enqueue(instance, url string, evt model.Event) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	q, ok := d.queues[instance]
	if !ok {
		q = make(chan job, 1024)
		d.queues[instance] = q
		d.wg.Add(1)
		go d.worker(instance, q)
	}
	d.mu.Unlock()
	select {
	case q <- job{url: url, evt: evt}:
	default:
		slog.Error("webhook queue full, dropping event", "instance", instance, "event", evt.Event)
	}
}

func (d *Dispatcher) worker(instance string, q chan job) {
	defer d.wg.Done()
	for j := range q {
		d.deliver(instance, j)
	}
}

func (d *Dispatcher) deliver(instance string, j job) {
	body, err := json.Marshal(j.evt)
	if err != nil {
		slog.Error("webhook marshal failed", "instance", instance, "err", err)
		return
	}
	for attempt := 0; attempt < len(retrySchedule); attempt++ {
		if attempt > 0 {
			d.sleep(retrySchedule[attempt-1])
		}
		req, _ := http.NewRequest("POST", j.url, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Api-Key", d.apiKey)
		resp, err := d.client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return
			}
		}
	}
	slog.Error("webhook dropped after retries", "instance", instance, "event", j.evt.Event, "url", j.url)
}

func (d *Dispatcher) Shutdown(ctx context.Context) {
	d.mu.Lock()
	d.closed = true
	for _, q := range d.queues {
		close(q)
	}
	d.mu.Unlock()
	done := make(chan struct{})
	go func() { d.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		slog.Warn("webhook shutdown timed out, events lost")
	}
}
```

- [ ] **Step 3: Verify** — `go test ./internal/webhook/ -v` PASS (note: the 25s sleep is stubbed; real schedule only sleeps 1s and 5s **before** attempts 2 and 3 — matches spec).
- [ ] **Step 4: Commit** — `git commit -am "feat: webhook dispatcher with ordered per-instance retry"`

---

### Task 6: audio conversion (ffmpeg → ogg/opus PTT)

**Files:**
- Create: `internal/media/audio.go`, `internal/media/audio_test.go`

**Interfaces:**
- Produces: `media.ConvertToOpus(ctx context.Context, in []byte) ([]byte, error)` — returns `model.ErrAudioConversion`-wrapped error with ffmpeg stderr tail.

- [ ] **Step 1: Failing test** — `internal/media/audio_test.go`

```go
package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"os/exec"
	"testing"
)

// minimal valid WAV: 44-byte header + 1600 samples of silence (0.1s @ 16kHz mono 16-bit)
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

func TestConvertToOpus(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	out, err := ConvertToOpus(context.Background(), silentWAV())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 4 || string(out[:4]) != "OggS" {
		t.Fatalf("output is not ogg (len=%d)", len(out))
	}
}

func TestConvertGarbageFails(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := ConvertToOpus(context.Background(), []byte("not audio")); err == nil {
		t.Fatal("expected error")
	}
}
```

- [ ] **Step 2: Implement** — `internal/media/audio.go`

```go
package media

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"

	"github.com/zapprobr/zapgate/internal/model"
)

func ConvertToOpus(ctx context.Context, in []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-i", "pipe:0",
		"-vn", "-c:a", "libopus", "-b:a", "32k", "-ar", "48000", "-ac", "1",
		"-f", "ogg", "pipe:1")
	var out, errBuf bytes.Buffer
	cmd.Stdin = bytes.NewReader(in)
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		tail := errBuf.String()
		if len(tail) > 400 {
			tail = tail[len(tail)-400:]
		}
		return nil, fmt.Errorf("%w: %s", model.ErrAudioConversion, tail)
	}
	return out.Bytes(), nil
}
```

- [ ] **Step 3: Verify** — `go test ./internal/media/ -v` PASS (SKIP if no ffmpeg locally; CI/container has it).
- [ ] **Step 4: Commit** — `git commit -am "feat: ffmpeg ogg/opus audio conversion"`

---

### Task 7: proto message builders (pure)

**Files:**
- Create: `internal/wa/build.go`, `internal/wa/build_test.go`

**Interfaces:**
- Consumes: `whatsmeow.UploadResponse` (fields `URL, DirectPath, MediaKey, FileEncSHA256, FileSHA256, FileLength`).
- Produces:

```go
func BuildText(text, quotedID string) *waE2E.Message
func BuildMedia(up whatsmeow.UploadResponse, mediaType, mimeType, caption, fileName string) (*waE2E.Message, error) // mediaType: image|video|document
func BuildAudio(up whatsmeow.UploadResponse) *waE2E.Message // PTT ogg/opus
func UploadKind(mediaType string) (whatsmeow.MediaType, error) // image→MediaImage, video→MediaVideo, document→MediaDocument
```

- [ ] **Step 1: Failing test** — `internal/wa/build_test.go`

```go
package wa

import (
	"testing"

	"go.mau.fi/whatsmeow"
)

func TestBuildTextPlain(t *testing.T) {
	m := BuildText("oi", "")
	if m.GetConversation() != "oi" {
		t.Fatalf("bad: %v", m)
	}
}

func TestBuildTextQuoted(t *testing.T) {
	m := BuildText("oi", "MSGID")
	ext := m.GetExtendedTextMessage()
	if ext.GetText() != "oi" || ext.GetContextInfo().GetStanzaID() != "MSGID" {
		t.Fatalf("bad quoted: %v", m)
	}
}

func TestBuildMediaImage(t *testing.T) {
	up := whatsmeow.UploadResponse{URL: "u", DirectPath: "d", FileLength: 5}
	m, err := BuildMedia(up, "image", "image/jpeg", "legenda", "")
	if err != nil {
		t.Fatal(err)
	}
	img := m.GetImageMessage()
	if img.GetURL() != "u" || img.GetMimetype() != "image/jpeg" || img.GetCaption() != "legenda" {
		t.Fatalf("bad image: %v", m)
	}
}

func TestBuildMediaBadType(t *testing.T) {
	if _, err := BuildMedia(whatsmeow.UploadResponse{}, "gif", "x", "", ""); err == nil {
		t.Fatal("expected error")
	}
}

func TestBuildAudioIsPTT(t *testing.T) {
	m := BuildAudio(whatsmeow.UploadResponse{URL: "u"})
	if !m.GetAudioMessage().GetPTT() || m.GetAudioMessage().GetMimetype() != "audio/ogg; codecs=opus" {
		t.Fatalf("bad audio: %v", m)
	}
}
```

- [ ] **Step 2: Implement** — `internal/wa/build.go`

```go
package wa

import (
	"fmt"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"github.com/zapprobr/zapgate/internal/model"
)

func BuildText(text, quotedID string) *waE2E.Message {
	if quotedID == "" {
		return &waE2E.Message{Conversation: proto.String(text)}
	}
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String(text),
		ContextInfo: &waE2E.ContextInfo{
			StanzaID:      proto.String(quotedID),
			QuotedMessage: &waE2E.Message{Conversation: proto.String("")},
		},
	}}
}

func UploadKind(mediaType string) (whatsmeow.MediaType, error) {
	switch mediaType {
	case "image":
		return whatsmeow.MediaImage, nil
	case "video":
		return whatsmeow.MediaVideo, nil
	case "document":
		return whatsmeow.MediaDocument, nil
	default:
		return "", fmt.Errorf("%w: mediaType must be image|video|document", model.ErrBadRequest)
	}
}

func BuildMedia(up whatsmeow.UploadResponse, mediaType, mimeType, caption, fileName string) (*waE2E.Message, error) {
	switch mediaType {
	case "image":
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
			FileLength: proto.Uint64(up.FileLength), Mimetype: proto.String(mimeType),
			Caption: proto.String(caption),
		}}, nil
	case "video":
		return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
			FileLength: proto.Uint64(up.FileLength), Mimetype: proto.String(mimeType),
			Caption: proto.String(caption),
		}}, nil
	case "document":
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
			FileLength: proto.Uint64(up.FileLength), Mimetype: proto.String(mimeType),
			FileName: proto.String(fileName), Caption: proto.String(caption),
		}}, nil
	default:
		return nil, fmt.Errorf("%w: mediaType must be image|video|document", model.ErrBadRequest)
	}
}

func BuildAudio(up whatsmeow.UploadResponse) *waE2E.Message {
	return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
		URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
		MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
		FileLength: proto.Uint64(up.FileLength),
		Mimetype:   proto.String("audio/ogg; codecs=opus"),
		PTT:        proto.Bool(true),
	}}
}
```

> Note: if the installed whatsmeow version renames proto fields (e.g. `StanzaID` vs `StanzaId`), follow the compiler — check `pkg.go.dev/go.mau.fi/whatsmeow/proto/waE2E` for the pinned version. Do not downgrade the lib to match this plan.

- [ ] **Step 3: Verify** — `go test ./internal/wa/ -v` PASS.
- [ ] **Step 4: Commit** — `git commit -am "feat: proto message builders for text, media and PTT audio"`

---

### Task 8: event mapping (whatsmeow events → model.Event, pure)

**Files:**
- Create: `internal/wa/events.go`, `internal/wa/events_test.go`

**Interfaces:**
- Produces:

```go
func MapMessage(instance string, evt *events.Message) (model.Event, *model.MediaKeys)
// -> Event "message.received" (or "message.sent" when evt.Info.IsFromMe) with model.MessageData;
//    MediaKeys != nil when the message carries downloadable media.
func MapReceipt(instance string, evt *events.Receipt) []model.Event // "message.status", one per MessageID; empty for unsupported receipt types
```

- [ ] **Step 1: Failing tests** — `internal/wa/events_test.go`

```go
package wa

import (
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/zapprobr/zapgate/internal/model"
)

func msgInfo(fromMe bool) types.MessageInfo {
	return types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat:     types.NewJID("5511888888888", types.DefaultUserServer),
			Sender:   types.NewJID("5511999999999", types.DefaultUserServer),
			IsFromMe: fromMe,
		},
		ID:        "MSG1",
		PushName:  "Rafael",
		Timestamp: time.Unix(1751545200, 0),
	}
}

func TestMapTextMessage(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false),
		Message: &waE2E.Message{Conversation: proto.String("olá")}}
	e, mk := MapMessage("inst", evt)
	if e.Event != "message.received" || e.Instance != "inst" {
		t.Fatalf("envelope: %+v", e)
	}
	d := e.Data.(model.MessageData)
	if d.Text != "olá" || d.Type != "text" || d.ID != "MSG1" || d.SenderName != "Rafael" || d.IsGroup {
		t.Fatalf("data: %+v", d)
	}
	if mk != nil {
		t.Fatal("text message must not produce media keys")
	}
}

func TestMapFromMeIsMessageSent(t *testing.T) {
	evt := &events.Message{Info: msgInfo(true),
		Message: &waE2E.Message{Conversation: proto.String("x")}}
	e, _ := MapMessage("inst", evt)
	if e.Event != "message.sent" {
		t.Fatalf("want message.sent, got %s", e.Event)
	}
}

func TestMapImageMessageProducesMediaKeys(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{
			URL: proto.String("u"), DirectPath: proto.String("/dp"),
			MediaKey: []byte{1}, FileEncSHA256: []byte{2}, FileSHA256: []byte{3},
			FileLength: proto.Uint64(99), Mimetype: proto.String("image/jpeg"),
			Caption: proto.String("legenda"),
		}}}
	e, mk := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.Type != "image" || d.Text != "legenda" || d.Media == nil || d.Media.MimeType != "image/jpeg" {
		t.Fatalf("data: %+v", d)
	}
	if mk == nil || mk.DirectPath != "/dp" || mk.MediaType != "image" || mk.FileLength != 99 {
		t.Fatalf("mk: %+v", mk)
	}
}

func TestMapReceiptRead(t *testing.T) {
	evt := &events.Receipt{
		MessageSource: types.MessageSource{Chat: types.NewJID("5511888888888", types.DefaultUserServer)},
		MessageIDs:    []types.MessageID{"A", "B"},
		Type:          types.ReceiptTypeRead,
	}
	evs := MapReceipt("inst", evt)
	if len(evs) != 2 || evs[0].Event != "message.status" {
		t.Fatalf("evs: %+v", evs)
	}
	if evs[0].Data.(model.StatusData).Status != "read" {
		t.Fatalf("status: %+v", evs[0].Data)
	}
}
```

- [ ] **Step 2: Implement** — `internal/wa/events.go`

```go
package wa

import (
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/zapprobr/zapgate/internal/model"
)

func MapMessage(instance string, evt *events.Message) (model.Event, *model.MediaKeys) {
	info := evt.Info
	d := model.MessageData{
		ID:         info.ID,
		From:       info.Sender.ToNonAD().String(),
		To:         info.Chat.ToNonAD().String(),
		IsGroup:    info.Chat.Server == types.GroupServer,
		SenderName: info.PushName,
		Timestamp:  info.Timestamp.Unix(),
	}
	var mk *model.MediaKeys
	msg := evt.Message
	switch {
	case msg.GetConversation() != "":
		d.Type, d.Text = "text", msg.GetConversation()
	case msg.GetExtendedTextMessage() != nil:
		ext := msg.GetExtendedTextMessage()
		d.Type, d.Text = "text", ext.GetText()
		d.QuotedID = ext.GetContextInfo().GetStanzaID()
	case msg.GetImageMessage() != nil:
		m := msg.GetImageMessage()
		d.Type, d.Text = "image", m.GetCaption()
		d.Media, mk = mediaParts(instance, info.ID, "image", m.GetMimetype(), "", m)
	case msg.GetVideoMessage() != nil:
		m := msg.GetVideoMessage()
		d.Type, d.Text = "video", m.GetCaption()
		d.Media, mk = mediaParts(instance, info.ID, "video", m.GetMimetype(), "", m)
	case msg.GetAudioMessage() != nil:
		m := msg.GetAudioMessage()
		d.Type = "audio"
		d.Media, mk = mediaParts(instance, info.ID, "audio", m.GetMimetype(), "", m)
	case msg.GetDocumentMessage() != nil:
		m := msg.GetDocumentMessage()
		d.Type, d.Text = "document", m.GetCaption()
		d.Media, mk = mediaParts(instance, info.ID, "document", m.GetMimetype(), m.GetFileName(), m)
	case msg.GetStickerMessage() != nil:
		m := msg.GetStickerMessage()
		d.Type = "sticker"
		d.Media, mk = mediaParts(instance, info.ID, "sticker", m.GetMimetype(), "", m)
	default:
		d.Type = "other"
	}
	name := "message.received"
	if info.IsFromMe {
		name = "message.sent"
	}
	return model.Event{Event: name, Instance: instance, Timestamp: info.Timestamp.Unix(), Data: d}, mk
}

type downloadable interface {
	GetDirectPath() string
	GetMediaKey() []byte
	GetFileEncSHA256() []byte
	GetFileSHA256() []byte
	GetFileLength() uint64
}

var _ downloadable = (*waE2E.ImageMessage)(nil)

func mediaParts(instance, msgID, mediaType, mime, fileName string, m downloadable) (*model.MediaInfo, *model.MediaKeys) {
	info := &model.MediaInfo{MimeType: mime, FileName: fileName, Size: m.GetFileLength()}
	mk := &model.MediaKeys{
		MessageID: msgID, Instance: instance, DirectPath: m.GetDirectPath(),
		MediaKey: m.GetMediaKey(), FileEncSHA256: m.GetFileEncSHA256(), FileSHA256: m.GetFileSHA256(),
		FileLength: m.GetFileLength(), MediaType: mediaType, MimeType: mime, FileName: fileName,
	}
	return info, mk
}

func MapReceipt(instance string, evt *events.Receipt) []model.Event {
	var status string
	switch evt.Type {
	case types.ReceiptTypeDelivered:
		status = "delivered"
	case types.ReceiptTypeRead:
		status = "read"
	default:
		return nil
	}
	out := make([]model.Event, 0, len(evt.MessageIDs))
	for _, id := range evt.MessageIDs {
		out = append(out, model.Event{
			Event: "message.status", Instance: instance, Timestamp: evt.Timestamp.Unix(),
			Data: model.StatusData{ID: string(id), To: evt.Chat.ToNonAD().String(), Status: status},
		})
	}
	return out
}
```

- [ ] **Step 3: Verify** — `go test ./internal/wa/ -v` PASS.
- [ ] **Step 4: Commit** — `git commit -am "feat: map whatsmeow events to clean webhook events"`

---

### Task 9: manager (session registry + whatsmeow lifecycle + send/download)

This is the largest task; it is thin glue over the pure functions from Tasks 4/7/8. Unit tests cover the registry logic via a constructor that skips whatsmeow; WhatsApp behavior itself is covered by the E2E checklist (Task 12).

**Files:**
- Create: `internal/wa/manager.go`, `internal/wa/manager_test.go`

**Interfaces:**
- Consumes: `store.Store`, `webhook.Dispatcher`, builders/mappers from Tasks 4/7/8.
- Produces (implemented by `*Manager`, consumed by server in Task 10):

```go
func NewManager(st *store.Store, disp *webhook.Dispatcher, databaseURL string) (*Manager, error) // opens whatsmeow sqlstore container
func (m *Manager) BootReconnect(ctx context.Context)                    // parallel reconnect of saved sessions
func (m *Manager) Create(ctx, name, webhookURL string) (model.Instance, error)
func (m *Manager) List(ctx) ([]model.Instance, error)
func (m *Manager) Get(ctx, name string) (model.Instance, error)
func (m *Manager) QR(ctx, name string) (string, []byte, error)          // raw + PNG
func (m *Manager) Logout(ctx, name string) error
func (m *Manager) Delete(ctx, name string) error
func (m *Manager) SetWebhook(ctx, name, url string) error
func (m *Manager) SendText(ctx, name, to, text, quotedID string) (model.SendResult, error)
func (m *Manager) SendMedia(ctx, name, to, mediaType, mimeType, caption, fileName string, data []byte) (model.SendResult, error)
func (m *Manager) SendAudio(ctx, name, to string, data []byte) (model.SendResult, error)
func (m *Manager) Media(ctx, name, messageID string) (data []byte, mime, fileName string, err error)
func (m *Manager) Health() (connected, total int)
func (m *Manager) Shutdown()                                            // disconnect all clients
```

- [ ] **Step 1: Failing registry tests** — `internal/wa/manager_test.go`

```go
package wa

import (
	"testing"

	"github.com/zapprobr/zapgate/internal/model"
)

// newTestManager builds a Manager with no whatsmeow container and no store,
// exercising only the in-memory registry paths.
func newTestManager() *Manager {
	return &Manager{sessions: map[string]*session{}}
}

func TestHealthCounts(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusConnected}
	m.sessions["b"] = &session{status: model.StatusQRPending}
	c, tot := m.Health()
	if c != 1 || tot != 2 {
		t.Fatalf("got %d/%d", c, tot)
	}
}

func TestSendTextNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.SendText(t.Context(), "a", "5511999999999", "oi", ""); err != model.ErrNotConnected {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestSendTextUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.SendText(t.Context(), "ghost", "5511999999999", "oi", ""); err != model.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestQRNotPending(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusConnected}
	if _, _, err := m.QR(t.Context(), "a"); err != model.ErrNoQR {
		t.Fatalf("want ErrNoQR, got %v", err)
	}
}
```

- [ ] **Step 2: Implement** — `internal/wa/manager.go` (run `go get github.com/skip2/go-qrcode github.com/lib/pq`)

```go
package wa

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/skip2/go-qrcode"
	_ "github.com/lib/pq"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/zapprobr/zapgate/internal/model"
	"github.com/zapprobr/zapgate/internal/store"
	"github.com/zapprobr/zapgate/internal/webhook"
)

type session struct {
	mu          sync.RWMutex
	name        string
	webhookURL  string
	client      *whatsmeow.Client
	status      model.Status
	qrCode      string
	phone       string
	connectedAt *time.Time
	cancelQR    context.CancelFunc
}

func (s *session) snapshot() model.Instance {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return model.Instance{Name: s.name, WebhookURL: s.webhookURL, Status: s.status,
		Phone: s.phone, ConnectedAt: s.connectedAt}
}

func (s *session) setStatus(st model.Status) {
	s.mu.Lock()
	s.status = st
	if st == model.StatusConnected {
		now := time.Now()
		s.connectedAt = &now
	}
	s.mu.Unlock()
}

type Manager struct {
	mu        sync.RWMutex
	sessions  map[string]*session
	store     *store.Store
	disp      *webhook.Dispatcher
	container *sqlstore.Container
}

func NewManager(st *store.Store, disp *webhook.Dispatcher, databaseURL string) (*Manager, error) {
	container, err := sqlstore.New(context.Background(), "postgres", databaseURL, waLog.Stdout("whatsmeow-db", "WARN", false))
	if err != nil {
		return nil, fmt.Errorf("open whatsmeow sqlstore: %w", err)
	}
	return &Manager{sessions: map[string]*session{}, store: st, disp: disp, container: container}, nil
}

func (m *Manager) get(name string) (*session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[name]
	if !ok {
		return nil, model.ErrNotFound
	}
	return s, nil
}

func (m *Manager) emit(s *session, evt model.Event) {
	s.mu.RLock()
	url := s.webhookURL
	s.mu.RUnlock()
	m.disp.Enqueue(s.name, url, evt)
}

// --- lifecycle ---

func (m *Manager) Create(ctx context.Context, name, webhookURL string) (model.Instance, error) {
	if err := m.store.CreateInstance(ctx, name, webhookURL); err != nil {
		return model.Instance{}, err
	}
	s := &session{name: name, webhookURL: webhookURL, status: model.StatusConnecting}
	m.mu.Lock()
	m.sessions[name] = s
	m.mu.Unlock()
	go m.connect(s, "")
	return s.snapshot(), nil
}

// connect builds the whatsmeow client for a session. deviceJID != "" tries to
// reuse a stored device (reconnect without QR); otherwise a new device + QR flow.
func (m *Manager) connect(s *session, deviceJID string) {
	ctx := context.Background()
	var dev *waStoreDevice
	if deviceJID != "" {
		jid, err := types.ParseJID(deviceJID)
		if err == nil {
			d, err := m.container.GetDevice(ctx, jid)
			if err == nil && d != nil {
				dev = d
			}
		}
	}
	if dev == nil {
		dev = m.container.NewDevice()
	}
	client := whatsmeow.NewClient(dev, waLog.Stdout("wa-"+s.name, "WARN", false))
	client.AddEventHandler(func(raw any) { m.handleEvent(s, raw) })
	s.mu.Lock()
	s.client = client
	s.mu.Unlock()

	if client.Store.ID == nil {
		qrCtx, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		s.cancelQR = cancel
		s.mu.Unlock()
		qrChan, _ := client.GetQRChannel(qrCtx)
		if err := client.Connect(); err != nil {
			slog.Error("connect failed", "instance", s.name, "err", err)
			s.setStatus(model.StatusDisconnected)
			return
		}
		for evt := range qrChan {
			switch evt.Event {
			case "code":
				s.mu.Lock()
				s.qrCode = evt.Code
				s.status = model.StatusQRPending
				s.mu.Unlock()
				png, _ := qrcode.Encode(evt.Code, qrcode.Medium, 256)
				m.emit(s, model.Event{Event: "qr.updated", Instance: s.name, Timestamp: time.Now().Unix(),
					Data: model.QRData{QR: evt.Code, PNG: b64(png)}})
			case "success":
				// events.Connected handler finalizes state
			default: // timeout, error
				s.setStatus(model.StatusDisconnected)
			}
		}
		return
	}
	s.setStatus(model.StatusConnecting)
	if err := client.Connect(); err != nil {
		slog.Error("reconnect failed", "instance", s.name, "err", err)
		s.setStatus(model.StatusDisconnected)
	}
	// whatsmeow auto-reconnects from here (EnableAutoReconnect is on by default)
}

func (m *Manager) handleEvent(s *session, raw any) {
	switch evt := raw.(type) {
	case *events.Connected:
		s.mu.Lock()
		s.qrCode = ""
		if s.client.Store.ID != nil {
			s.phone = s.client.Store.ID.User
		}
		s.mu.Unlock()
		s.setStatus(model.StatusConnected)
		if s.client.Store.ID != nil {
			_ = m.store.SetDeviceJID(context.Background(), s.name, s.client.Store.ID.ToNonAD().String())
		}
		m.emit(s, model.Event{Event: "connection.update", Instance: s.name, Timestamp: time.Now().Unix(),
			Data: model.ConnectionData{Status: model.StatusConnected, Phone: s.snapshot().Phone}})
	case *events.Disconnected:
		s.setStatus(model.StatusConnecting) // lib auto-reconnects
		m.emit(s, model.Event{Event: "connection.update", Instance: s.name, Timestamp: time.Now().Unix(),
			Data: model.ConnectionData{Status: model.StatusConnecting, Reason: "transport disconnected"}})
	case *events.LoggedOut:
		s.setStatus(model.StatusDisconnected)
		m.emit(s, model.Event{Event: "connection.update", Instance: s.name, Timestamp: time.Now().Unix(),
			Data: model.ConnectionData{Status: model.StatusDisconnected, Reason: "logged out from phone"}})
	case *events.Message:
		e, mk := MapMessage(s.name, evt)
		if mk != nil {
			if err := m.store.SaveMediaKeys(context.Background(), *mk); err != nil {
				slog.Error("save media keys", "instance", s.name, "err", err)
			}
		}
		m.emit(s, e)
	case *events.Receipt:
		for _, e := range MapReceipt(s.name, evt) {
			m.emit(s, e)
		}
	}
}

func (m *Manager) BootReconnect(ctx context.Context) {
	rows, err := m.store.ListInstances(ctx)
	if err != nil {
		slog.Error("boot: list instances", "err", err)
		return
	}
	for _, r := range rows {
		s := &session{name: r.Name, webhookURL: r.WebhookURL, status: model.StatusConnecting}
		m.mu.Lock()
		m.sessions[r.Name] = s
		m.mu.Unlock()
		go m.connect(s, r.DeviceJID)
	}
}

func (m *Manager) List(ctx context.Context) ([]model.Instance, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]model.Instance, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s.snapshot())
	}
	return out, nil
}

func (m *Manager) Get(ctx context.Context, name string) (model.Instance, error) {
	s, err := m.get(name)
	if err != nil {
		return model.Instance{}, err
	}
	return s.snapshot(), nil
}

func (m *Manager) QR(ctx context.Context, name string) (string, []byte, error) {
	s, err := m.get(name)
	if err != nil {
		return "", nil, err
	}
	s.mu.RLock()
	code, status := s.qrCode, s.status
	s.mu.RUnlock()
	if status != model.StatusQRPending || code == "" {
		return "", nil, model.ErrNoQR
	}
	png, err := qrcode.Encode(code, qrcode.Medium, 256)
	return code, png, err
}

func (m *Manager) Logout(ctx context.Context, name string) error {
	s, err := m.get(name)
	if err != nil {
		return err
	}
	s.mu.RLock()
	client, cancel := s.client, s.cancelQR
	s.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
	if client != nil {
		_ = client.Logout(ctx)
		client.Disconnect()
	}
	_ = m.store.SetDeviceJID(ctx, name, "")
	s.setStatus(model.StatusDisconnected)
	return nil
}

func (m *Manager) Delete(ctx context.Context, name string) error {
	if err := m.Logout(ctx, name); err != nil {
		return err
	}
	s, _ := m.get(name)
	if s != nil {
		s.mu.RLock()
		client := s.client
		s.mu.RUnlock()
		if client != nil && client.Store != nil {
			_ = client.Store.Delete(ctx)
		}
	}
	m.mu.Lock()
	delete(m.sessions, name)
	m.mu.Unlock()
	return m.store.DeleteInstance(ctx, name)
}

func (m *Manager) SetWebhook(ctx context.Context, name, url string) error {
	s, err := m.get(name)
	if err != nil {
		return err
	}
	if err := m.store.SetWebhook(ctx, name, url); err != nil {
		return err
	}
	s.mu.Lock()
	s.webhookURL = url
	s.mu.Unlock()
	return nil
}

// --- sending ---

func (m *Manager) connectedClient(name string) (*session, *whatsmeow.Client, error) {
	s, err := m.get(name)
	if err != nil {
		return nil, nil, err
	}
	s.mu.RLock()
	client, status := s.client, s.status
	s.mu.RUnlock()
	if status != model.StatusConnected || client == nil {
		return nil, nil, model.ErrNotConnected
	}
	return s, client, nil
}

func (m *Manager) SendText(ctx context.Context, name, to, text, quotedID string) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	jid, err := ToJID(to)
	if err != nil {
		return model.SendResult{}, err
	}
	resp, err := client.SendMessage(ctx, jid, BuildText(text, quotedID))
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

func (m *Manager) SendMedia(ctx context.Context, name, to, mediaType, mimeType, caption, fileName string, data []byte) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	jid, err := ToJID(to)
	if err != nil {
		return model.SendResult{}, err
	}
	kind, err := UploadKind(mediaType)
	if err != nil {
		return model.SendResult{}, err
	}
	up, err := client.Upload(ctx, data, kind)
	if err != nil {
		return model.SendResult{}, fmt.Errorf("upload: %w", err)
	}
	msg, err := BuildMedia(up, mediaType, mimeType, caption, fileName)
	if err != nil {
		return model.SendResult{}, err
	}
	resp, err := client.SendMessage(ctx, jid, msg)
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

func (m *Manager) SendAudio(ctx context.Context, name, to string, oggOpus []byte) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	jid, err := ToJID(to)
	if err != nil {
		return model.SendResult{}, err
	}
	up, err := client.Upload(ctx, oggOpus, whatsmeow.MediaAudio)
	if err != nil {
		return model.SendResult{}, fmt.Errorf("upload: %w", err)
	}
	resp, err := client.SendMessage(ctx, jid, BuildAudio(up))
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

// --- media download ---

var mediaTypeMap = map[string]whatsmeow.MediaType{
	"image": whatsmeow.MediaImage, "video": whatsmeow.MediaVideo,
	"audio": whatsmeow.MediaAudio, "document": whatsmeow.MediaDocument,
	"sticker": whatsmeow.MediaImage,
}

func (m *Manager) Media(ctx context.Context, name, messageID string) ([]byte, string, string, error) {
	s, err := m.get(name)
	if err != nil {
		return nil, "", "", err
	}
	mk, err := m.store.GetMediaKeys(ctx, name, messageID)
	if err != nil {
		return nil, "", "", err
	}
	s.mu.RLock()
	client := s.client
	s.mu.RUnlock()
	if client == nil {
		return nil, "", "", model.ErrNotConnected
	}
	data, err := client.DownloadMediaWithPath(ctx, mk.DirectPath, mk.FileEncSHA256, mk.FileSHA256,
		mk.MediaKey, int(mk.FileLength), mediaTypeMap[mk.MediaType], "")
	if err != nil {
		return nil, "", "", fmt.Errorf("download: %w", err)
	}
	return data, mk.MimeType, mk.FileName, nil
}

// --- ops ---

func (m *Manager) Health() (connected, total int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.sessions {
		total++
		if s.snapshot().Status == model.StatusConnected {
			connected++
		}
	}
	return connected, total
}

func (m *Manager) Shutdown() {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.sessions {
		s.mu.RLock()
		client, cancel := s.client, s.cancelQR
		s.mu.RUnlock()
		if cancel != nil {
			cancel()
		}
		if client != nil {
			client.Disconnect()
		}
	}
}

func b64(b []byte) string { /* base64.StdEncoding.EncodeToString */ return base64Encode(b) }
```

Add helpers at the bottom (real code, not the comment): `import "encoding/base64"` and `func base64Encode(b []byte) string { return base64.StdEncoding.EncodeToString(b) }` — or inline `base64.StdEncoding.EncodeToString` directly at call sites and delete `b64`. Also define the alias used above:

```go
// waStoreDevice aliases whatsmeow's device store type so connect() reads cleanly.
type waStoreDevice = waStore.Device // import waStore "go.mau.fi/whatsmeow/store"
```

> Compiler-driven adjustments expected here (whatsmeow API surface moves between versions): `GetDevice` signature, `DownloadMediaWithPath` parameter order, `SendResponse` fields. Fix against the pinned version; keep the Manager surface (the `Produces` block) stable because Task 10 depends on it.

- [ ] **Step 3: Verify** — `go build ./... ; go test ./internal/wa/ -v` PASS.
- [ ] **Step 4: Commit** — `git commit -am "feat: whatsmeow session manager with lifecycle, send and media download"`

---

### Task 10: HTTP server (all routes + auth + error mapping)

**Files:**
- Modify: `internal/server/server.go`
- Create: `internal/server/routes_test.go`

**Interfaces:**
- Consumes: the full Manager surface from Task 9 (expand the `Manager` interface in `server.go` to match it exactly, minus `BootReconnect`/`Shutdown`).
- Produces: complete REST API per spec section 4.

- [ ] **Step 1: Failing tests with a fake manager** — `internal/server/routes_test.go`

```go
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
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
func (f *fakeManager) Logout(context.Context, string) error       { return nil }
func (f *fakeManager) Delete(context.Context, string) error       { return nil }
func (f *fakeManager) SetWebhook(context.Context, string, string) error { return nil }
func (f *fakeManager) SendText(_ context.Context, name, to, text, q string) (model.SendResult, error) {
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
func (f *fakeManager) Media(_ context.Context, name, id string) ([]byte, string, string, error) {
	if id == "gone" {
		return nil, "", "", model.ErrNotFound
	}
	return []byte("bytes"), "image/jpeg", "f.jpg", nil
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
	rec, _ = do(t, ts, "POST", "/instances", "secret", map[string]string{"name": "", "webhookUrl": ""})
	if rec.Code != 422 {
		t.Fatalf("want 422 for missing fields, got %d", rec.Code)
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
	rec, _ = do(t, ts, "POST", "/instances/on/messages/text", "secret", map[string]string{"to": "", "text": ""})
	if rec.Code != 422 {
		t.Fatalf("want 422, got %d", rec.Code)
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
	rec, _ = do(t, ts, "GET", "/instances/a/messages/gone/media", "secret", nil)
	if rec.Code != 404 {
		t.Fatalf("want 404, got %d", rec.Code)
	}
}
```

- [ ] **Step 2: Implement full server** — replace `internal/server/server.go`

```go
package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/zapprobr/zapgate/internal/model"
)

type Manager interface {
	Health() (connected, total int)
	Create(ctx context.Context, name, webhookURL string) (model.Instance, error)
	List(ctx context.Context) ([]model.Instance, error)
	Get(ctx context.Context, name string) (model.Instance, error)
	QR(ctx context.Context, name string) (string, []byte, error)
	Logout(ctx context.Context, name string) error
	Delete(ctx context.Context, name string) error
	SetWebhook(ctx context.Context, name, url string) error
	SendText(ctx context.Context, name, to, text, quotedID string) (model.SendResult, error)
	SendMedia(ctx context.Context, name, to, mediaType, mimeType, caption, fileName string, data []byte) (model.SendResult, error)
	SendAudio(ctx context.Context, name, to string, data []byte) (model.SendResult, error)
	Media(ctx context.Context, name, messageID string) ([]byte, string, string, error)
}

type Deps struct {
	APIKey  string
	Manager Manager
	Port    string
}

const maxBody = 64 << 20 // 64 MB (media base64)

func New(d Deps) *http.Server {
	r := chi.NewRouter()

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		connected, total := 0, 0
		if d.Manager != nil {
			connected, total = d.Manager.Health()
		}
		writeJSON(w, 200, map[string]any{"status": "ok",
			"instances": map[string]int{"connected": connected, "total": total}})
	})

	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Header.Get("X-Api-Key") != d.APIKey {
					writeErr(w, 401, "unauthorized", "missing or invalid X-Api-Key")
					return
				}
				req.Body = http.MaxBytesReader(w, req.Body, maxBody)
				next.ServeHTTP(w, req)
			})
		})

		r.Post("/instances", func(w http.ResponseWriter, req *http.Request) {
			var body struct{ Name, WebhookURL string `json:"name"` }
			// NOTE: struct tags per-field, see full decl below
			_ = body
		})
		// (full handlers below)
	})

	return &http.Server{Addr: ":" + d.Port, Handler: r}
}
```

The skeleton above is only to show middleware placement — write the handlers fully:

```go
		r.Post("/instances", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				Name       string `json:"name"`
				WebhookURL string `json:"webhookUrl"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Name == "" || body.WebhookURL == "" {
				writeErr(w, 422, "invalid_body", "name and webhookUrl are required")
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
			if err := d.Manager.SetWebhook(req.Context(), chi.URLParam(req, "name"), body.WebhookURL); err != nil {
				mapErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]string{"status": "updated"})
		})

		r.Post("/instances/{name}/messages/text", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				To       string `json:"to"`
				Text     string `json:"text"`
				QuotedID string `json:"quotedId"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" || body.Text == "" {
				writeErr(w, 422, "invalid_body", "to and text are required")
				return
			}
			res, err := d.Manager.SendText(req.Context(), chi.URLParam(req, "name"), body.To, body.Text, body.QuotedID)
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
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.To == "" || body.MediaType == "" {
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
			res, err := d.Manager.SendAudio(req.Context(), chi.URLParam(req, "name"), body.To, data)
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
```

Helpers (same file):

```go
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
		resp, err := http.Get(url)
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
	case errors.Is(err, model.ErrNoQR):
		writeErr(w, 404, "no_qr_pending", err.Error())
	case errors.Is(err, model.ErrAudioConversion):
		writeErr(w, 422, "audio_conversion_failed", err.Error())
	case errors.Is(err, model.ErrBadRequest):
		writeErr(w, 422, "invalid_body", err.Error())
	default:
		writeErr(w, 502, "upstream_error", err.Error())
	}
}
```

Also add `"context"` to imports; keep `writeJSON`/`writeErr` from Task 1. **Audio conversion wiring:** `SendAudio` on the real Manager receives raw bytes; the server calls `media.ConvertToOpus` — move the conversion call into the audio handler:

```go
			ogg, err := media.ConvertToOpus(req.Context(), data)
			if err != nil {
				mapErr(w, err)
				return
			}
			res, err := d.Manager.SendAudio(req.Context(), chi.URLParam(req, "name"), body.To, ogg)
```

(import `github.com/zapprobr/zapgate/internal/media`; the fake manager tests are unaffected because the fake receives the converted bytes — in the route test for audio, if ffmpeg is unavailable the conversion fails; guard that specific test with the same `exec.LookPath("ffmpeg")` skip used in Task 6, or pass a tiny already-valid ogg fixture).

- [ ] **Step 3: Verify** — `go test ./internal/server/ -v` PASS; `go vet ./...` clean.
- [ ] **Step 4: Commit** — `git commit -am "feat: full REST API with auth and error envelope"`

---

### Task 11: main wiring — boot reconnect, purge loop, graceful shutdown

**Files:**
- Modify: `cmd/zapgate/main.go`
- Create: `.env.example`

**Interfaces:**
- Consumes: everything above.

- [ ] **Step 1: Implement** — `cmd/zapgate/main.go`

```go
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
```

- [ ] **Step 2: `.env.example`**

```
DATABASE_URL=postgres://zapgate:zapgate@localhost:5433/zapgate?sslmode=disable
API_KEY=change-me
PORT=8080
LOG_LEVEL=info
```

- [ ] **Step 3: Verify** — `go build ./...` OK; smoke run:

```powershell
docker compose -f docker-compose.dev.yml up -d
$env:DATABASE_URL='postgres://zapgate:zapgate@localhost:5433/zapgate?sslmode=disable'; $env:API_KEY='dev'; go run ./cmd/zapgate
```

Then `curl http://localhost:8080/health` → `{"status":"ok","instances":{"connected":0,"total":0}}`.

- [ ] **Step 4: Commit** — `git commit -am "feat: wire main with boot reconnect, purge loop and graceful shutdown"`

---

### Task 12: Dockerfile, README, E2E checklist

**Files:**
- Create: `Dockerfile`, `README.md`

- [ ] **Step 1: Dockerfile**

```dockerfile
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /zapgate ./cmd/zapgate

FROM alpine:3.20
RUN apk add --no-cache ffmpeg ca-certificates tzdata
COPY --from=build /zapgate /usr/local/bin/zapgate
EXPOSE 8080
ENTRYPOINT ["zapgate"]
```

- [ ] **Step 2: Verify image** — `docker build -t zapgate .` then run with envs pointing at the compose Postgres (use `host.docker.internal`); `curl /health` OK.

- [ ] **Step 3: README.md** — document: what ZapGate is (1 paragraph), envs, all routes with example curl for each, webhook envelope + all 5 event payloads (copy from spec section 5), retry semantics, the E2E release checklist below, and the "unofficial protocol / ban risk" disclaimer.

**E2E manual checklist (run before any release):**
1. `POST /instances` → `GET /qr` → scan with a test number → status becomes `connected`; `connection.update` webhook received.
2. Send text to another phone; verify delivery and `{id, timestamp}` response.
3. Send image (base64) with caption; send audio (mp3 via `url`) → arrives as voice note (PTT).
4. Receive text + image from the other phone → `message.received` webhooks; `GET .../media` downloads the image bytes.
5. Reply on the phone marks read → `message.status` with `read` arrives.
6. Kill network on server for 60s → status goes `connecting`, then auto-reconnects to `connected`.
7. Restart the container → session reconnects with no QR (device restored from Postgres).
8. `POST /logout` → status `disconnected`; `GET /qr` after re-`connect` shows new QR.

- [ ] **Step 4: Commit** — `git commit -am "feat: dockerfile and readme with e2e checklist"`

---

## Self-Review (done at plan-writing time)

- **Spec coverage:** all 12 routes (Task 10), 5 webhook events (Tasks 8-9), retry 1s/5s/25s (Task 5), ffmpeg PTT (Tasks 6+10), media download via stored keys (Tasks 3+9), boot reconnect + graceful shutdown + fail-fast Postgres (Task 11), Docker+ffmpeg (Task 12), 30-day media key purge (Tasks 3+11). Migration of the ZapPro backend is explicitly out of scope (spec §9, later phase).
- **Known risk (documented, not a placeholder):** whatsmeow's exact API surface (proto field names, `DownloadMediaWithPath`/`GetDevice` signatures) drifts between versions; Tasks 7 and 9 carry explicit "follow the compiler against the pinned version, keep the Produces surface stable" notes.
- **Type consistency:** Manager surface in Task 9 `Produces` matches the server interface and fake in Task 10 exactly (`SendText(ctx, name, to, text, quotedID)` etc.). `model.*` names used identically across Tasks 2-11.
