package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/gateway"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

const (
	gatewayDefaultPort  = 8877
	gatewayDefaultHost  = "127.0.0.1"
	gatewayDrainTimeout = 10 * time.Second
	gatewayKeyFileName  = "gateway.key"
	gatewayKeyPrefix    = "fba_"
)

const serveUsage = "usage: freebuff-auth serve [--port N] [--host ADDR] [--keyed|--keyless] [--external] [--native] | serve monitor [--once] [--json]"

var gatewayExternalEnvNames = []string{
	"FREEBUFF_GATEWAY_UPSTREAM_URL",
	"FREEBUFF_GATEWAY_UPSTREAM_KEY",
	"FREEBUFF_GATEWAY_MODEL",
}

type serveOptions struct {
	port     int
	host     string
	keyless  bool
	keyed    bool // --keyed was passed; keyless is the default
	native   bool
	external bool
}

// useExternal reports whether the explicit external OpenAI-compatible upstream
// is selected. Native is the default; --native is kept as an alias.
func (o serveOptions) useExternal() bool { return o.external }

type monitorOptions struct {
	once bool
	json bool
}

// cmdServe starts the local OpenAI-compatible gateway, or runs the read-only
// monitor against an already-running gateway.
func (a *App) cmdServe(mgr *registry.Manager) error {
	if len(a.args) > 1 && a.args[1] == "monitor" {
		return a.cmdServeMonitor(mgr)
	}
	opts, err := parseServeOptions(a.args[1:])
	if err != nil {
		return err
	}
	if !opts.useExternal() {
		// Native is the default; it never falls back to the external adapter, so
		// any external provider setting is refused before listening.
		if err := validateNativeServeEnvironment(); err != nil {
			return err
		}
	}
	if !isLoopbackHost(opts.host) {
		return fmt.Errorf("serve: host %q is not a loopback address (use 127.0.0.1 or ::1)", opts.host)
	}

	var (
		chat   gateway.ChatFunc
		models []string
	)
	if opts.useExternal() {
		chat, models, err = gateway.NewProvider(mgr.Root)
	} else {
		chat, models, err = gateway.NewNativeProvider(mgr.Root)
	}
	if err != nil {
		return err
	}

	key := ""
	if !opts.keyless {
		k, created, err := loadOrCreateGatewayKey(mgr.Root)
		if err != nil {
			return err
		}
		key = k
		if created {
			fmt.Fprintf(errStream(), "Gateway API key created (saved to %s, shown once): %s\n", gatewayKeyPath(mgr.Root), k)
		}
	}
	var sched *gateway.Scheduler
	var handler http.Handler
	if opts.useExternal() {
		sched = gateway.NewScheduler(mgr.Root, chat)
		handler = gateway.NewHandler(key, models, sched.Chat)
	} else {
		sched = gateway.NewNativeScheduler(mgr.Root, chat)
		consent := newSessionConsent()
		handler = gateway.NewHandler(key, models, func(ctx context.Context, body []byte, emit func([]byte) error) error {
			if consent != nil {
				ctx = gateway.WithSessionConsent(ctx, consent)
			}
			return sched.Chat(ctx, body, emit)
		}, sched.NativeModels)
	}

	addr := net.JoinHostPort(opts.host, strconv.Itoa(opts.port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("serve: cannot listen on %s: %w", addr, err)
	}
	if tcp, ok := ln.Addr().(*net.TCPAddr); !ok || !tcp.IP.IsLoopback() {
		_ = ln.Close()
		return fmt.Errorf("serve: listener %s is not loopback", ln.Addr())
	}

	mode := "keyed"
	if opts.keyless {
		mode = "keyless"
	}
	fmt.Fprintf(errStream(), "Gateway listening on http://%s (%s, Ctrl+C to stop)\n", ln.Addr().String(), mode)
	var stopAdmissions func()
	if stopper, ok := any(sched).(interface{ StopAdmissions() }); ok {
		stopAdmissions = stopper.StopAdmissions
	}
	var releaseClaims func()
	if releaser, ok := any(sched).(interface{ ReleaseIdleClaims() }); ok {
		releaseClaims = releaser.ReleaseIdleClaims
	}
	return runGatewayServer(context.Background(), mgr.Root, ln, handler, sched.Snapshot, stopAdmissions, releaseClaims)
}

// runGatewayServer serves HTTP and the owner-only monitor socket until a
// termination signal arrives, then cancels queued admissions, drains active
// requests to a finite deadline, and cancels anything still running.
func runGatewayServer(base context.Context, home string, ln net.Listener, handler http.Handler, snapshot func() map[string]any, stopAdmissions, releaseClaims func()) error {
	rootCtx, rootCancel := context.WithCancel(base)
	defer rootCancel()

	wrapped := withCancellableContext(rootCtx, handler)
	srv := &http.Server{
		Handler:           wrapped,
		ReadHeaderTimeout: 10 * time.Second,
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	monitorErr := make(chan error, 1)
	go func() { monitorErr <- gateway.ServeMonitor(rootCtx, home, snapshot) }()

	var retErr error
	select {
	case <-rootCtx.Done():
	case <-sig:
	case err := <-serveErr:
		serveErr = nil
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			retErr = err
		}
	case err := <-monitorErr:
		if err != nil {
			retErr = fmt.Errorf("serve monitor socket: %w", err)
		}
	}

	if stopAdmissions != nil {
		stopAdmissions()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), gatewayDrainTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
	}
	// HTTP is drained: hand idle accounts back so CLI runs can claim them.
	if releaseClaims != nil {
		releaseClaims()
	}
	rootCancel()
	if serveErr != nil {
		select {
		case err := <-serveErr:
			if err != nil && !errors.Is(err, http.ErrServerClosed) && retErr == nil {
				retErr = err
			}
		case <-time.After(250 * time.Millisecond):
		}
	}
	return retErr
}

