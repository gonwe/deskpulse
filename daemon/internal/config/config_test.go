package config

import (
	"path/filepath"
	"testing"
)

func TestLoadAndUpdate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	store, err := Load(p)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	cfg := store.Get()
	if cfg.Mode != "auto" || cfg.StreamPort != DefaultStreamPort || len(cfg.Token) != 32 {
		t.Fatalf("unexpected default config: %+v", cfg)
	}

	updated, err := store.Update(func(c *Config) {
		c.Mode = "usb"
		c.Weather.City = "北京"
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated.Mode != "usb" || updated.Weather.City != "北京" {
		t.Fatalf("unexpected updated config: %+v", updated)
	}

	reloaded, err := Load(p)
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if reloaded.Get().Token != cfg.Token || reloaded.Get().Mode != "usb" {
		t.Fatalf("reload mismatch: %+v", reloaded.Get())
	}
}
