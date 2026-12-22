// Package call cuida do áudio de uma ligação: ponte ao vivo, gravação e
// transcrição. Não depende do WhatsApp.
package call

import (
	"encoding/binary"
	"io"
	"sync"
	"time"
)

const (
	SampleRate   = 16000
	FrameSamples = 960 // 60 ms

	maxBuffered = SampleRate // 1 s de áudio pendente; acima disso descarta o mais antigo
)

// Bridge liga a ligação ao cliente da API e grava os dois lados.
// Nada é enviado nem gravado antes de Start (atendimento).
type Bridge struct {
	mu        sync.Mutex
	pending   []float32
	oddByte   []byte
	listeners map[chan []byte]struct{}
	agent     *Recorder
	contact   *Recorder
	started   bool
	closed    bool
	done      chan struct{}
}

func NewBridge() *Bridge {
	return &Bridge{listeners: map[chan []byte]struct{}{}, done: make(chan struct{})}
}

// Start começa a ponte; agent e contact gravam cada lado em um arquivo.
func (b *Bridge) Start(agent, contact *Recorder) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.started {
		return
	}
	b.agent, b.contact, b.started = agent, contact, true
}

// Write recebe PCM s16le do cliente da API.
func (b *Bridge) Write(pcm []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.started {
		return
	}
	data := append(b.oddByte, pcm...)
	n := len(data) / 2
	for i := 0; i < n; i++ {
		b.pending = append(b.pending, float32(int16(binary.LittleEndian.Uint16(data[2*i:])))/32768)
	}
	b.oddByte = append([]byte(nil), data[2*n:]...)
	if extra := len(b.pending) - maxBuffered; extra > 0 {
		b.pending = b.pending[extra:]
	}
}

// ReadFrame é chamado pela ligação a cada 60 ms. Quadro vazio = silêncio.
func (b *Bridge) ReadFrame() ([]float32, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, io.EOF
	}
	if len(b.pending) < FrameSamples {
		return nil, nil
	}
	frame := append([]float32(nil), b.pending[:FrameSamples]...)
	b.pending = b.pending[FrameSamples:]
	b.agent.Write(toPCM(frame), time.Now())
	return frame, nil
}

// WriteFrame recebe o áudio da outra pessoa.
func (b *Bridge) WriteFrame(frame []float32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.started {
		return nil
	}
	pcm := toPCM(frame)
	b.contact.Write(pcm, time.Now())
	for ch := range b.listeners {
		select {
		case ch <- pcm:
		default: // ouvinte lento: perde o quadro em vez de travar a ligação
		}
	}
	return nil
}

func (b *Bridge) Listen() (<-chan []byte, func()) {
	ch := make(chan []byte, 50)
	b.mu.Lock()
	b.listeners[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.listeners, ch)
		b.mu.Unlock()
	}
}

func (b *Bridge) Done() <-chan struct{} { return b.done }

// Close encerra a ponte e finaliza os arquivos. Pode ser chamado várias vezes.
func (b *Bridge) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	close(b.done)
	err := b.agent.Close()
	if cerr := b.contact.Close(); err == nil {
		err = cerr
	}
	return err
}

func toPCM(frame []float32) []byte {
	out := make([]byte, 2*len(frame))
	for i, s := range frame {
		v := min(max(s*32768, -32768), 32767)
		binary.LittleEndian.PutUint16(out[2*i:], uint16(int16(v)))
	}
	return out
}