// withCancellableContext lets shutdown cancel active upstream calls after the
// drain deadline without canceling them while the drain is still running.
func withCancellableContext(root context.Context, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		stop := context.AfterFunc(root, cancel)
		defer stop()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *App) cmdServeMonitor(mgr *registry.Manager) error {
	opts, err := parseMonitorOptions(a.args[2:])
	if err != nil {
		return err
	}
	if a.jsonMode {
		opts.json = true
	}
	if opts.json {
		opts.once = true
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return gateway.Monitor(ctx, mgr.Root, opts.once, opts.json, ui.Out.W)
}

func parseServeOptions(args []string) (serveOptions, error) {
	// Keyless is the default: no local key is created or read unless --keyed.
	opts := serveOptions{port: gatewayDefaultPort, host: gatewayDefaultHost, keyless: true}
	// Track the explicit flags separately so "both passed" is detectable in
	// either order; neither branch may reset the other.
	var keyedFlag, keylessFlag bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--keyless":
			keylessFlag = true
			opts.keyless = true
		case arg == "--keyed":
			keyedFlag = true
			opts.keyless = false
		case arg == "--native":
			opts.native = true
		case arg == "--external":
			opts.external = true
		case arg == "--port" || strings.HasPrefix(arg, "--port="):
			value, next, ok := flagValue(args, i, "--port")
			if !ok {
				return opts, fmt.Errorf("serve: --port requires a value (1-65535)")
			}
			i = next
			port, err := parsePort(value)
			if err != nil {
				return opts, err
			}
			opts.port = port
		case arg == "--host" || strings.HasPrefix(arg, "--host="):
			value, next, ok := flagValue(args, i, "--host")
			if !ok || strings.TrimSpace(value) == "" {
				return opts, fmt.Errorf("serve: --host requires a loopback address")
			}
			i = next
			opts.host = strings.TrimSpace(value)
			if !isLoopbackHost(opts.host) {
				return opts, fmt.Errorf("serve: host %q is not a loopback address (use 127.0.0.1 or ::1)", opts.host)
			}
		default:
			return opts, fmt.Errorf(serveUsage)
		}
	}
	if opts.native && opts.external {
		return opts, fmt.Errorf("serve: --native and --external are mutually exclusive; native is the default, so pass only --external to use an external upstream")
	}
	if keyedFlag && keylessFlag {
		return opts, fmt.Errorf("serve: --keyed and --keyless are mutually exclusive; pass --keyed for a local key or omit both for keyless")
	}
	opts.keyed = keyedFlag
	return opts, nil
}

