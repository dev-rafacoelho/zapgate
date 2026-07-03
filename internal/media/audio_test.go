package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"os/exec"
	"testing"
)

// minimal valid WAV: 44-byte header + 1600 samples of silence (0.1s @ 16kHz mono 16-bit)
func silentWAV() []byte {
	var b bytes.Buffer
	data := make([]byte, 3200)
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
	out, err := ConvertToOpus(context.Background(), silentWAV())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 4 || string(out[:4]) != "OggS" {
		t.Fatalf("output is not ogg (len=%d)", len(out))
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
