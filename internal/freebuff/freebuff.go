package freebuff

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/term"
)

// MaxCredentialsBytes is the maximum size of credentials.json we'll read.
const MaxCredentialsBytes int64 = 2 * 1024 * 1024

// terminalReset undoes the terminal modes a TUI can leave behind when it exits
// or is killed: the alternate screen, mouse/focus reporting, bracketed paste,
// kitty keyboard flags, modifyOtherKeys, and a hidden cursor. Same set the
// Freebuff launcher uses on its own teardown paths.
const terminalReset = "\x1b[?1049l" +
	"\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1005l\x1b[?1006l\x1b[?1015l" +
	"\x1b[?1004l\x1b[?2004l" +
	// Pop every kitty keyboard level, not just one: a TUI that pushed twice
	// and then crashed leaves keys arriving as CSI-u numbers.
	"\x1b[<99u\x1b[>4;0m" +
	"\x1b[?25h"

// forwardedSignals are passed on to Freebuff instead of killing this process,
// so Run always gets to restore the terminal after the child exits.
var forwardedSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// Profile represents a parsed freebuff profile from credentials.json.
type Profile struct {
	ID              string `json:"id"`
	Email           string `json:"email"`
	UserID          string `json:"user_id"`
	FingerprintID   string `json:"fingerprintId"`
	FingerprintHash string `json:"fingerprintHash"`
	AuthToken       string `json:"authToken,omitempty"`
	TokenStore      string `json:"tokenStore,omitempty"`
	Name            string `json:"name,omitempty"`
}

// ReadProfile reads and validates a credentials.json from dir.
// Format: { "default": { id, email, user_id, fingerprintId, fingerprintHash, authToken?, tokenStore?, name? } }
// Returns nil if the file doesn't exist or is invalid.
func ReadProfile(dir string) (*Profile, error) {
	path := filepath.Join(dir, "credentials.json")
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	if info.Size() > MaxCredentialsBytes {
		return nil, fmt.Errorf("credentials file exceeds %d bytes", MaxCredentialsBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxCredentialsBytes+1))
	if err != nil {
		return nil, err
	}

	// Parse nested format: { "default": { ... } }
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("invalid JSON in %s: %w", path, err)
	}
	raw, ok := root["default"]
	if !ok {
		return nil, fmt.Errorf("credentials.json missing 'default' profile in %s", path)
	}
	var prof Profile
	if err := json.Unmarshal(raw, &prof); err != nil {
		return nil, fmt.Errorf("invalid default profile in %s: %w", path, err)
	}

	// Validate required fields
	if prof.ID == "" || prof.Email == "" {
		return nil, fmt.Errorf("freebuff credentials.json lacks required fields (id, email) in %s", path)
	}
	if prof.FingerprintID == "" || prof.FingerprintHash == "" {
		return nil, fmt.Errorf("freebuff credentials.json lacks fingerprint fields in %s", path)
	}
	hasToken := prof.AuthToken != "" || prof.TokenStore == "keychain"
	if !hasToken {
		return nil, fmt.Errorf("freebuff credentials.json lacks authToken or tokenStore=keychain in %s", path)
	}
	if len(prof.ID) > 512 || len(prof.Email) > 512 {
		return nil, fmt.Errorf("invalid freebuff profile identifier size in %s", path)
	}
	return &prof, nil
}

// ResolveBinary finds the freebuff binary.
// Order: FREEBUFF_BIN env, PATH via exec.LookPath, ~/.config/manicode/freebuff(.exe).
// ErrNotInstalled means no Freebuff binary could be found.
var ErrNotInstalled = errors.New("the Freebuff CLI is not installed")

// ErrStaleBin means FREEBUFF_BIN is set but points at no file. It also matches
// ErrNotInstalled; callers must not install over an explicit path.
var ErrStaleBin = errors.New("FREEBUFF_BIN points at a missing file")

func ResolveBinary() (string, error) {
	// Check FREEBUFF_BIN env first; it must point at a real file.
	if v := os.Getenv("FREEBUFF_BIN"); v != "" {
		if info, err := os.Stat(v); err != nil || info.IsDir() {
			return "", fmt.Errorf("%w (%w): FREEBUFF_BIN points at %s, which does not exist (fix or unset FREEBUFF_BIN)", ErrNotInstalled, ErrStaleBin, v)
		}
		return v, nil
	}

	// Look in PATH
	if path, err := exec.LookPath("freebuff"); err == nil {
		return path, nil
	}

	// Check common locations
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	// Determine binary name based on OS
	binName := "freebuff"
	if runtime.GOOS == "windows" {
		binName = "freebuff.exe"
	}

	candidates := []string{
		filepath.Join(home, ".config", "manicode", binName),
	}

	for _, cand := range candidates {
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}

	return "", fmt.Errorf("%w (install it with: npm install -g freebuff, or set FREEBUFF_BIN)", ErrNotInstalled)
}

// Run runs freebuff with the given config dir and args.
// It sets FREEBUFF_CONFIG_DIR to configDir and passes args to freebuff.
// stdin, stdout, stderr are connected to the parent process.
// Signals are forwarded.
func Run(configDir string, args []string) error {
	binaryPath, err := ResolveBinary()
	if err != nil {
		return fmt.Errorf("finding freebuff: %w", err)
	}

	// Set up environment
	env := os.Environ()
	// Override FREEBUFF_CONFIG_DIR
	env = append(env, "FREEBUFF_CONFIG_DIR="+configDir)

	// Save the tty settings now: a Freebuff that crashes while in raw mode
	// leaves the shell with no echo and no line editing, and nobody else
	// restores them (the npm launcher never switched to raw itself).
	stdinFd := int(os.Stdin.Fd())
	ttyState, _ := term.GetState(stdinFd)

	cmd := exec.Command(binaryPath, args...)
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Forward Ctrl+C to the child instead of dying on it. A Go process that is
	// killed by a signal never reaches the reset below, which is how a refused
	// session used to leave the shell in mouse-reporting mode. SIGHUP and
	// SIGQUIT are included because the npm wrapper forwards both: a closed
	// terminal otherwise skips the reset and leaves run/<pid>.json behind.
	// Registered before the child starts: a signal that lands while it is
	// being spawned waits in the channel instead of killing this process.
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, forwardedSignals...)
	defer signal.Stop(interrupt)

	if err := cmd.Start(); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("freebuff binary not found at %s (install it with npm install -g freebuff, or fix FREEBUFF_BIN)", binaryPath)
		}
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case sig := <-interrupt:
				_ = cmd.Process.Signal(sig)
			case <-done:
				return
			}
		}
	}()

	runErr := cmd.Wait()

	// The TUI enables alternate screen and mouse reporting; if it exits without
	// turning them off (refused start, crash, Ctrl+C) the shell echoes mouse
	// movement as garbage. Reset unconditionally when attached to a terminal.
	resetTerminal(os.Stdout, term.IsTerminal(int(os.Stdout.Fd())))
	if ttyState != nil {
		_ = term.Restore(stdinFd, ttyState)
	}

	return runErr
}

func resetTerminal(w io.Writer, isTerminal bool) {
	if !isTerminal {
		return
	}
	fmt.Fprint(w, terminalReset)
}

// Env returns the environment variables needed to run freebuff with a given config dir.
func Env(configDir string) []string {
	return []string{
		"FREEBUFF_CONFIG_DIR=" + configDir,
	}
}
