package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
	"github.com/mahdyarief/freebuff-auth-go/internal/update"
)

// updateCheckTimeout bounds the background registry request.
const updateCheckTimeout = 2 * time.Second

// updateWait is how long a finished command waits for a check still in flight.
const updateWait = 400 * time.Millisecond

// currentVersion is the running version; the sandbox may override it so tests
// can exercise the update path with a dev build.
func currentVersion() string {
	if sandbox.Enabled() {
		if v := os.Getenv("FREEBUFF_AUTH_TEST_VERSION"); v != "" {
			return v
		}
	}
	return Version
}

// updateRegistry returns the registry to ask, or "" when checks must not reach
// the network (inside the sandbox only a loopback override is allowed).
func updateRegistry() string {
	reg := update.RegistryFromEnv(os.Getenv)
	if sandbox.Enabled() && reg == update.DefaultRegistry {
		return ""
	}
	sandbox.RequireLoopback(reg)
	return reg
}

type updateCheck struct {
	done chan struct{}
}

// startUpdateCheck asks the registry in the background when the daily check is
// due. It returns nil when checks are off or not applicable.
func (a *App) startUpdateCheck(mgr *registry.Manager) *updateCheck {
	if a.args[0] == "update" || a.args[0] == "upgrade" || a.args[0] == "serve" {
		return nil
	}
	if os.Getenv("FREEBUFF_AUTH_NO_UPDATE_CHECK") != "" || !update.Newer("999999.0.0", currentVersion()) {
		return nil // disabled, or a dev build with no comparable version
	}
	cfg, err := config.Load(mgr.Root)
	if err != nil || !cfg.UpdateCheckEnabled() {
		return nil
	}
	reg := updateRegistry()
	if reg == "" {
		return nil
	}
	c := &updateCheck{done: make(chan struct{})}
	state := update.Load(mgr.Root)
	if !state.Due(time.Now()) {
		close(c.done)
		return c
	}
	go func() {
		defer close(c.done)
		ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
		defer cancel()
		latest, err := update.Latest(ctx, reg, "freebuff-auth/"+currentVersion())
		s := update.Load(mgr.Root)
		s.CheckedAt = time.Now()
		if err == nil {
			s.Latest = latest
		}
		_ = update.Save(mgr.Root, s)
	}()
	return c
}

// finishUpdateCheck runs after the command: with auto-update on it installs a
// newer npm release, otherwise it prints a notice at most once a day. It never
// changes the command's result.
func (a *App) finishUpdateCheck(mgr *registry.Manager, c *updateCheck, cmdErr error) {
	if c == nil {
		return
	}
	select {
	case <-c.done:
	case <-time.After(updateWait):
		return // the check finishes next time; never hold the shell up
	}
	state := update.Load(mgr.Root)
	if !update.Newer(state.Latest, currentVersion()) {
		return
	}
	cfg, _ := config.Load(mgr.Root)
	if cfg.UpdateAuto() && cmdErr == nil && !a.jsonMode {
		if exe, err := os.Executable(); err == nil {
			if _, ok := update.NpmPackageDir(exe); ok {
				ui.Err.Println()
				ui.Err.Info("Auto-update: installing freebuff-auth %s", state.Latest)
				if err := installUpdate(exe, state.Latest); err != nil {
					ui.Err.Warn("Auto-update failed: %v", err)
				}
				return
			}
		}
	}
	if a.jsonMode || !noticeTerminal() || !state.ShouldNotify(state.Latest, time.Now()) {
		return
	}
	s := ui.Err
	s.Println()
	s.Printf("  %s freebuff-auth %s is available %s\n", s.Accent(ui.SymArrow), s.Bold(state.Latest), s.Dim("(you have "+currentVersion()+")"))
	s.Hints([2]string{"freebuff-auth update", "install it"}, [2]string{"freebuff-auth update --auto on", "always update automatically"})
	state.NotifiedAt, state.NotifiedFor = time.Now(), state.Latest
	_ = update.Save(mgr.Root, state)
}

// noticeTerminal reports whether stderr is a terminal (tests may force it).
func noticeTerminal() bool {
	if sandbox.Enabled() && os.Getenv("FREEBUFF_AUTH_TEST_TTY") == "1" {
		return true
	}
	return ui.IsTerminal(os.Stderr)
}

