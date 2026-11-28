package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/backup"
	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/history"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

// historyProfiles adapts registry accounts to history.Profile so the history
// package never imports the registry.
func historyProfiles(state *registry.State) []history.Profile {
	out := make([]history.Profile, 0, len(state.Accounts))
	for _, acc := range state.Accounts {
		out = append(out, history.Profile{Key: acc.Key, Dir: acc.ConfigDir})
	}
	return out
}

func (a *App) cmdHistory(mgr *registry.Manager) error {
	if len(a.args) < 2 {
		return fmt.Errorf("usage: freebuff-auth history <status|enable|disable|sync|doctor|export>")
	}
	sub := a.args[1]
	args := a.args[2:]

	state, err := mgr.List()
	if err != nil {
		return err
	}
	profiles := historyProfiles(&state)

	switch sub {
	case "status":
		return a.historyStatus(mgr, profiles)
	case "enable":
		return a.historyEnable(mgr, &state, profiles, args)
	case "disable":
		return a.historyDisable(mgr, &state, profiles, args)
	case "sync":
		return a.historySync(mgr, profiles)
	case "doctor":
		return a.historyDoctor(mgr, profiles, args)
	case "export":
		return a.historyExport(mgr, args)
	default:
		return fmt.Errorf("unknown history subcommand: %s", sub)
	}
}

func (a *App) historyStatus(mgr *registry.Manager, profiles []history.Profile) error {
	layout := history.Layout{Home: mgr.Root}
	st, err := history.StatusOf(mgr.Root, profiles)
	if err != nil {
		return err
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"history": st,
		})
	}

	fmt.Printf("Mode: %s\n", st.Mode)
	fmt.Printf("Shared chats: %d in %d projects\n", st.SharedChats, st.SharedProjects)
	fmt.Printf("Linked profiles: %d of %d\n", st.LinkedProfiles, len(profiles))
	fmt.Printf("Known owners: %d\n", st.Owners)
	if st.PendingMigr {
		fmt.Printf("Pending migration: %s\n", layout.Migration())
	}
	if st.Mode == config.HistoryOff {
		fmt.Println("Shared history is off. Enable with: freebuff-auth history enable")
	}
	return nil
}

func (a *App) historyEnable(mgr *registry.Manager, state *registry.State, profiles []history.Profile, args []string) error {
	yes := false
	mode := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--yes" || args[i] == "-y":
			yes = true
		case args[i] == "--mode" && i+1 < len(args):
			i++
			mode = args[i]
		case strings.HasPrefix(args[i], "--mode="):
			mode = strings.TrimPrefix(args[i], "--mode=")
		default:
			return fmt.Errorf("usage: freebuff-auth history enable [--yes] [--mode link|sync]")
		}
	}
	if mode != "" && mode != config.HistoryLink && mode != config.HistorySync {
		return fmt.Errorf("unknown history mode %q", mode)
	}

	// Never migrate under a live session.
	if running, err := runs.NewStore().RunningAccountKeys(); err == nil && len(running) > 0 {
		return fmt.Errorf("freebuff is running for %d account(s); stop it before enabling shared history", len(running))
	}

	if !yes {
		return fmt.Errorf("shared history correlates accounts; re-run with --yes to confirm")
	}

	// Back up every projects/ tree before touching it.
	for _, p := range profiles {
		src := filepath.Join(p.Dir, "projects")
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if _, err := backup.Dir(src, filepath.Join(mgr.Root, "backups"), "history"); err != nil {
			return fmt.Errorf("backing up %s: %w", src, err)
		}
	}

	if err := history.Enable(mgr.Root, history.EnableOptions{
		Profiles:   profiles,
		LiveDir:    mgr.OriginalDir,
		Mode:       mode,
		FreshTrace: true,
	}); err != nil {
		return err
	}

	st, err := history.StatusOf(mgr.Root, profiles)
	if err != nil {
		return err
	}
	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"history": st})
	}
	fmt.Printf("Shared history enabled (%s mode).\n", st.Mode)
	fmt.Printf("  Shared chats: %d\n", st.SharedChats)
	fmt.Printf("  Linked profiles: %d\n", st.LinkedProfiles)
	fmt.Println("Note: chats are shared across accounts; fresh traces are used when resuming another account's chat.")
	return nil
}

