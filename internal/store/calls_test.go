package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/zapprobr/zapgate/internal/model"
)

func TestSaveAndGetCall(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defer s.DeleteInstance(ctx, "calls-test") //nolint:errcheck

	c := model.CallInfo{ID: "abc", Instance: "calls-test", Peer: "5511@s.whatsapp.net", Direction: "outbound",
		State: model.CallCalling, StartedAt: time.Now(), TranscriptStatus: model.TranscriptNone}
	if err := s.SaveCall(ctx, c); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	c.State, c.EndedAt, c.TranscriptStatus = model.CallEnded, &now, model.TranscriptDone
	c.Transcript = []model.TranscriptSegment{{Speaker: model.SpeakerContact, Start: 1, End: 2, Text: "olá"}}
	if err := s.SaveCall(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCall(ctx, "calls-test", "abc")
	if err != nil || got.State != model.CallEnded || got.EndedAt == nil || got.AnsweredAt != nil ||
		len(got.Transcript) != 1 || got.Transcript[0].Text != "olá" {
		t.Fatalf("got %+v err %v", got, err)
	}
	if _, err := s.GetCall(ctx, "calls-test", "nao-existe"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("esperava ErrNotFound: %v", err)
	}
}