func (a *App) cmdUpdate(mgr *registry.Manager) error {
	checkOnly := false
	auto := ""
	for i := 1; i < len(a.args); i++ {
		switch arg := a.args[i]; {
		case arg == "--check":
			checkOnly = true
		case arg == "--auto" && i+1 < len(a.args):
			i++
			auto = a.args[i]
		case strings.HasPrefix(arg, "--auto="):
			auto = strings.TrimPrefix(arg, "--auto=")
		default:
			return fmt.Errorf("usage: freebuff-auth update [--check] [--auto on|off]")
		}
	}

	if auto != "" {
		if auto != "on" && auto != "off" {
			return fmt.Errorf("usage: freebuff-auth update --auto on|off")
		}
		cfg, err := config.Load(mgr.Root)
		if err != nil {
			return err
		}
		cfg.Update.Auto = auto == "on"
		if err := config.Save(mgr.Root, cfg); err != nil {
			return err
		}
		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{"auto": cfg.Update.Auto})
		}
		if cfg.Update.Auto {
			ui.Out.Success("Auto-update is on: new npm releases install after a command finishes")
		} else {
			ui.Out.Success("Auto-update is off: you will get a notice instead")
		}
		return nil
	}

	reg := update.RegistryFromEnv(os.Getenv)
	if sandbox.Enabled() && reg == update.DefaultRegistry {
		return fmt.Errorf("network error: the update check is disabled in the sandbox without FREEBUFF_AUTH_REGISTRY_URL")
	}
	sandbox.RequireLoopback(reg)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	latest, err := update.Latest(ctx, reg, "freebuff-auth/"+currentVersion())
	if err != nil {
		return fmt.Errorf("network error: checking npm for a newer release: %w", err)
	}
	state := update.Load(mgr.Root)
	state.CheckedAt, state.Latest = time.Now(), latest
	_ = update.Save(mgr.Root, state)

	current := currentVersion()
	newer := update.Newer(latest, current)
	exe, _ := os.Executable()
	_, viaNpm := update.NpmPackageDir(exe)

	if a.jsonMode && (checkOnly || !newer) {
		return a.jsonOutput(true, map[string]interface{}{"current": current, "latest": latest, "update_available": newer, "npm_install": viaNpm})
	}
	if !newer {
		ui.Out.Success("freebuff-auth %s is the latest release", current)
		return nil
	}
	if checkOnly {
		ui.Out.Info("freebuff-auth %s is available (you have %s)", latest, current)
		ui.Out.Hints([2]string{"freebuff-auth update", "install it"})
		return nil
	}
	if !viaNpm {
		ui.Out.Info("freebuff-auth %s is available (you have %s), but this copy was not installed from npm", latest, current)
		ui.Out.Hints(
			[2]string{"npm install -g freebuff-auth@latest", "switch to the npm package"},
			[2]string{"go install github.com/mahdyarief/freebuff-auth-go/cmd/freebuff-auth@latest", "if you built it with Go"},
		)
		return nil
	}

	ui.Out.Info("Updating freebuff-auth %s → %s", current, latest)
	if err := installUpdate(exe, latest); err != nil {
		return err
	}
	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"current": current, "latest": latest, "updated": true})
	}
	return nil
}

// installUpdate runs npm for the given release and confirms the new binary.
func installUpdate(exe, version string) error {
	npm := "npm"
	if sandbox.Enabled() {
		if v := os.Getenv("FREEBUFF_AUTH_TEST_NPM"); v != "" {
			npm = v
		}
	}
	if path, err := exec.LookPath(npm); err == nil {
		npm = path
	} else {
		return fmt.Errorf("npm was not found on PATH; run: npm install -g freebuff-auth@%s", version)
	}
	update.CleanupOld("")
	err := update.Install(update.InstallOptions{
		Exe:       exe,
		Version:   version,
		Npm:       npm,
		MoveAside: runtime.GOOS == "windows",
		Run: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stderr, os.Stderr, os.Stdin
			return cmd.Run()
		},
	})
	if errors.Is(err, update.ErrNotNpm) {
		return err
	}
	if err != nil {
		return fmt.Errorf("npm install failed: %w (your current version still works)", err)
	}
	out, verr := exec.Command(exe, "--version").Output()
	if verr != nil {
		ui.Out.Warn("Installed, but the new binary did not answer --version: %v", verr)
		return nil
	}
	ui.Out.Success("Updated: %s", strings.TrimSpace(string(out)))
	return nil
}
