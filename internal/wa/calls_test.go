package wa

import (
	"testing"

	"github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow"
	waStore "go.mau.fi/whatsmeow/store"
)

// O meowcaller acessa campos internos do whatsmeow por reflexão. Se uma
// atualização mudar esse layout, o build passa mas as ligações param.
func TestMeowcallerHookMatchesWhatsmeow(t *testing.T) {
	client := whatsmeow.NewClient(&waStore.Device{}, nil)
	if err := meowcaller.NewClient(client).HookError(); err != nil {
		t.Fatal(err)
	}
}
