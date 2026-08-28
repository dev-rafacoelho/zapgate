package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/zapprobr/zapgate/internal/model"
)

// retryWaits are the sleeps between delivery attempts. len(retryWaits)+1
// attempts are made in total (the wait at index i happens before attempt i+1).
var retryWaits = []time.Duration{time.Second, 5 * time.Second}

type job struct {
	url string
	evt model.Event
}

type Dispatcher struct {
	apiKey string
	client *http.Client
	sleep  func(time.Duration)

	mu     sync.Mutex
	queues map[string]chan job
	wg     sync.WaitGroup
	closed bool
}

type Option func(*Dispatcher)

func WithSleep(fn func(time.Duration)) Option { return func(d *Dispatcher) { d.sleep = fn } }
func WithHTTPClient(c *http.Client) Option    { return func(d *Dispatcher) { d.client = c } }

func New(apiKey string, opts ...Option) *Dispatcher {
	d := &Dispatcher{
		apiKey: apiKey,
		client: &http.Client{Timeout: 15 * time.Second},
		sleep:  time.Sleep,
		queues: map[string]chan job{},
	}
	for _, o := range opts {
		o(d)
	}
	return d
}

// Tamanho da fila por instância e quanto tempo Enqueue espera por vaga
// antes de descartar. O full sync do app state (etiquetas, arquivadas,
// pin/mute) despeja centenas de eventos em menos de um segundo, e a
// entrega é sequencial: com 1024 e descarte imediato, a maior parte das
// "chat.archive" do resync se perdia ("webhook queue full").
const (
	queueSize   = 16384
	enqueueWait = 2 * time.Minute
)

func (d *Dispatcher) Enqueue(instance, url string, evt model.Event) {
	j := job{url: url, evt: evt}
	deadline := time.Now().Add(enqueueWait)
	for {
		d.mu.Lock()
		if d.closed {
			d.mu.Unlock()
			return
		}
		q, ok := d.queues[instance]
		if !ok {
			q = make(chan job, queueSize)
			d.queues[instance] = q
			d.wg.Add(1)
			go d.worker(instance, q)
		}
		// O envio é sempre não-bloqueante SOB o lock (Shutdown fecha os canais
		// com o lock em mãos — um sender bloqueado fora dele entraria em pânico).
		select {
		case q <- j:
			d.mu.Unlock()
			return
		default:
		}
		d.mu.Unlock()
		if time.Now().After(deadline) {
			slog.Error("webhook queue full, dropping event", "instance", instance, "event", evt.Event)
			return
		}
		d.sleep(20 * time.Millisecond)
	}
}

func (d *Dispatcher) worker(instance string, q chan job) {
	defer d.wg.Done()
	for j := range q {
		d.deliver(instance, j)
	}
}

func (d *Dispatcher) deliver(instance string, j job) {
	body, err := json.Marshal(j.evt)
	if err != nil {
		slog.Error("webhook marshal failed", "instance", instance, "err", err)
		return
	}
	maxAttempts := len(retryWaits) + 1
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			d.sleep(retryWaits[attempt-1])
		}
		req, err := http.NewRequest("POST", j.url, bytes.NewReader(body))
		if err != nil {
			slog.Error("webhook request build failed, dropping event", "instance", instance, "url", j.url, "err", err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Api-Key", d.apiKey)
		resp, err := d.client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return
			}
		}
	}
	slog.Error("webhook dropped after retries", "instance", instance, "event", j.evt.Event, "url", j.url)
}

func (d *Dispatcher) Shutdown(ctx context.Context) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	for _, q := range d.queues {
		close(q)
	}
	d.mu.Unlock()
	done := make(chan struct{})
	go func() { d.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		slog.Warn("webhook shutdown timed out, events lost")
	}
}