func (a *App) historyDisable(mgr *registry.Manager, state *registry.State, profiles []history.Profile, args []string) error {
	yes := false
	keepOnlyActive := false
	for _, arg := range args {
		switch arg {
		case "--yes", "-y":
			yes = true
		case "--keep-only-active":
			keepOnlyActive = true
		default:
			return fmt.Errorf("usage: freebuff-auth history disable [--yes] [--keep-only-active]")
		}
	}
	if !yes {
		return fmt.Errorf("this copies shared chats back into every profile; re-run with --yes to confirm")
	}

	if err := history.Disable(mgr.Root, history.DisableOptions{
		Profiles:       profiles,
		LiveDir:        mgr.OriginalDir,
		KeepOnlyActive: keepOnlyActive,
		ActiveKey:      state.Active,
	}); err != nil {
		return err
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"history": map[string]string{"mode": config.HistoryOff}})
	}
	fmt.Println("Shared history disabled; each profile has its own copy again.")
	return nil
}

func (a *App) historySync(mgr *registry.Manager, profiles []history.Profile) error {
	layout := history.Layout{Home: mgr.Root}
	cfg, err := config.Load(mgr.Root)
	if err != nil {
		return err
	}
	if cfg.Mode() == config.HistoryOff {
		return fmt.Errorf("shared history is off; run history enable first")
	}

	merged := 0
	for _, p := range profiles {
		if err := layout.SyncOut(p); err != nil {
			return fmt.Errorf("syncing %s: %w", history.SanitizeName(p.Dir), err)
		}
		merged++
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"synced_profiles": merged})
	}
	fmt.Printf("Synced %d profile(s) into the shared store.\n", merged)
	return nil
}

func (a *App) historyDoctor(mgr *registry.Manager, profiles []history.Profile, args []string) error {
	fix := false
	for _, arg := range args {
		switch arg {
		case "--fix":
			fix = true
		default:
			return fmt.Errorf("usage: freebuff-auth history doctor [--fix]")
		}
	}

	problems, err := history.Doctor(mgr.Root, profiles, fix)
	if err != nil {
		return err
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"problems": problems,
			"fixed":    fix,
		})
	}
	if len(problems) == 0 {
		fmt.Println("Shared history looks healthy.")
		return nil
	}
	for _, p := range problems {
		status := "problem"
		if fix && p.Fixable {
			status = "fixed"
		}
		fmt.Printf("[%s] %s: %s", status, p.Kind, p.Path)
		if p.Detail != "" {
			fmt.Printf(" (%s)", p.Detail)
		}
		fmt.Println()
	}
	return nil
}

func (a *App) historyExport(mgr *registry.Manager, args []string) error {
	project := ""
	dst := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--project" && i+1 < len(args):
			i++
			project = args[i]
		case strings.HasPrefix(args[i], "--project="):
			project = strings.TrimPrefix(args[i], "--project=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("usage: freebuff-auth history export [--project P] <output-dir>")
		case dst == "":
			dst = args[i]
		default:
			return fmt.Errorf("usage: freebuff-auth history export [--project P] <output-dir>")
		}
	}
	if dst == "" {
		return fmt.Errorf("usage: freebuff-auth history export [--project P] <output-dir>")
	}

	n, err := history.Layout{Home: mgr.Root}.Export(history.ExportOptions{Project: project, Dst: dst})
	if err != nil {
		return err
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"exported": n, "to": dst})
	}
	fmt.Printf("Exported %d chat(s) to %s (log.jsonl excluded).\n", n, dst)
	return nil
}
