package webhook

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zapprobr/zapgate/internal/model"
)

func TestDeliversWithAPIKeyHeader(t *testing.T) {
	var gotKey atomic.Value
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey.Store(r.Header.Get("X-Api-Key"))
		var e model.Event
		_ = json.NewDecoder(r.Body).Decode(&e)
		if e.Event != "message.received" {
			t.Errorf("bad body event %q", e.Event)
		}
	}))
	defer ts.Close()
	d := New("k123", WithSleep(func(time.Duration) {}))
	d.Enqueue("a", ts.URL, model.Event{Event: "message.received", Instance: "a"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d.Shutdown(ctx)
	if gotKey.Load() != "k123" {
		t.Fatalf("X-Api-Key = %v", gotKey.Load())
	}
}

func TestRetrySchedule(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(500)
		}
	}))
	defer ts.Close()
	var mu sync.Mutex
	var slept []time.Duration
	d := New("k", WithSleep(func(t time.Duration) { mu.Lock(); slept = append(slept, t); mu.Unlock() }))
	d.Enqueue("a", ts.URL, model.Event{Event: "x", Instance: "a"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d.Shutdown(ctx)
	if calls.Load() != 3 {
		t.Fatalf("want 3 attempts, got %d", calls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(slept) != 2 || slept[0] != time.Second || slept[1] != 5*time.Second {
		t.Fatalf("bad sleeps %v", slept)
	}
}

func TestDropsAfterThreeFailures(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(500)
	}))
	defer ts.Close()
	d := New("k", WithSleep(func(time.Duration) {}))
	d.Enqueue("a", ts.URL, model.Event{Event: "x", Instance: "a"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d.Shutdown(ctx)
	if calls.Load() != 3 {
		t.Fatalf("want exactly 3 attempts, got %d", calls.Load())
	}
}
