package wa

import (
	"errors"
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

// TestConnectUnknownInstance verifies Connect fails fast on an unknown
// instance name without touching m.store (nil here), so the not-found check
// must happen before any store access.
func TestConnectUnknownInstance(t *testing.T) {
	m := newTestManager()
	if err := m.Connect(t.Context(), "ghost"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

// TestConnectAlreadyConnected verifies Connect rejects a session that is
// already connected without touching m.store (nil here), so the status check
// must happen before any store access.
func TestConnectAlreadyConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusConnected}
	if err := m.Connect(t.Context(), "a"); !errors.Is(err, model.ErrBadRequest) {
		t.Fatalf("want ErrBadRequest, got %v", err)
	}
}
