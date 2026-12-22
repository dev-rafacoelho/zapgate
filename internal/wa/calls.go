package wa

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow"

	"github.com/zapprobr/zapgate/internal/call"
	"github.com/zapprobr/zapgate/internal/model"
)

// ringTimeout encerra ligações que ninguém atende.
const ringTimeout = 60 * time.Second

// CallOptions configura as ligações.
type CallOptions struct {
	Dir         string            // onde o áudio é gravado
	KeepAudio   bool              // manter o áudio depois de transcrever
	Transcriber *call.Transcriber // nil = sem transcrição
}

type callState struct {
	opts CallOptions
	mu   sync.Mutex
	// Uma ligação ativa por instância.
	active map[string]*liveCall
}

type liveCall struct {
	s      *session
	bridge *call.Bridge

	mu      sync.Mutex
	info    model.CallInfo
	c       *meowcaller.Call // nil enquanto a oferta ainda está saindo
	timer   *time.Timer
	agent   string // caminhos dos WAV
	contact string
	ended   bool
}

func (l *liveCall) snapshot() model.CallInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.info
}

// EnableCalls liga o suporte a chamadas. Deve ser chamado antes de BootReconnect.
func (m *Manager) EnableCalls(opts CallOptions) error {
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return err
	}
	m.calls = &callState{opts: opts, active: map[string]*liveCall{}}
	return nil
}

// attachCalls precisa rodar antes de client.Connect (exigência do meowcaller).
func (m *Manager) attachCalls(s *session, client *whatsmeow.Client) {
	if m.calls == nil {
		return
	}
	mc := meowcaller.NewClient(client)
	if err := mc.HookError(); err != nil {
		slog.Error("calls unavailable", "instance", s.name, "err", err)
		return
	}
	mc.OnIncomingCall(func(c *meowcaller.Call) { m.onIncomingCall(s, c) })
	s.mu.Lock()
	s.caller = mc
	s.mu.Unlock()
}

// reserve cria o registro da ligação se a instância estiver livre.
func (m *Manager) reserve(s *session, peer, direction, state string) (*liveCall, error) {
	m.calls.mu.Lock()
	defer m.calls.mu.Unlock()
	if m.calls.active[s.name] != nil {
		return nil, model.ErrCallBusy
	}
	l := &liveCall{s: s, bridge: call.NewBridge(), info: model.CallInfo{
		Instance: s.name, Peer: peer, Direction: direction, State: state,
		StartedAt: time.Now(), TranscriptStatus: model.TranscriptNone,
	}}
	m.calls.active[s.name] = l
	return l, nil
}

func (m *Manager) release(l *liveCall) {
	m.calls.mu.Lock()
	defer m.calls.mu.Unlock()
	if m.calls.active[l.s.name] == l {
		delete(m.calls.active, l.s.name)
	}
}

func (m *Manager) StartCall(ctx context.Context, name, to string) (model.CallInfo, error) {
	if m.calls == nil {
		return model.CallInfo{}, model.ErrCallsDisabled
	}
	s, _, err := m.connectedClient(name)
	if err != nil {
		return model.CallInfo{}, err
	}
	jid, err := ToJID(to)
	if err != nil {
		return model.CallInfo{}, err
	}
	s.mu.RLock()
	mc := s.caller
	s.mu.RUnlock()
	if mc == nil {
		return model.CallInfo{}, model.ErrCallsDisabled
	}
	l, err := m.reserve(s, jid.String(), "outbound", model.CallCalling)
	if err != nil {
		return model.CallInfo{}, err
	}
	// A ligação continua depois que a requisição HTTP termina.
	c, err := mc.Call(context.Background(), jid.String())
	if err != nil {
		m.release(l)
		return model.CallInfo{}, fmt.Errorf("start call: %w", err)
	}
	m.track(l, c)
	return l.snapshot(), nil
}

func (m *Manager) onIncomingCall(s *session, c *meowcaller.Call) {
	l, err := m.reserve(s, c.Peer().String(), "inbound", model.CallRinging)
	if err != nil {
		return // ocupado: o celular continua tocando normalmente
	}
	m.track(l, c)
	m.emitCall(l, "call.incoming", l.snapshot())
}

// track liga os callbacks e o áudio a uma ligação já reservada.
func (m *Manager) track(l *liveCall, c *meowcaller.Call) {
	l.mu.Lock()
	if l.ended { // derrubada (logout, shutdown) enquanto a oferta saía
		l.mu.Unlock()
		_ = c.Hangup()
		return
	}
	l.c = c
	l.info.ID = c.ID()
	l.timer = time.AfterFunc(ringTimeout, func() {
		if l.snapshot().AnsweredAt == nil {
			_ = c.Hangup()
			m.finish(l, "no_answer")
		}
	})
	info := l.info
	l.mu.Unlock()

	m.saveCall(info)
	if info.Direction == "outbound" {
		c.OnPeerAccept(func() { m.answered(l) })
	}
	c.Receive(meowcaller.SinkFunc(func(frame []float32) { _ = l.bridge.WriteFrame(frame) }))
	c.Play(l.bridge)
	c.OnEnd(func(reason string) { m.finish(l, reason) })
	// A ligação pode ter caído antes de o OnEnd ser registrado.
	if c.State() == meowcaller.CallPhaseEnded {
		m.finish(l, "ended")
	}
}

