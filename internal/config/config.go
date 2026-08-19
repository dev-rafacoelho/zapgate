package config

import (
	"errors"
	"os"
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
