package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/activity"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// Test seams for activity detection.
var (
	detectActivity = activity.Detect
	loadProcTree   = activity.LoadTree
)

const sessionsUsage = "usage: freebuff-auth sessions [--idle|--working]"

// parseSessionsFilter parses `sessions` flags. It returns the wanted state,
// or "" for no filter (which includes unknown sessions).
func parseSessionsFilter(args []string) (activity.State, error) {
	want := activity.State("")
	for _, arg := range args {
		switch arg {
		case "--idle":
			if want == activity.Working {
				return "", fmt.Errorf(sessionsUsage)
			}
			want = activity.Idle
		case "--working":
			if want == activity.Idle {
				return "", fmt.Errorf(sessionsUsage)
			}
			want = activity.Working
		default:
			return "", fmt.Errorf(sessionsUsage)
		}
	}
	return want, nil
}

func sessionsEmptyMessage(filter activity.State) string {
	switch filter {
	case activity.Idle:
		return "No idle sessions."
	case activity.Working:
		return "No working sessions."
	default:
		return "No running sessions."
	}
}

// sessionActivity runs activity detection for every record, keyed by pid.
// The process tree is loaded once; peers are counted per
// (resolved projects dir, cwd basename), which is the attribution unit
// Detect needs. In history-link mode several accounts share one projects
// dir, so the resolved path (not the per-account profile dir) keys peers.
func sessionActivity(state *registry.State, records []runs.RunRecord) map[int]activity.Result {
	out := make(map[int]activity.Result, len(records))
	if len(records) == 0 {
		return out
	}
	tree, _ := loadProcTree()

	profileDir := make(map[string]string, len(state.Accounts))
	peerRoot := make(map[string]string, len(state.Accounts))
	for _, acc := range state.Accounts {
		profileDir[acc.Key] = acc.ConfigDir
		peerRoot[acc.Key] = resolvedProjectsDir(acc.ConfigDir)
	}
	peerKey := func(r runs.RunRecord) string {
		return peerRoot[r.AccountKey] + "\x00" + filepath.Base(r.CWD)
	}
	peers := make(map[string]int, len(records))
	for _, r := range records {
		peers[peerKey(r)]++
	}

	now := time.Now()
	for _, r := range records {
		in := activity.Input{
			PID:        r.PID,
			ProfileDir: profileDir[r.AccountKey],
			CWD:        r.CWD,
			StartedAt:  parseRunTime(r.StartedAt),
			ChatID:     r.ChatID,
		}
		out[r.PID] = detectActivity(in, tree, peers[peerKey(r)], now)
	}
	return out
}

// resolvedProjectsDir resolves an account's projects dir. In history-link
// mode it is a symlink to the shared store; resolving makes accounts that
// share the store count as peers. Falls back to the profile dir itself when
// the projects dir does not resolve (for example it does not exist yet).
func resolvedProjectsDir(configDir string) string {
	if configDir == "" {
		return configDir
	}
	if resolved, err := filepath.EvalSymlinks(filepath.Join(configDir, "projects")); err == nil {
		return resolved
	}
	return configDir
}

// parseRunTime parses a run record timestamp; unparsable values stay zero.
func parseRunTime(s string) time.Time {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// filterSessionRecords keeps only records in the wanted state (all when want
// is ""). Order is preserved.
func filterSessionRecords(records []runs.RunRecord, acts map[int]activity.Result, want activity.State) []runs.RunRecord {
	if want == "" {
		return records
	}
	out := make([]runs.RunRecord, 0, len(records))
	for _, r := range records {
		if acts[r.PID].State == want {
			out = append(out, r)
		}
	}
	return out
}

// sessionJSON builds the JSON objects for sessions. Activity fields are
// additive: state always, the rest only when present.
func sessionJSON(state *registry.State, records []runs.RunRecord, acts map[int]activity.Result, withName bool) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(records))
	for _, r := range records {
		obj := map[string]interface{}{
			"account_key": r.AccountKey,
			"pid":         r.PID,
			"started_at":  r.StartedAt,
			"cwd":         r.CWD,
			"args_hash":   r.ArgsHash,
			"chat_id":     r.ChatID,
		}
		if withName {
			obj["account_name"] = sessionAccountName(state, r.AccountKey)
		}
		res := acts[r.PID]
		st := res.State
		if st == "" {
			st = activity.Unknown
		}
		obj["state"] = string(st)
		if !res.LastActivityAt.IsZero() {
			obj["last_activity_at"] = res.LastActivityAt.Format(time.RFC3339)
		}
		if res.ChatID != "" {
			obj["active_chat_id"] = res.ChatID
		}
		if res.Reason != "" {
			obj["state_reason"] = res.Reason
		}
		out = append(out, obj)
	}
	return out
}

