package config

import "testing"

func TestLoadRequiresDatabaseURLAndAPIKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("API_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when required envs missing")
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("API_KEY", "k")
	t.Setenv("PORT", "")
	t.Setenv("LOG_LEVEL", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != "8080" || c.LogLevel != "info" {
		t.Fatalf("bad defaults: %+v", c)
	}
}
