package wa

import (
	"errors"
	"testing"

	"github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow"
	waStore "go.mau.fi/whatsmeow/store"

	"github.com/zapprobr/zapgate/internal/model"
)

// O meowcaller acessa campos internos do whatsmeow por reflexão. Se uma
// atualização mudar esse layout, o build passa mas as ligações param.
func TestMeowcallerHookMatchesWhatsmeow(t *testing.T) {
	client := whatsmeow.NewClient(&waStore.Device{}, nil)
	if err := meowcaller.NewClient(client).HookError(); err != nil {
		t.Fatal(err)
	}
}

func TestCallLimitPerInstance(t *testing.T) {
	m := &Manager{calls: &callState{opts: CallOptions{MaxPerInstance: 2}, active: map[string]map[*liveCall]struct{}{}}}
	a, b := &session{name: "a"}, &session{name: "b"}
	first, err := m.reserve(a, "1", "outbound", model.CallCalling)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.reserve(a, "2", "outbound", model.CallCalling); err != nil {
		t.Fatal(err)
	}
	if _, err := m.reserve(a, "3", "outbound", model.CallCalling); !errors.Is(err, model.ErrCallBusy) {
		t.Fatalf("esperava ocupado: %v", err)
	}
	if _, err := m.reserve(b, "3", "outbound", model.CallCalling); err != nil {
		t.Fatalf("outra instancia: %v", err)
	}
	m.release(first)
	if _, err := m.reserve(a, "3", "outbound", model.CallCalling); err != nil {
		t.Fatalf("vaga nao liberada: %v", err)
	}
}
