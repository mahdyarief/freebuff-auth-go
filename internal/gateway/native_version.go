package gateway

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
)

// nativeVersionTimeout bounds the one-time `freebuff --version` probe.
const nativeVersionTimeout = 3 * time.Second

// semverPattern is a strict MAJOR.MINOR.PATCH match with optional pre-release
// and build metadata.
var semverPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// localCLIVersionResolver is the test seam for the startup version probe.
var localCLIVersionResolver = resolveLocalCLIVersion

// resolveLocalCLIVersion probes `freebuff --version` and returns a strict
// semver, or "" on failure or in the sandbox. It runs once at native startup
// (NewHandler), never per HTTP request.
func resolveLocalCLIVersion() string {
	if sandbox.Enabled() {
		return ""
	}
	bin, err := freebuff.ResolveBinary()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), nativeVersionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return ""
	}
	return parseSemver(string(out))
}

// parseSemver returns the first strict-semver field from version output, or "".
func parseSemver(out string) string {
	for _, field := range strings.Fields(out) {
		field = strings.TrimPrefix(field, "v")
		if semverPattern.MatchString(field) {
			return field
		}
	}
	return ""
}
