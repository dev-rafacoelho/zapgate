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

	// Test upsert: save same (instance, message_id) with different values
	mk.MimeType = "image/png"
	mk.FileLength = 20
	if err := s.SaveMediaKeys(ctx, mk); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetMediaKeys(ctx, "a", "m1")
	if err != nil {
		t.Fatal(err)
	}
	if got.MimeType != "image/png" || got.FileLength != 20 {
		t.Fatalf("upsert failed: got MimeType=%s (want image/png), FileLength=%d (want 20)", got.MimeType, got.FileLength)
	}
}
