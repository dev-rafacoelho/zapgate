package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"os/exec"
	"testing"
)

// minimal valid WAV: 44-byte header + silence (seconds @ 16kHz mono 16-bit)
func silentWAVSeconds(seconds int) []byte {
	var b bytes.Buffer
	data := make([]byte, 32000*seconds)
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint32(16000))
	binary.Write(&b, binary.LittleEndian, uint32(32000))
	binary.Write(&b, binary.LittleEndian, uint16(2))
	binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

func TestConvertToOpus(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	out, err := ConvertToOpus(context.Background(), silentWAVSeconds(1))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 4 || string(out[:4]) != "OggS" {
		t.Fatalf("output is not ogg (len=%d)", len(out))
	}
}

func TestOggOpusDuration(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	ogg, err := ConvertToOpus(context.Background(), silentWAVSeconds(3))
	if err != nil {
		t.Fatal(err)
	}
	if secs := OggOpusDuration(ogg); secs != 3 {
		t.Fatalf("expected 3s, got %d", secs)
	}
}

func TestOggOpusDurationGarbage(t *testing.T) {
	if secs := OggOpusDuration([]byte("not an ogg at all")); secs != 0 {
		t.Fatalf("expected 0 for garbage, got %d", secs)
	}
}

func TestWaveform(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	ogg, err := ConvertToOpus(context.Background(), silentWAVSeconds(2))
	if err != nil {
		t.Fatal(err)
	}
	wave := Waveform(context.Background(), ogg)
	if len(wave) != 64 {
		t.Fatalf("expected 64 buckets, got %d", len(wave))
	}
	for i, v := range wave {
		if v > 100 {
			t.Fatalf("bucket %d out of range: %d", i, v)
		}
	}
}

func TestConvertGarbageFails(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := ConvertToOpus(context.Background(), []byte("not audio")); err == nil {
		t.Fatal("expected error")
	}
}
