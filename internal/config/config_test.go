package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_MissingFileUsesDefaults(t *testing.T) {
	home := t.TempDir()
	cfg, err := Load(home)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Mode() != HistoryOff {
		t.Fatalf("expected mode off, got %q", cfg.Mode())
	}
	if !cfg.FreshTraceEnabled() {
		t.Fatal("fresh_trace should default to true")
	}
	if !cfg.CreditsInList() {
		t.Fatal("credits.in_list should default to true")
	}
	if cfg.CreditsTTLSeconds() != DefaultCreditsTTL {
		t.Fatalf("expected ttl %d, got %d", DefaultCreditsTTL, cfg.CreditsTTLSeconds())
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	home := t.TempDir()
	inList := false
	fresh := false
	cfg := &Config{
		History: History{Mode: HistoryLink, FreshTrace: &fresh},
		Credits: Credits{InList: &inList, TTLSeconds: 5},
	}
	if err := Save(home, cfg); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := Load(home)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Mode() != HistoryLink || got.FreshTraceEnabled() || got.CreditsInList() || got.CreditsTTLSeconds() != 5 {
		t.Fatalf("unexpected round trip: %+v", got)
	}

	info, err := os.Stat(filepath.Join(home, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 {
		t.Fatal("expected a non-empty config file")
	}
}

func TestLoad_CorruptFileIsAnError(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(home); err == nil {
		t.Fatal("expected an error for corrupt config.json")
	}
}

func TestBusyChatPolicy(t *testing.T) {
	home := t.TempDir()
	cfg, err := Load(home)
	if err != nil || cfg.BusyChat() != BusyRefuse || !cfg.GuardEnabled() {
		t.Fatalf("defaults: %v %q %v", err, cfg.BusyChat(), cfg.GuardEnabled())
	}
	for _, v := range []string{BusyRefuse, BusyFork, BusyForce} {
		if err := os.WriteFile(Path(home), []byte(`{"history":{"on_busy_chat":"`+v+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if cfg, err := Load(home); err != nil || cfg.BusyChat() != v {
			t.Fatalf("%s: %v %+v", v, err, cfg)
		}
	}
	if err := os.WriteFile(Path(home), []byte(`{"history":{"on_busy_chat":"merge"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(home); err == nil {
		t.Fatal("an unknown on_busy_chat value must be refused")
	}
}
