// Package sandbox implements D4 sandbox guard for freebuff-auth.
// Bila FREEBUFF_AUTH_SANDBOX diset, binary menolak berjalan (exit 70)
// kecuali FREEBUFF_AUTH_HOME dan FREEBUFF_CONFIG_DIR berada di bawah
// direktori sandbox, dan FREEBUFF_BIN menunjuk ke binary palsu.
package sandbox

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const ExitCodeSandboxViolation = 70

// ExitFunc adalah fungsi yang digunakan untuk keluar dari program.
// Pada production, ini adalah os.Exit. Pada test, bisa diganti
// dengan fungsi yang mengembalikan kode exit agar bisa diuji.
type ExitFunc func(int)

var exit ExitFunc = os.Exit

// SetExitFunc digunakan dalam test untuk mengganti fungsi exit.
func SetExitFunc(f ExitFunc) {
	exit = f
}

// ResetExitFunc mengembalikan exit ke os.Exit asli.
func ResetExitFunc() {
	exit = os.Exit
}

// Guard mengecek apakah program berjalan di dalam sandbox yang sesuai.
// Bila FREEBUFF_AUTH_SANDBOX tidak diset, fungsi ini langsung mengembalikan nil.
// Bila diset, fungsi mengecek:
//   - FREEBUFF_AUTH_HOME harus berada di bawah <sandbox>
//   - FREEBUFF_CONFIG_DIR harus berada di bawah <sandbox>
//   - FREEBUFF_BIN harus menunjuk ke binary palsu (di dalam sandbox)
//
// Bila ada yang gagal, program akan keluar dengan exit code 70.
func Guard() {
	sandboxDir := os.Getenv("FREEBUFF_AUTH_SANDBOX")
	if sandboxDir == "" {
		return
	}

	home := os.Getenv("FREEBUFF_AUTH_HOME")
	configDir := os.Getenv("FREEBUFF_CONFIG_DIR")
	fakeBin := os.Getenv("FREEBUFF_BIN")

	if home == "" {
		exit(70)
		return
	}
	if configDir == "" {
		exit(70)
		return
	}
	if fakeBin == "" {
		exit(70)
		return
	}

	sandboxClean := filepath.Clean(sandboxDir)
	homeClean := filepath.Clean(home)
	configClean := filepath.Clean(configDir)
	binClean := filepath.Clean(fakeBin)

	if !strings.HasPrefix(homeClean, sandboxClean+string(filepath.Separator)) &&
		homeClean != sandboxClean {
		exit(70)
		return
	}

	if !strings.HasPrefix(configClean, sandboxClean+string(filepath.Separator)) &&
		configClean != sandboxClean {
		exit(70)
		return
	}

	// Prefer the binary under FReeBUFF_BIN when it points inside the sandbox;
	// otherwise allow any path that lives under the sandbox directory.
	if strings.HasPrefix(binClean, sandboxClean+string(filepath.Separator)) ||
		binClean == sandboxClean {
		return
	}

	// FREEBUFF_BIN berisi path absolut binary palsu; hapus saja.  Sandbox
	// memaksa perintah yang tidak punya fake binary untuk gagal lebih dulu
	// daripada menyentuh data asli.
	exit(70)
	return
}

// Enabled reports whether the process runs inside the test sandbox. Test-only
// hooks must check this so they can never fire on a real installation.
func Enabled() bool {
	return os.Getenv("FREEBUFF_AUTH_SANDBOX") != ""
}

// RequireLoopback exits with the sandbox violation code when a sandboxed run
// would talk to a non-loopback host. Outside a sandbox it does nothing.
func RequireLoopback(baseURL string) {
	if os.Getenv("FREEBUFF_AUTH_SANDBOX") == "" {
		return
	}
	if !isLoopbackURL(baseURL) {
		exit(ExitCodeSandboxViolation)
	}
}

func isLoopbackURL(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	return strings.HasPrefix(host, "127.") || host == "::1"
}
