package main

import (
	"path/filepath"
	"testing"
)

func TestPilotKeepsAnExplicitListenAddress(t *testing.T) {
	t.Setenv("ACTILO_HOME", t.TempDir())
	t.Setenv("ACTILO_LISTEN", "127.0.0.1:8080")
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	cfg, fs, _, err := loadWithFlags([]string{"--config", cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	if flagSet(fs, "listen") || !usesDefaultPort(cfg.ListenAddr) {
		t.Errorf("without --listen the pill must pick its own port (listen = %q)", cfg.ListenAddr)
	}

	cfg, fs, _, err = loadWithFlags([]string{"--config", cfgPath, "--listen", "127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	if !flagSet(fs, "listen") || cfg.ListenAddr != "127.0.0.1:8080" {
		t.Errorf("--listen must be kept (listen = %q)", cfg.ListenAddr)
	}
}
