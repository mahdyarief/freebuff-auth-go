// Package config reads and writes <home>/config.json, which holds settings that
// are not part of the Rust-compatible accounts.json v1 registry.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// History modes.
const (
	HistoryOff  = "off"
	HistoryLink = "link"
	HistorySync = "sync"
)

// History holds the shared-history settings (design D2).
type History struct {
	Mode       string `json:"mode,omitempty"`
	FreshTrace *bool  `json:"fresh_trace,omitempty"`
	// OnBusyChat is what `run` does with a chat another session holds:
	// refuse (default), fork or force.
	OnBusyChat string `json:"on_busy_chat,omitempty"`
	// Guard watches chats during a run and forks overwritten branches
	// (default on).
	Guard *bool `json:"guard,omitempty"`
}

// Busy-chat policies.
const (
	BusyRefuse = "refuse"
	BusyFork   = "fork"
	BusyForce  = "force"
)

// Credits holds the Freebucks display settings (design D5).
type Credits struct {
	InList     *bool `json:"in_list,omitempty"`
	TTLSeconds int   `json:"ttl_seconds,omitempty"`
}

// Update holds the self-update settings.
type Update struct {
	// Check asks npm once a day whether a newer release exists (default on).
	Check *bool `json:"check,omitempty"`
	// Auto installs a newer npm release after a command finishes (default off).
	Auto bool `json:"auto,omitempty"`
}

// Config mirrors config.json. Zero values mean "use the default".
type Config struct {
	History History `json:"history,omitempty"`
	Credits Credits `json:"credits,omitempty"`
	Update  Update  `json:"update,omitempty"`
}

// Defaults for values that are not present in the file.
const (
	DefaultHistoryMode = HistoryOff
	DefaultCreditsTTL  = 60
	DefaultCreditsList = true
)

// Path returns the config path for an auth home.
func Path(home string) string { return filepath.Join(home, "config.json") }

// Load reads config.json. A missing file yields the default config; a corrupt
// file is an error so the user can fix it rather than silently losing settings.
func Load(home string) (*Config, error) {
	data, err := os.ReadFile(Path(home))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &Config{}, nil
		}
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, errors.New("invalid config.json; fix or remove it: " + err.Error())
	}
	switch cfg.History.OnBusyChat {
	case "", BusyRefuse, BusyFork, BusyForce:
	default:
		return nil, errors.New(`invalid config.json: history.on_busy_chat must be "refuse", "fork" or "force", not "` + cfg.History.OnBusyChat + `"`)
	}
	return &cfg, nil
}

// Save writes config.json atomically with 0600.
func Save(home string, cfg *Config) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(home, ".tmp-config-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(name, 0o600)
	return os.Rename(name, Path(home))
}

// Mode returns the effective history mode.
func (c *Config) Mode() string {
	if c == nil || c.History.Mode == "" {
		return DefaultHistoryMode
	}
	return c.History.Mode
}

// FreshTraceEnabled reports whether foreign chats get a fresh trace (default on).
func (c *Config) FreshTraceEnabled() bool {
	if c == nil || c.History.FreshTrace == nil {
		return true
	}
	return *c.History.FreshTrace
}

// CreditsInList reports whether `list` may fetch balances (default on).
func (c *Config) CreditsInList() bool {
	if c == nil || c.Credits.InList == nil {
		return DefaultCreditsList
	}
	return *c.Credits.InList
}

// CreditsTTLSeconds returns the cache TTL, falling back to the default.
func (c *Config) CreditsTTLSeconds() int {
	if c == nil || c.Credits.TTLSeconds <= 0 {
		return DefaultCreditsTTL
	}
	return c.Credits.TTLSeconds
}

// UpdateCheckEnabled reports whether the daily npm version check runs.
func (c *Config) UpdateCheckEnabled() bool {
	if c == nil || c.Update.Check == nil {
		return true
	}
	return *c.Update.Check
}

// UpdateAuto reports whether a newer release is installed automatically.
func (c *Config) UpdateAuto() bool { return c != nil && c.Update.Auto }

// BusyChat returns the busy-chat policy (default refuse).
func (c *Config) BusyChat() string {
	if c == nil || c.History.OnBusyChat == "" {
		return BusyRefuse
	}
	return c.History.OnBusyChat
}

// GuardEnabled reports whether runs watch their chats for overwrites.
func (c *Config) GuardEnabled() bool {
	if c == nil || c.History.Guard == nil {
		return true
	}
	return *c.History.Guard
}
