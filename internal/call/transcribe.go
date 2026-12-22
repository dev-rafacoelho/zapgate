package call

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/zapprobr/zapgate/internal/model"
)

// 10 minutos de áudio por requisição (~19 MB, abaixo do limite usual de 25 MB).
const chunkBytes = 10 * 60 * SampleRate * 2

// Transcriber usa uma API compatível com POST {URL}/audio/transcriptions da
// OpenAI (OpenAI, Groq, servidor Whisper próprio).
type Transcriber struct {
	URL      string
	APIKey   string
	Model    string
	Language string
	client   http.Client
}

// NewTranscriber devolve nil quando url é vazia (transcrição desligada).
func NewTranscriber(url, apiKey, modelName, language string) *Transcriber {
	if url == "" {
		return nil
	}
	return &Transcriber{URL: strings.TrimRight(url, "/"), APIKey: apiKey, Model: modelName,
		Language: language, client: http.Client{Timeout: 5 * time.Minute}}
}

// Conversation transcreve os dois lados e intercala as falas por horário.
func (t *Transcriber) Conversation(ctx context.Context, agentWAV, contactWAV string) ([]model.TranscriptSegment, error) {
	var all []model.TranscriptSegment
	for _, side := range []struct{ speaker, path string }{
		{model.SpeakerAgent, agentWAV}, {model.SpeakerContact, contactWAV},
	} {
		segs, err := t.file(ctx, side.path)
		if err != nil {
			return nil, fmt.Errorf("transcribe %s: %w", side.speaker, err)
		}
		for i := range segs {
			segs[i].Speaker = side.speaker
		}
		all = append(all, segs...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Start < all[j].Start })
	return all, nil
}

func (t *Transcriber) file(ctx context.Context, path string) ([]model.TranscriptSegment, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(wavHeaderSize, io.SeekStart); err != nil {
		return nil, err
	}
	var out []model.TranscriptSegment
	buf := make([]byte, chunkBytes)
	for offset := 0.0; ; offset += float64(chunkBytes) / (2 * SampleRate) {
		n, err := io.ReadFull(f, buf)
		if n > 0 {
			segs, terr := t.request(ctx, append(wavHeader(n), buf[:n]...))
			if terr != nil {
				return nil, terr
			}
			for _, s := range segs {
				s.Start += offset
				s.End += offset
				out = append(out, s)
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (t *Transcriber) request(ctx context.Context, wav []byte) ([]model.TranscriptSegment, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", "audio.wav")
	if err != nil {
		return nil, err
	}
	part.Write(wav) //nolint:errcheck // bytes.Buffer não falha
	for k, v := range map[string]string{"model": t.Model, "language": t.Language, "response_format": "verbose_json"} {
		if v != "" {
			w.WriteField(k, v) //nolint:errcheck
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.URL+"/audio/transcriptions", &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	if t.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+t.APIKey)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, msg)
	}
	var res struct {
		Text     string                    `json:"text"`
		Segments []model.TranscriptSegment `json:"segments"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	// Servidores sem verbose_json devolvem só o texto.
	if res.Segments == nil && strings.TrimSpace(res.Text) != "" {
		res.Segments = []model.TranscriptSegment{{Text: res.Text}}
	}
	out := res.Segments[:0]
	for _, s := range res.Segments {
		if s.Text = strings.TrimSpace(s.Text); s.Text != "" {
			out = append(out, s)
		}
	}
	return out, nil
}