// answered começa a gravação e libera o áudio.
func (m *Manager) answered(l *liveCall) {
	l.mu.Lock()
	if l.ended || l.info.AnsweredAt != nil {
		l.mu.Unlock()
		return
	}
	now := time.Now()
	l.info.AnsweredAt = &now
	l.info.State = model.CallActive
	if l.timer != nil {
		l.timer.Stop()
	}
	base := filepath.Join(m.calls.opts.Dir, filepath.Base(l.info.ID))
	l.agent, l.contact = base+"-agent.wav", base+"-contact.wav"
	agent, err := call.NewRecorder(l.agent, now)
	if err != nil {
		slog.Error("call recorder", "instance", l.s.name, "err", err)
	}
	contact, err := call.NewRecorder(l.contact, now)
	if err != nil {
		slog.Error("call recorder", "instance", l.s.name, "err", err)
	}
	l.bridge.Start(agent, contact)
	info := l.info
	l.mu.Unlock()

	m.saveCall(info)
	m.emitCall(l, "call.answered", info)
}

// finish encerra a ligação uma única vez e dispara a transcrição.
func (m *Manager) finish(l *liveCall, reason string) {
	l.mu.Lock()
	if l.ended {
		l.mu.Unlock()
		return
	}
	l.ended = true
	now := time.Now()
	l.info.State, l.info.EndedAt, l.info.EndReason = model.CallEnded, &now, reason
	if l.timer != nil {
		l.timer.Stop()
	}
	if err := l.bridge.Close(); err != nil {
		slog.Error("close call audio", "instance", l.s.name, "err", err)
	}
	answered := l.info.AnsweredAt != nil
	if answered {
		l.info.TranscriptStatus = model.TranscriptDisabled
		if m.calls.opts.Transcriber != nil {
			l.info.TranscriptStatus = model.TranscriptPending
		}
	}
	info := l.info
	l.mu.Unlock()

	m.release(l)
	m.saveCall(info)
	m.emitCall(l, "call.ended", info)
	if info.TranscriptStatus == model.TranscriptPending {
		go m.transcribe(l, info)
	}
}

func (m *Manager) transcribe(l *liveCall, info model.CallInfo) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	segs, err := m.calls.opts.Transcriber.Conversation(ctx, l.agent, l.contact)
	if err != nil {
		slog.Error("transcribe call", "instance", info.Instance, "call", info.ID, "err", err)
		info.TranscriptStatus = model.TranscriptFailed
	} else {
		info.TranscriptStatus, info.Transcript = model.TranscriptDone, segs
	}
	saved := m.saveCall(info)
	m.emitCall(l, "call.transcript", info)
	// Só apaga o áudio depois que a transcrição está no banco.
	if info.TranscriptStatus == model.TranscriptDone && saved && !m.calls.opts.KeepAudio {
		for _, p := range []string{l.agent, l.contact} {
			if err := os.Remove(p); err != nil {
				slog.Warn("remove call audio", "path", p, "err", err)
			}
		}
	}
}

func (m *Manager) saveCall(info model.CallInfo) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := m.store.SaveCall(ctx, info); err != nil {
		slog.Error("save call", "instance", info.Instance, "call", info.ID, "err", err)
		return false
	}
	return true
}

func (m *Manager) emitCall(l *liveCall, event string, info model.CallInfo) {
	m.emit(l.s, model.Event{Event: event, Instance: info.Instance, Timestamp: time.Now().Unix(), Data: info})
}

// live devolve a ligação em andamento com esse id.
func (m *Manager) live(name, id string) (*liveCall, error) {
	if m.calls == nil {
		return nil, model.ErrCallsDisabled
	}
	m.calls.mu.Lock()
	l := m.calls.active[name]
	m.calls.mu.Unlock()
	if l == nil || l.snapshot().ID != id {
		return nil, model.ErrNotFound
	}
	return l, nil
}

func (m *Manager) GetCall(ctx context.Context, name, id string) (model.CallInfo, error) {
	if l, err := m.live(name, id); err == nil {
		return l.snapshot(), nil
	}
	return m.store.GetCall(ctx, name, id)
}

func (m *Manager) AnswerCall(_ context.Context, name, id string) error {
	l, err := m.live(name, id)
	if err != nil {
		return err
	}
	if info := l.snapshot(); info.Direction != "inbound" || info.AnsweredAt != nil {
		return fmt.Errorf("%w: call is not ringing", model.ErrBadRequest)
	}
	if err := l.c.Answer(); err != nil {
		return fmt.Errorf("answer call: %w", err)
	}
	m.answered(l)
	return nil
}

func (m *Manager) RejectCall(_ context.Context, name, id string) error {
	l, err := m.live(name, id)
	if err != nil {
		return err
	}
	if info := l.snapshot(); info.Direction != "inbound" || info.AnsweredAt != nil {
		return fmt.Errorf("%w: call is not ringing", model.ErrBadRequest)
	}
	err = l.c.Reject()
	m.finish(l, "rejected")
	return err
}

func (m *Manager) HangupCall(_ context.Context, name, id string) error {
	l, err := m.live(name, id)
	if err != nil {
		return err
	}
	err = l.c.Hangup()
	m.finish(l, "hangup")
	return err
}

func (m *Manager) CallAudio(_ context.Context, name, id string) (model.CallAudio, error) {
	l, err := m.live(name, id)
	if err != nil {
		return nil, err
	}
	return l.bridge, nil
}

// endCall derruba a ligação ativa da instância (logout, reconexão, shutdown).
func (m *Manager) endCall(name, reason string) {
	if m.calls == nil {
		return
	}
	m.calls.mu.Lock()
	l := m.calls.active[name]
	m.calls.mu.Unlock()
	if l == nil {
		return
	}
	l.mu.Lock()
	c := l.c
	l.mu.Unlock()
	if c != nil {
		_ = c.Hangup()
	}
	m.finish(l, reason)
}
