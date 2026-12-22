package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/zapprobr/zapgate/internal/call"
	"github.com/zapprobr/zapgate/internal/model"
)

type audioManager struct {
	*fakeManager
	bridge *call.Bridge
}

func (m audioManager) CallAudio(context.Context, string, string) (model.CallAudio, error) {
	return m.bridge, nil
}

func TestCallRoutes(t *testing.T) {
	h := New(Deps{APIKey: "k", Manager: &fakeManager{}}).Handler
	for _, tc := range []struct {
		path, body string
		want       int
	}{
		{"/instances/a/calls", `{"to":"5511999999999"}`, 201},
		{"/instances/a/calls", `{}`, 422},
		{"/instances/a/calls/c1/answer", ``, 409},
		{"/instances/a/calls/c1/hangup", ``, 200},
	} {
		req := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
		req.Header.Set("X-Api-Key", "k")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%s: %d, esperava %d: %s", tc.path, w.Code, tc.want, w.Body)
		}
	}
}

func TestCallAudioWebSocket(t *testing.T) {
	bridge := call.NewBridge()
	bridge.Start(nil, nil)
	srv := httptest.NewServer(New(Deps{APIKey: "k", Manager: audioManager{&fakeManager{}, bridge}}).Handler)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, srv.URL+"/instances/a/calls/c1/audio",
		&websocket.DialOptions{HTTPHeader: http.Header{"X-Api-Key": {"k"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	// cliente -> ligação
	if err := conn.Write(ctx, websocket.MessageBinary, make([]byte, 2*call.FrameSamples)); err != nil {
		t.Fatal(err)
	}
	for {
		if f, _ := bridge.ReadFrame(); f != nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("audio do cliente nao chegou")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// ligação -> cliente (o servidor já está ouvindo: leu o áudio acima)
	bridge.WriteFrame(make([]float32, call.FrameSamples))
	_, data, err := conn.Read(ctx)
	if err != nil || len(data) != 2*call.FrameSamples {
		t.Fatalf("len=%d err=%v", len(data), err)
	}
	bridge.Close()
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("esperava fechamento normal: %v", err)
	}
}
