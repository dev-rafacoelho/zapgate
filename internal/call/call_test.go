package call

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zapprobr/zapgate/internal/model"
)

func TestBridge(t *testing.T) {
	dir := t.TempDir()
	start := time.Now()
	agent, err := NewRecorder(filepath.Join(dir, "a.wav"), start)
	if err != nil {
		t.Fatal(err)
	}
	b := NewBridge()
	b.Write(make([]byte, 4*FrameSamples)) // antes do atendimento: descartado
	b.Start(agent, nil)
	if f, _ := b.ReadFrame(); f != nil {
		t.Fatal("audio anterior ao atendimento nao pode ser enviado")
	}
	frames, cancel := b.Listen()
	defer cancel()

	pcm := make([]byte, 2*FrameSamples)
	binary.LittleEndian.PutUint16(pcm, 16384)
	b.Write(pcm[:3]) // fragmento com byte ímpar
	b.Write(pcm[3:])
	f, err := b.ReadFrame()
	if err != nil || len(f) != FrameSamples || f[0] != 0.5 {
		t.Fatalf("frame: len=%d err=%v", len(f), err)
	}
	b.WriteFrame(f)
	if got := <-frames; len(got) != 2*FrameSamples {
		t.Fatalf("ouvinte recebeu %d bytes", len(got))
	}
	b.Write(make([]byte, 4*SampleRate))
	if len(b.pending) != maxBuffered {
		t.Fatalf("buffer sem limite: %d", len(b.pending))
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReadFrame(); err != io.EOF {
		t.Fatalf("esperava EOF, veio %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "a.wav"))
	if err != nil || info.Size() != wavHeaderSize+2*FrameSamples {
		t.Fatalf("wav: %v %v", info, err)
	}
}

func TestRecorderPadsSilence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	start := time.Now()
	r, err := NewRecorder(path, start)
	if err != nil {
		t.Fatal(err)
	}
	r.Write(make([]byte, 2*FrameSamples), start.Add(2*time.Second))
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if want := int64(wavHeaderSize + 2*2*SampleRate); info.Size() != want {
		t.Fatalf("size=%d want=%d", info.Size(), want)
	}
}

func TestConversationMergesSides(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer k" || r.FormValue("language") != "pt" {
			t.Errorf("request inesperada: %s", r.URL.Path)
		}
		if calls == 1 {
			io.WriteString(w, `{"segments":[{"start":0,"end":1,"text":" oi "},{"start":4,"end":5,"text":"tchau"}]}`)
			return
		}
		io.WriteString(w, `{"segments":[{"start":2,"end":3,"text":"ola"}]}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "a.wav"), filepath.Join(dir, "c.wav")}
	for _, p := range paths {
		r, err := NewRecorder(p, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		r.Write(make([]byte, 2*FrameSamples), time.Now())
		r.Close()
	}
	got, err := NewTranscriber(srv.URL+"/", "k", "whisper-1", "pt").Conversation(context.Background(), paths[0], paths[1])
	if err != nil {
		t.Fatal(err)
	}
	want := []model.TranscriptSegment{
		{Speaker: "agent", Start: 0, End: 1, Text: "oi"},
		{Speaker: "contact", Start: 2, End: 3, Text: "ola"},
		{Speaker: "agent", Start: 4, End: 5, Text: "tchau"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("segmento %d: %+v", i, got[i])
		}
	}
}
