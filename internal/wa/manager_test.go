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
