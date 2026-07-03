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
	t.Setenv("DEVICE_NAME", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != "8080" || c.LogLevel != "info" || c.DeviceName != "Birdly" {
		t.Fatalf("bad defaults: %+v", c)
	}
}

func TestLoadDeviceNameHonored(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("API_KEY", "k")
	t.Setenv("DEVICE_NAME", "Minha Empresa")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DeviceName != "Minha Empresa" {
		t.Fatalf("expected DeviceName to be honored, got %q", c.DeviceName)
	}
}
