package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// freebuffInstallCmd is what we run, and what we tell people to run.
const freebuffInstallCmd = "npm install -g freebuff"

// errFreebuffMissing is returned when Freebuff is needed but absent and was
// not installed. Its message always carries the command that fixes it.
var errFreebuffMissing = errors.New("the Freebuff CLI is not installed; install it with `" + freebuffInstallCmd + "` or run `freebuff-auth setup`")

// freebuffSetup decides how a missing Freebuff is handled. Its fields are
// swappable so the flow is testable without npm or a terminal.
type freebuffSetup struct {
	resolve     func() (string, error)
	install     func() error
	interactive bool
	in          io.Reader
	out         *ui.Stream
}

func defaultFreebuffSetup() freebuffSetup {
	return freebuffSetup{
		resolve:     resolveFreebuff,
		install:     installFreebuff,
		interactive: promptTerminal(),
		in:          os.Stdin,
		out:         ui.Err,
	}
}

// ensure returns the Freebuff binary. When it is missing it asks before
// installing (interactive), installs straight away (assumeYes), or fails with
// the fix (scripts and CI never block on a prompt).
func (f freebuffSetup) ensure(assumeYes bool) (string, error) {
	path, err := f.resolve()
	if err == nil {
		return path, nil
	}
	if !errors.Is(err, freebuff.ErrNotInstalled) {
		return "", err
	}
	if errors.Is(err, freebuff.ErrStaleBin) {
		// An explicit path is the user's choice: report it, never install over it.
		return "", err
	}
	if !assumeYes {
		if !f.interactive {
			return "", errFreebuffMissing
		}
		f.out.Printf("%s The Freebuff CLI is not installed. freebuff-auth needs it to log in and run accounts.\n", f.out.Yellow(ui.SymWarn))
		f.out.Printf("  Install it now with %s? [Y/n] ", f.out.Bold(freebuffInstallCmd))
		answer, _ := bufio.NewReader(f.in).ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "", "y", "yes":
		default:
			return "", errFreebuffMissing
		}
	}
	if err := f.install(); err != nil {
		return "", err
	}
	path, err = f.resolve()
	if err != nil {
		return "", fmt.Errorf("npm finished, but freebuff is still not on PATH (open a new terminal, or check `npm prefix -g`): %w", err)
	}
	f.out.Success("Freebuff is installed: %s", path)
	return path, nil
}

// resolveFreebuff finds Freebuff. Inside the sandbox FREEBUFF_BIN must always be
// set, so tests simulate a machine without Freebuff with
// FREEBUFF_AUTH_TEST_NO_FREEBUFF=1.
func resolveFreebuff() (string, error) {
	if sandbox.Enabled() && os.Getenv("FREEBUFF_AUTH_TEST_NO_FREEBUFF") == "1" {
		return "", fmt.Errorf("%w (install it with: npm install -g freebuff, or set FREEBUFF_BIN)", freebuff.ErrNotInstalled)
	}
	return freebuff.ResolveBinary()
}

// ensureFreebuff is ensure with the real terminal, npm and PATH.
func ensureFreebuff() (string, error) {
	return defaultFreebuffSetup().ensure(false)
}

// promptTerminal reports whether we may ask a question: both stdin and stderr
// are terminals (tests may force it inside the sandbox).
func promptTerminal() bool {
	if sandbox.Enabled() && os.Getenv("FREEBUFF_AUTH_TEST_TTY") == "1" {
		return true
	}
	return ui.IsTerminal(os.Stdin) && ui.IsTerminal(os.Stderr)
}

// npmPath finds npm (the sandbox may substitute a fake).
func npmPath() (string, error) {
	name := "npm"
	if sandbox.Enabled() {
		if v := os.Getenv("FREEBUFF_AUTH_TEST_NPM"); v != "" {
			name = v
		}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", errors.New("npm was not found: install Node.js (it includes npm) from https://nodejs.org, then run `" + freebuffInstallCmd + "`")
	}
	return path, nil
}

// installFreebuff runs `npm install -g freebuff` with the user's terminal.
func installFreebuff() error {
	npm, err := npmPath()
	if err != nil {
		return err
	}
	ui.Err.Info("Running %s", freebuffInstallCmd)
	cmd := exec.Command(npm, "install", "-g", "freebuff")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("`%s` failed: %w (on a permission error, see https://docs.npmjs.com/resolving-eacces-permissions-errors-when-installing-packages-globally)", freebuffInstallCmd, err)
	}
	return nil
}

// cmdSetup checks that everything freebuff-auth needs is in place and installs
// Freebuff when it is missing.
func (a *App) cmdSetup(mgr *registry.Manager) error {
	yes := false
	for _, arg := range a.args[1:] {
		switch arg {
		case "--yes", "-y":
			yes = true
		default:
			return fmt.Errorf("usage: freebuff-auth setup [--yes]")
		}
	}
	path, err := defaultFreebuffSetup().ensure(yes)
	if err != nil {
		return err
	}
	fbVersion := ""
	if out, verr := exec.Command(path, "--version").Output(); verr == nil {
		fbVersion = strings.TrimSpace(string(out))
	}
	state, _ := mgr.List()

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"freebuff_auth": Version, "freebuff": path, "freebuff_version": fbVersion, "accounts": len(state.Accounts),
		})
	}
	s := ui.Out
	s.Success("Ready")
	s.KV(
		[2]string{"freebuff-auth", Version},
		[2]string{"freebuff", strings.TrimSpace(fbVersion + "  " + s.Dim(path))},
		[2]string{"accounts", fmt.Sprint(len(state.Accounts))},
	)
	if len(state.Accounts) == 0 {
		s.Hints([2]string{"freebuff-auth login --alias work", "add your first account"})
	} else {
		s.Hints([2]string{"freebuff-auth list", "see your accounts"})
	}
	return nil
}
