package media

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"

	"github.com/zapprobr/zapgate/internal/model"
)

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
