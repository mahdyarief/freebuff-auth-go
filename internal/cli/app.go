package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
)

// Run is the CLI entry point
func Run(args []string) error {
	sandbox.Guard()

	app := &App{}

	// Global flags are accepted anywhere before `--`; everything after `--` is
	// passed through to Freebuff untouched.
	clean := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; arg {
		case "--":
			clean = append(clean, args[i:]...)
			i = len(args)
		case "--json":
			app.jsonMode = true
		case "--no-color":
			app.noColor = true
		default:
			clean = append(clean, arg)
		}
	}
	app.args = clean

	if len(app.args) == 0 {
		app.usage()
		return nil
	}

	mgr, err := registry.FromEnv()
	if err != nil {
		return fmt.Errorf("cannot determine auth home: %w", err)
	}

	// Ensure run directory exists for session tracking.
	if err := initRunDir(); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("init run dir: %w", err)
	}

	return app.dispatch(mgr)
}

func initRunDir() error {
	home := os.Getenv("FREEBUFF_AUTH_HOME")
	if home == "" {
		return nil
	}
	return os.MkdirAll(filepath.Join(home, "run"), 0o700)
}

type App struct {
	args     []string
	jsonMode bool
	noColor  bool
}

func (a *App) dispatch(mgr *registry.Manager) error {
	switch a.args[0] {
	case "ls", "list":
		return a.cmdList(mgr)
	case "add":
		return a.cmdAdd(mgr)
	case "login":
		return a.cmdLogin(mgr)
	case "import":
		return a.cmdImport(mgr)
	case "switch", "use":
		return a.cmdSwitch(mgr)
	case "rotate":
		return a.cmdRotate(mgr)
	case "rm", "remove":
		return a.cmdRemove(mgr)
	case "rename":
		return a.cmdRename(mgr)
	case "backup":
		return a.cmdBackup(mgr)
	case "alias":
		return a.cmdAlias(mgr)
	case "current":
		return a.cmdCurrent(mgr)
	case "status":
		return a.cmdStatus(mgr)
	case "path", "paths":
		return a.cmdPaths(mgr)
	case "run":
		return a.cmdRunWithAccount(mgr)
	case "sessions":
		return a.cmdSessions(mgr)
	case "credits":
		return a.cmdCredits(mgr)
	case "doctor":
		return a.cmdDoctor(mgr)
	case "clean":
		return a.cmdClean(mgr)
	case "history":
		return a.cmdHistory(mgr)
	case "usage":
		return a.cmdUsage(mgr)
	case "help":
		a.usage()
		return nil
	default:
		return fmt.Errorf("unknown command: %s", a.args[0])
	}
}

func (a *App) usage() {
	fmt.Fprintln(os.Stderr, `Usage: freebuff-auth <command> [options]

Commands:
  ls, list           List registered accounts
  add                Add a new account
  login              Login and add an account
  import             Import an existing profile
  switch, use        Switch to an account
  rotate             Rotate to next account
  rm, remove         Remove an account
  rename             Rename an account (alias)
  alias              Manage account aliases
  current            Show current account
  status             Show detailed status
  path, paths        Show account directories
  run                Run freebuff with current account
  sessions           Show running freebuff-auth sessions
  credits            Show Freebucks balance
  history            Shared chat history (status/enable/disable/sync/doctor/export)
  usage              Show usage information
  help               Show this help

Options:
  --json             Output in JSON format
  --no-color         Disable colored output

Use "freebuff-auth <command> --help" for more information.`)
}