func (a *App) cmdSessions(mgr *registry.Manager) error {
	filter, err := parseSessionsFilter(a.args[1:])
	if err != nil {
		return err
	}

	var records []runs.RunRecord
	if s := runs.NewStore(); s != nil {
		records, _ = s.List()
	}

	// Sessions show the display name of their account, like list/current do.
	state, err := mgr.List()
	if err != nil {
		return err
	}

	acts := sessionActivity(&state, records)
	filtered := filterSessionRecords(records, acts, filter)

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"sessions": sessionJSON(&state, filtered, acts, true),
		})
	}

	if len(filtered) == 0 && filter != "" {
		ui.Out.Printf("  %s\n", ui.Out.Dim(sessionsEmptyMessage(filter)))
		return nil
	}
	printSessionTable(ui.Out, &state, filtered, acts, "")
	if len(records) == 0 {
		ui.Out.Println()
		ui.Out.Hints([2]string{"freebuff-auth run -a <name>", "start one; each account can run in its own terminal"})
	}
	return nil
}

func sessionAccountName(state *registry.State, key string) string {
	for _, acc := range state.Accounts {
		if acc.Key == key {
			return runs.NameForAccount(acc)
		}
	}
	return key
}

// printSessionTable lists running sessions, or says there are none.
// emptyMsg replaces the default "No running sessions." when set.
func printSessionTable(s *ui.Stream, state *registry.State, records []runs.RunRecord, acts map[int]activity.Result, emptyMsg string) {
	if len(records) == 0 {
		if emptyMsg == "" {
			emptyMsg = "No running sessions."
		}
		s.Printf("  %s\n", s.Dim(emptyMsg))
		return
	}
	counts := map[activity.State]int{}
	for _, r := range records {
		st := acts[r.PID].State
		if st == "" {
			st = activity.Unknown
		}
		counts[st]++
	}
	title := fmt.Sprintf("%s  %s", s.Bold("Running sessions"), s.Dim(fmt.Sprint(len(records))))
	parts := []string{
		fmt.Sprintf("%d working", counts[activity.Working]),
		fmt.Sprintf("%d idle", counts[activity.Idle]),
	}
	if counts[activity.Unknown] > 0 {
		parts = append(parts, fmt.Sprintf("%d unknown", counts[activity.Unknown]))
	}
	s.Printf("%s  %s\n", title, s.Dim(strings.Join(parts, " "+ui.SymDot+" ")))

	t := ui.Table{Columns: []ui.Column{
		{Header: "PID", Align: ui.Right},
		{Header: "ACCOUNT"},
		{Header: "STATE"},
		{Header: "ACTIVE"},
		{Header: "STARTED"},
		{Header: "DIRECTORY", Max: 44},
		{Header: "CHAT"},
	}}
	for _, r := range records {
		name := registry.Sanitize(ui.Truncate(sessionAccountName(state, r.AccountKey), 24))
		res := acts[r.PID]
		chatID := r.ChatID
		if chatID == "" {
			chatID = res.ChatID
		}
		t.Rows = append(t.Rows, []string{
			s.Dim(fmt.Sprint(r.PID)),
			s.Accent(name),
			stateLabel(s, res.State),
			activeLabel(s, res.LastActivityAt),
			s.Dim(sinceLabel(r.StartedAt)),
			ui.Truncate(r.CWD, 44),
			s.Dim(chatID),
		})
	}
	t.Print(s)
}

// stateLabel renders an activity state: working stands out, the rest is dim.
func stateLabel(s *ui.Stream, st activity.State) string {
	switch st {
	case activity.Working:
		return s.Green(string(st))
	case activity.Idle:
		return s.Dim(string(st))
	default:
		return s.Dim(string(activity.Unknown))
	}
}

// activeLabel renders the last activity time as "5m ago", or "-" when none.
func activeLabel(s *ui.Stream, t time.Time) string {
	if t.IsZero() {
		return s.Dim("-")
	}
	return s.Dim(sinceLabel(t.Format(time.RFC3339)))
}

// sinceLabel turns an RFC 3339 timestamp into "5m ago" style text.
func sinceLabel(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		t, err = time.Parse(time.RFC3339Nano, ts)
	}
	if err != nil {
		return ts
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm ago", int(d.Hours()), int(d.Minutes())%60)
	default:
		return t.Local().Format("2006-01-02 15:04")
	}
}
