package call

import (
	"encoding/binary"
	"os"
	"time"
)

const (
	wavHeaderSize = 44
	// Buracos menores que isso são variação de rede, não silêncio.
	gapTolerance = SampleRate / 5 // 200 ms
)

// Recorder grava um lado da ligação em WAV, preenchendo com silêncio os
// intervalos sem áudio para os dois lados ficarem na mesma linha do tempo.
// Um *Recorder nil é válido e não grava nada. Não é seguro para uso
// concorrente: o Bridge serializa o acesso.
type Recorder struct {
	f       *os.File
	start   time.Time
	written int // amostras
	err     error
}

func NewRecorder(path string, start time.Time) (*Recorder, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(wavHeader(0)); err != nil {
		f.Close()
		return nil, err
	}
	return &Recorder{f: f, start: start}, nil
}

// Write acrescenta PCM s16le que chegou no instante at.
func (r *Recorder) Write(pcm []byte, at time.Time) {
	if r == nil || r.f == nil || r.err != nil {
		return
	}
	offset := int(at.Sub(r.start).Seconds()*SampleRate) - len(pcm)/2
	if offset-r.written > gapTolerance {
		silence := make([]byte, 2*(offset-r.written))
		if _, r.err = r.f.Write(silence); r.err != nil {
			return
		}
		r.written = offset
	}
	if _, r.err = r.f.Write(pcm); r.err == nil {
		r.written += len(pcm) / 2
	}
}

func (r *Recorder) Close() error {
	if r == nil || r.f == nil {
		return nil
	}
	_, herr := r.f.WriteAt(wavHeader(2*r.written), 0)
	cerr := r.f.Close()
	r.f = nil
	switch {
	case r.err != nil:
		return r.err
	case herr != nil:
		return herr
	}
	return cerr
}

func wavHeader(dataLen int) []byte {
	h := make([]byte, wavHeaderSize)
	le := binary.LittleEndian
	copy(h[0:], "RIFF")
	le.PutUint32(h[4:], uint32(36+dataLen))
	copy(h[8:], "WAVEfmt ")
	le.PutUint32(h[16:], 16)
	le.PutUint16(h[20:], 1) // PCM
	le.PutUint16(h[22:], 1) // mono
	le.PutUint32(h[24:], SampleRate)
	le.PutUint32(h[28:], SampleRate*2)
	le.PutUint16(h[32:], 2)
	le.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	le.PutUint32(h[40:], uint32(dataLen))
	return h
}
