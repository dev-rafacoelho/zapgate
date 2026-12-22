package model

import (
	"errors"
	"time"
)

var (
	ErrCallsDisabled = errors.New("calls are disabled (set CALLS_ENABLED=true)")
	ErrCallBusy      = errors.New("instance already has an active call")
)

// Estados de uma ligação.
const (
	CallCalling = "calling"
	CallRinging = "ringing"
	CallActive  = "active"
	CallEnded   = "ended"
)

// Estados da transcrição.
const (
	TranscriptNone     = "none"     // não houve conversa (ou ligação em andamento)
	TranscriptPending  = "pending"  // transcrevendo
	TranscriptDone     = "done"     // pronta
	TranscriptFailed   = "failed"   // erro; o áudio fica no disco
	TranscriptDisabled = "disabled" // sem serviço configurado; o áudio fica no disco
)

// Quem falou em um trecho da transcrição.
const (
	SpeakerAgent   = "agent"   // lado da instância (quem usa a API)
	SpeakerContact = "contact" // a outra pessoa
)

type TranscriptSegment struct {
	Speaker string  `json:"speaker"`
	Start   float64 `json:"start"` // segundos desde o atendimento
	End     float64 `json:"end"`
	Text    string  `json:"text"`
}

type CallInfo struct {
	ID               string              `json:"id"`
	Instance         string              `json:"instance"`
	Peer             string              `json:"peer"`
	Direction        string              `json:"direction"` // inbound | outbound
	State            string              `json:"state"`
	StartedAt        time.Time           `json:"startedAt"`
	AnsweredAt       *time.Time          `json:"answeredAt,omitempty"`
	EndedAt          *time.Time          `json:"endedAt,omitempty"`
	EndReason        string              `json:"endReason,omitempty"`
	TranscriptStatus string              `json:"transcriptStatus"`
	Transcript       []TranscriptSegment `json:"transcript,omitempty"`
}

// CallAudio é o áudio ao vivo de uma ligação: PCM 16-bit little-endian, mono, 16 kHz.
type CallAudio interface {
	// Write envia áudio para a outra pessoa.
	Write(pcm []byte)
	// Listen entrega o áudio recebido até cancel ser chamado.
	Listen() (frames <-chan []byte, cancel func())
	// Done fecha quando a ligação termina.
	Done() <-chan struct{}
}
