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
