package config

import (
	"errors"
	"os"
	"path/filepath"
)

type Config struct {
	DatabaseURL string
	APIKey      string
	Port        string
	LogLevel    string
	DeviceName  string
	// Rastreamento de erros (GlitchTip/Sentry) — vazio = desligado, sem
	// nenhum efeito no boot (mesmo contrato do SENTRY_DSN do backend).
	SentryDSN string
	SentryEnv string
	// Ligações: desligadas por padrão.
	CallsEnabled  bool
	CallsDir      string
	CallKeepAudio bool
	// Transcrição (API compatível com a da OpenAI); URL vazia = desligada.
	TranscriptionURL      string
	TranscriptionAPIKey   string
	TranscriptionModel    string
	TranscriptionLanguage string
}

func Load() (*Config, error) {
	c := &Config{
		DatabaseURL: os.Getenv("DATABASE_URL"),
		APIKey:      os.Getenv("API_KEY"),
		Port:        os.Getenv("PORT"),
		LogLevel:    os.Getenv("LOG_LEVEL"),
		DeviceName:  os.Getenv("DEVICE_NAME"),
		SentryDSN:   os.Getenv("SENTRY_DSN"),
		SentryEnv:   os.Getenv("SENTRY_ENVIRONMENT"),

		CallsEnabled:          os.Getenv("CALLS_ENABLED") == "true",
		CallsDir:              os.Getenv("CALL_RECORDINGS_DIR"),
		CallKeepAudio:         os.Getenv("CALL_KEEP_AUDIO") == "true",
		TranscriptionURL:      os.Getenv("TRANSCRIPTION_URL"),
		TranscriptionAPIKey:   os.Getenv("TRANSCRIPTION_API_KEY"),
		TranscriptionModel:    os.Getenv("TRANSCRIPTION_MODEL"),
		TranscriptionLanguage: os.Getenv("TRANSCRIPTION_LANGUAGE"),
	}
	if c.CallsDir == "" {
		c.CallsDir = filepath.Join(os.TempDir(), "zapgate-calls")
	}
	if c.TranscriptionModel == "" {
		c.TranscriptionModel = "whisper-1"
	}
	if c.TranscriptionLanguage == "" {
		c.TranscriptionLanguage = "pt"
	}
	if c.DatabaseURL == "" || c.APIKey == "" {
		return nil, errors.New("DATABASE_URL and API_KEY are required")
	}
	if c.Port == "" {
		c.Port = "8080"
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	if c.DeviceName == "" {
		c.DeviceName = "Birdly"
	}
	if c.SentryEnv == "" {
		c.SentryEnv = "production"
	}
	return c, nil
}
