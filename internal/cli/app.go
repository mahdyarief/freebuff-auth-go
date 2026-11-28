package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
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
	ui.Init(app.noColor || app.jsonMode)

	if len(app.args) == 0 {
		app.usage()
		return nil
	}

	// Answered before touching the registry: installers smoke-test with it.
	if isVersionArg(app.args[0]) {
		return app.cmdVersion()
	}
	if app.args[0] == "switch-help" {
		return app.switchHelp()
	}
	if wantsHelp(app.args[1:]) {
		c, ok := findCommand(app.args[0])
		if !ok {
			return fmt.Errorf("unknown command: %s", app.args[0])
		}
		app.printCommandHelp(ui.Out, c)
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
		return a.cmdHelp()
	default:
		return fmt.Errorf("unknown command: %s", a.args[0])
	}
}
