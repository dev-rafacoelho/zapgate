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
	if _, err := m.SendText(t.Context(), "a", "5511999999999", "oi", "", true); err != model.ErrNotConnected {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestSendReactionNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.SendReaction(t.Context(), "a", "5511999999999", "MSGID", true, "", "👍"); err != model.ErrNotConnected {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestSendReactionUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.SendReaction(t.Context(), "ghost", "5511999999999", "MSGID", true, "", "👍"); err != model.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestRevokeMessageNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.RevokeMessage(t.Context(), "a", "5511999999999", "MSGID", true, ""); err != model.ErrNotConnected {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestEditMessageNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.EditMessage(t.Context(), "a", "5511999999999", "MSGID", "novo texto"); err != model.ErrNotConnected {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestEditMessageUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.EditMessage(t.Context(), "ghost", "5511999999999", "MSGID", "novo texto"); err != model.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestSendContactNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.SendContact(t.Context(), "a", "5511999999999", "Jane Doe", "5511988888888"); err != model.ErrNotConnected {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestRevokeMessageUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.RevokeMessage(t.Context(), "ghost", "5511999999999", "MSGID", true, ""); err != model.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestSendContactUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.SendContact(t.Context(), "ghost", "5511999999999", "Jane Doe", "5511988888888"); err != model.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestSendPresenceUnknownInstanceBadStateReturnsNotFound(t *testing.T) {
	// Existence/connection guard must win over content validation: an invalid
	// state on an unknown instance should surface as ErrNotFound, not
	// ErrBadRequest.
	m := newTestManager()
	if err := m.SendPresence(t.Context(), "ghost", "5511999999999", "dancing"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestSendPresenceNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if err := m.SendPresence(t.Context(), "a", "5511999999999", "composing"); err != model.ErrNotConnected {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestSendPresenceUnknownInstance(t *testing.T) {
	m := newTestManager()
	if err := m.SendPresence(t.Context(), "ghost", "5511999999999", "composing"); err != model.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestMarkReadNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if err := m.MarkRead(t.Context(), "a", "5511999999999", []string{"MSGID"}, ""); err != model.ErrNotConnected {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestMarkReadUnknownInstance(t *testing.T) {
	m := newTestManager()
	if err := m.MarkRead(t.Context(), "ghost", "5511999999999", []string{"MSGID"}, ""); err != model.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestSendTextUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.SendText(t.Context(), "ghost", "5511999999999", "oi", "", true); err != model.ErrNotFound {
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

func TestProfilePictureNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.ProfilePicture(t.Context(), "a", "5511999999999"); !errors.Is(err, model.ErrNotConnected) {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestProfilePictureUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.ProfilePicture(t.Context(), "ghost", "5511999999999"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestContactsNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.Contacts(t.Context(), "a"); !errors.Is(err, model.ErrNotConnected) {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestContactsUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.Contacts(t.Context(), "ghost"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCheckNumberNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.CheckNumber(t.Context(), "a", "5511999999999"); !errors.Is(err, model.ErrNotConnected) {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestCheckNumberUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.CheckNumber(t.Context(), "ghost", "5511999999999"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestGroupsNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.Groups(t.Context(), "a"); !errors.Is(err, model.ErrNotConnected) {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestGroupsUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.Groups(t.Context(), "ghost"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestGroupInfoNotConnected(t *testing.T) {
	m := newTestManager()
	m.sessions["a"] = &session{status: model.StatusQRPending}
	if _, err := m.GroupInfo(t.Context(), "a", "123456@g.us"); !errors.Is(err, model.ErrNotConnected) {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestGroupInfoUnknownInstance(t *testing.T) {
	m := newTestManager()
	if _, err := m.GroupInfo(t.Context(), "ghost", "123456@g.us"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}
