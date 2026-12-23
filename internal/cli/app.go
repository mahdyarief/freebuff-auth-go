package cli

import (
	"fmt"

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

	// The daily npm version check runs beside the command and reports after it.
	// `serve` (and `serve monitor`) skips the check so the server starts promptly.
	var check *updateCheck
	if app.args[0] != "serve" && app.args[0] != "monitor" {
		check = app.startUpdateCheck(mgr)
	}
	err = app.dispatch(mgr)
	app.finishUpdateCheck(mgr, check, err)
	return err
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
	case "ask":
		return a.cmdAsk(mgr)
	case "models":
		return a.cmdModels(mgr)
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
	case "update", "upgrade":
		return a.cmdUpdate(mgr)
	case "setup":
		return a.cmdSetup(mgr)
	case "export":
		return a.cmdExport(mgr)
	case "relogin":
		return a.cmdRelogin(mgr)
	case "monitor":
		return a.cmdMonitor()
	case "serve":
		return a.cmdServe(mgr)
	default:
		return fmt.Errorf("unknown command: %s", a.args[0])
	}
}
