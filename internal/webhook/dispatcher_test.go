package webhook

import (
	"context"
	"encoding/json"
	"fmt"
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

// TestEnqueueDuringShutdownDoesNotPanic guards against the race where
// Enqueue reads d.closed and grabs a queue reference while holding d.mu,
// releases the lock, and then sends on that queue after Shutdown has
// closed it. The fix keeps the send under d.mu, so this must never panic.
func TestEnqueueDuringShutdownDoesNotPanic(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer ts.Close()

	d := New("k", WithSleep(func(time.Duration) {}))

	const goroutines = 50
	const iterations = 20

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func(g int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				instance := fmt.Sprintf("inst-%d-%d", g, i)
				d.Enqueue(instance, ts.URL, model.Event{Event: "x", Instance: instance})
			}
		}(g)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d.Shutdown(ctx)

	wg.Wait()
}

// TestMalformedURLDroppedWithoutPanic guards against the panic that used to
// happen when http.NewRequest failed on a malformed URL: req was nil, and the
// next line dereferenced it (req.Header.Set), crashing the worker goroutine
// and taking down the whole process. The fix checks err and drops the event
// instead. If deliver regresses, this test panics and fails the run.
func TestMalformedURLDroppedWithoutPanic(t *testing.T) {
	d := New("k", WithSleep(func(time.Duration) {}))
	d.Enqueue("a", "http://[::1]:namedport", model.Event{Event: "x", Instance: "a"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d.Shutdown(ctx)
}

// TestPerInstanceOrdering verifies that events enqueued for the same
// instance are delivered to the webhook in the order they were enqueued,
// since each instance is served by a single dedicated worker goroutine.
func TestPerInstanceOrdering(t *testing.T) {
	var mu sync.Mutex
	var received []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var e model.Event
		_ = json.NewDecoder(r.Body).Decode(&e)
		mu.Lock()
		received = append(received, e.Event)
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer ts.Close()

	d := New("k", WithSleep(func(time.Duration) {}))
	d.Enqueue("a", ts.URL, model.Event{Event: "e1", Instance: "a"})
	d.Enqueue("a", ts.URL, model.Event{Event: "e2", Instance: "a"})
	d.Enqueue("a", ts.URL, model.Event{Event: "e3", Instance: "a"})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d.Shutdown(ctx)

	mu.Lock()
	defer mu.Unlock()
	want := []string{"e1", "e2", "e3"}
	if len(received) != len(want) {
		t.Fatalf("got %v, want %v", received, want)
	}
	for i := range want {
		if received[i] != want[i] {
			t.Fatalf("order mismatch: got %v, want %v", received, want)
		}
	}
}

// TestShutdownTwiceDoesNotPanic verifies that Shutdown is idempotent.
// Calling Shutdown twice sequentially and concurrently must not panic.
func TestShutdownTwiceDoesNotPanic(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer ts.Close()

	d := New("k", WithSleep(func(time.Duration) {}))
	d.Enqueue("inst1", ts.URL, model.Event{Event: "test", Instance: "inst1"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// First call to Shutdown
	d.Shutdown(ctx)

	// Second call to Shutdown sequentially
	d.Shutdown(ctx)

	// Concurrent calls to Shutdown from multiple goroutines
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		d.Shutdown(ctx)
	}()
	go func() {
		defer wg.Done()
		d.Shutdown(ctx)
	}()
	wg.Wait()
}
