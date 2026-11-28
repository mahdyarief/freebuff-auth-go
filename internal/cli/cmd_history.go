package cli

import (
	"fmt"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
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
		return fmt.Errorf("usage: freebuff-auth history <status|enable|disable|sync|doctor|export|conflicts>")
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
	case "conflicts":
		return a.historyConflicts(mgr, args)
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

	forks, _ := layout.ConflictList()
	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"history":   st,
			"conflicts": len(forks),
		})
	}

	s := ui.Out
	mode := s.Dim("off " + ui.SymDot + " each account keeps its own chats")
	if st.Mode != config.HistoryOff {
		mode = s.Green(string(st.Mode)) + s.Dim(" "+ui.SymDot+" one history for every account")
	}
	s.Title("Shared history", "")
	s.KV(
		[2]string{"Mode", mode},
		[2]string{"Chats", fmt.Sprintf("%d in %s", st.SharedChats, plural(st.SharedProjects, "project", "projects"))},
		[2]string{"Profiles", fmt.Sprintf("%d of %d linked", st.LinkedProfiles, len(profiles))},
		[2]string{"Owners", fmt.Sprintf("%d known", st.Owners)},
	)
	if len(forks) > 0 {
		s.Warn("%s saved because another session overwrote the chat", plural(len(forks), "fork was", "forks were"))
		s.Hints([2]string{"freebuff-auth history conflicts", "review them"})
	}
	if st.PendingMigr {
		s.Warn("A migration did not finish: %s", layout.Migration())
		s.Hints([2]string{"freebuff-auth history doctor --fix", "finish or roll it back"})
	}
	if st.Mode == config.HistoryOff {
		s.Println()
		s.Hints([2]string{"freebuff-auth history enable --yes", "share /history and --continue across accounts"})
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
	if (history.Layout{Home: mgr.Root}).FallbackUsed() {
		ui.Out.Success("Shared history is on %s", ui.Out.Dim("(sync mode; links unavailable)"))
	} else {
		ui.Out.Success("Shared history is on %s", ui.Out.Dim("("+string(st.Mode)+" mode)"))
	}
	ui.Out.KV(
		[2]string{"Chats", fmt.Sprint(st.SharedChats)},
		[2]string{"Profiles", fmt.Sprintf("%d linked", st.LinkedProfiles)},
	)
	ui.Out.Printf("  %s\n", ui.Out.Dim("Resuming another account's chat starts a fresh trace. Undo with: freebuff-auth history disable --yes"))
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
	ui.Out.Success("Shared history is off %s", ui.Out.Dim("(every profile has its own full copy again)"))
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
	ui.Out.Success("Synced %s into the shared store", plural(merged, "profile", "profiles"))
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
	forks, _ := history.Layout{Home: mgr.Root}.ConflictList()
	defer func() {
		if len(forks) > 0 {
			ui.Out.Printf("  %s %s to review %s\n", ui.Out.Yellow(ui.SymWarn), plural(len(forks), "saved fork", "saved forks"), ui.Out.Dim("(freebuff-auth history conflicts)"))
		}
	}()
	if len(problems) == 0 {
		ui.Out.Success("Shared history looks healthy")
		return nil
	}
	for _, p := range problems {
		mark := ui.Out.Red(ui.SymFail)
		if fix && p.Fixable {
			mark = ui.Out.Green(ui.SymOK + " fixed")
		}
		detail := ""
		if p.Detail != "" {
			detail = ui.Out.Dim(" (" + p.Detail + ")")
		}
		ui.Out.Printf("  %s %s  %s%s\n", mark, ui.Out.Bold(string(p.Kind)), p.Path, detail)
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
	ui.Out.Success("Exported %s to %s %s", plural(n, "chat", "chats"), ui.Out.Bold(dst), ui.Out.Dim("(log.jsonl left out)"))
	return nil
}
