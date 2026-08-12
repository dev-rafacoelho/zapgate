package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os/exec"

	"github.com/zapprobr/zapgate/internal/model"
)

// OggOpusDuration returns the duration in whole seconds of an ogg/opus
// stream by reading the granule position of the last page (opus granules
// are always 48kHz samples). Returns 0 if the data is not parseable ogg.
// WhatsApp mobile precisa do campo Seconds no AudioMessage: sem ele a
// duração exibida é lixo e o cliente pode recusar a reprodução.
func OggOpusDuration(ogg []byte) uint32 {
	var lastGranule uint64
	pos := 0
	for pos+27 <= len(ogg) {
		if string(ogg[pos:pos+4]) != "OggS" {
			break
		}
		granule := binary.LittleEndian.Uint64(ogg[pos+6 : pos+14])
		nsegs := int(ogg[pos+26])
		if pos+27+nsegs > len(ogg) {
			break
		}
		payload := 0
		for _, s := range ogg[pos+27 : pos+27+nsegs] {
			payload += int(s)
		}
		// granule -1 (página sem fim de pacote) não representa tempo
		if granule != ^uint64(0) && granule > lastGranule {
			lastGranule = granule
		}
		pos += 27 + nsegs + payload
	}
	return uint32((lastGranule + 24000) / 48000)
}

// Waveform decodes the ogg/opus stream to PCM and reduces it to the 64
// amplitude buckets (0-100) WhatsApp renders as the voice-note waveform.
// Returns nil on any failure — the field is optional (flat line without it).
func Waveform(ctx context.Context, ogg []byte) []byte {
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-i", "pipe:0",
		"-f", "s16le", "-ac", "1", "-ar", "16000",
		"pipe:1")
	var out bytes.Buffer
	cmd.Stdin = bytes.NewReader(ogg)
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil
	}
	pcm := out.Bytes()
	nSamples := len(pcm) / 2
	if nSamples < 64 {
		return nil
	}
	wave := make([]byte, 64)
	var peak float64
	rms := make([]float64, 64)
	per := nSamples / 64
	for b := 0; b < 64; b++ {
		var sum float64
		for i := b * per; i < (b+1)*per; i++ {
			s := float64(int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2])))
			sum += s * s
		}
		rms[b] = math.Sqrt(sum / float64(per))
		if rms[b] > peak {
			peak = rms[b]
		}
	}
	if peak == 0 {
		return wave // silêncio total: tudo zero
	}
	for b := range wave {
		wave[b] = byte(math.Round(rms[b] / peak * 100))
	}
	return wave
}

func ConvertToOpus(ctx context.Context, in []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-i", "pipe:0",
		"-vn", "-c:a", "libopus", "-b:a", "32k", "-ar", "48000", "-ac", "1",
		"-f", "ogg", "pipe:1")
	var out, errBuf bytes.Buffer
	cmd.Stdin = bytes.NewReader(in)
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		tail := errBuf.String()
		if len(tail) > 400 {
			tail = tail[len(tail)-400:]
		}
		return nil, fmt.Errorf("%w: %s", model.ErrAudioConversion, tail)
	}
	return out.Bytes(), nil
}