// validateNativeServeEnvironment refuses any external upstream setting in the
// default native mode, even a partial one. Native never falls back to the
// external adapter, so a set variable is a configuration error, not a hint.
func validateNativeServeEnvironment() error {
	set := make([]string, 0, len(gatewayExternalEnvNames))
	for _, name := range gatewayExternalEnvNames {
		if value := os.Getenv(name); value != "" {
			set = append(set, name)
		}
	}
	if len(set) > 0 {
		return fmt.Errorf("serve: native mode (default; --native) refuses external provider settings (%s); pass --external to use them, or unset them", strings.Join(set, ", "))
	}
	return nil
}

func parseMonitorOptions(args []string) (monitorOptions, error) {
	var opts monitorOptions
	for _, arg := range args {
		switch arg {
		case "--once":
			opts.once = true
		case "--json":
			opts.json = true
			opts.once = true
		default:
			return opts, fmt.Errorf(serveUsage)
		}
	}
	return opts, nil
}

func flagValue(args []string, i int, name string) (value string, next int, ok bool) {
	arg := args[i]
	if after, found := strings.CutPrefix(arg, name+"="); found {
		return after, i, after != ""
	}
	if arg == name {
		if i+1 >= len(args) {
			return "", i, false
		}
		return args[i+1], i + 1, true
	}
	return "", i, false
}

func parsePort(value string) (int, error) {
	if value == "" {
		return 0, fmt.Errorf("serve: invalid port %q (use 1-65535)", value)
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return 0, fmt.Errorf("serve: invalid port %q (use 1-65535)", value)
		}
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("serve: invalid port %q (use 1-65535)", value)
	}
	return n, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func gatewayKeyPath(home string) string {
	return filepath.Join(home, gatewayKeyFileName)
}

// loadOrCreateGatewayKey reads the local API key, generating and saving it
// with owner-only permissions on first run. Keyless mode never calls this.
func loadOrCreateGatewayKey(home string) (key string, created bool, err error) {
	path := gatewayKeyPath(home)
	if data, err := os.ReadFile(path); err == nil {
		key = strings.TrimSpace(string(data))
		if key == "" {
			return "", false, fmt.Errorf("gateway key file %s is empty; remove it to generate a new key", path)
		}
		return key, false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", false, fmt.Errorf("serve: cannot read gateway key: %w", err)
	}

	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", false, fmt.Errorf("serve: cannot create auth home: %w", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(home, 0o700)
	}
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", false, fmt.Errorf("serve: cannot generate gateway key: %w", err)
	}
	key = gatewayKeyPrefix + hex.EncodeToString(buf[:])

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			data, rerr := os.ReadFile(path)
			if rerr != nil {
				return "", false, fmt.Errorf("serve: cannot read gateway key: %w", rerr)
			}
			key = strings.TrimSpace(string(data))
			if key == "" {
				return "", false, fmt.Errorf("gateway key file %s is empty; remove it to generate a new key", path)
			}
			return key, false, nil
		}
		return "", false, fmt.Errorf("serve: cannot create gateway key file: %w", err)
	}
	if _, err := io.WriteString(f, key+"\n"); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", false, fmt.Errorf("serve: cannot write gateway key file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", false, fmt.Errorf("serve: cannot write gateway key file: %w", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(path, 0o600)
	}
	return key, true, nil
}

func errStream() io.Writer {
	if ui.Err != nil && ui.Err.W != nil {
		return ui.Err.W
	}
	return os.Stderr
}
