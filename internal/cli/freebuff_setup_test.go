package cli

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// fakeSetup simulates a machine without Freebuff; install "puts it on PATH".
func fakeSetup(interactive bool, answer string) (*freebuffSetup, *int) {
	installed := false
	installs := 0
	f := &freebuffSetup{
		resolve: func() (string, error) {
			if installed {
				return "/usr/bin/freebuff", nil
			}
			return "", fmt.Errorf("%w (install it)", freebuff.ErrNotInstalled)
		},
		install: func() error {
			installs++
			installed = true
			return nil
		},
		interactive: interactive,
		in:          strings.NewReader(answer),
		out:         ui.Err,
	}
	return f, &installs
}

func TestEnsureFreebuff_PresentNeedsNothing(t *testing.T) {
	t.Setenv("FREEBUFF_BIN", "")
	f, installs := fakeSetup(true, "")
	f.resolve = func() (string, error) { return "/bin/freebuff", nil }
	if path, err := f.ensure(false); err != nil || path != "/bin/freebuff" || *installs != 0 {
		t.Fatalf("path=%q err=%v installs=%d", path, err, *installs)
	}
}

func TestEnsureFreebuff_AsksAndInstallsOnYes(t *testing.T) {
	t.Setenv("FREEBUFF_BIN", "")
	for _, answer := range []string{"\n", "y\n", "YES\n"} {
		f, installs := fakeSetup(true, answer)
		path, err := f.ensure(false)
		if err != nil || path != "/usr/bin/freebuff" || *installs != 1 {
			t.Fatalf("answer %q: path=%q err=%v installs=%d", answer, path, err, *installs)
		}
	}
}

func TestEnsureFreebuff_NoMeansNoInstall(t *testing.T) {
	t.Setenv("FREEBUFF_BIN", "")
	f, installs := fakeSetup(true, "n\n")
	if _, err := f.ensure(false); !errors.Is(err, errFreebuffMissing) || *installs != 0 {
		t.Fatalf("err=%v installs=%d", err, *installs)
	}
}

// Scripts and CI must never hang on a prompt or install behind the user's back.
func TestEnsureFreebuff_NonInteractiveFailsWithTheFix(t *testing.T) {
	t.Setenv("FREEBUFF_BIN", "")
	f, installs := fakeSetup(false, "y\n")
	_, err := f.ensure(false)
	if !errors.Is(err, errFreebuffMissing) || *installs != 0 {
		t.Fatalf("err=%v installs=%d", err, *installs)
	}
	if !strings.Contains(err.Error(), "npm install -g freebuff") {
		t.Fatalf("the error must say how to fix it: %v", err)
	}
}

func TestEnsureFreebuff_AssumeYesInstallsWithoutAsking(t *testing.T) {
	t.Setenv("FREEBUFF_BIN", "")
	f, installs := fakeSetup(false, "")
	if path, err := f.ensure(true); err != nil || path == "" || *installs != 1 {
		t.Fatalf("path=%q err=%v installs=%d", path, err, *installs)
	}
}

// An explicit FREEBUFF_BIN is never installed over: the user is told to fix it.
func TestEnsureFreebuff_StaleFreebuffBinIsReportedNotInstalled(t *testing.T) {
	f, installs := fakeSetup(true, "y\n")
	f.resolve = func() (string, error) {
		return "", fmt.Errorf("%w (%w): FREEBUFF_BIN points at /gone", freebuff.ErrNotInstalled, freebuff.ErrStaleBin)
	}
	if _, err := f.ensure(true); err == nil || *installs != 0 {
		t.Fatalf("err=%v installs=%d", err, *installs)
	}
}

func TestEnsureFreebuff_InstallFailureIsReturned(t *testing.T) {
	t.Setenv("FREEBUFF_BIN", "")
	f, _ := fakeSetup(true, "y\n")
	f.install = func() error { return errors.New("EACCES") }
	if _, err := f.ensure(false); err == nil || !strings.Contains(err.Error(), "EACCES") {
		t.Fatalf("want the npm error, got %v", err)
	}
}
