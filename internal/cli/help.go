package cli

import (
	"fmt"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// CommandHelp is one entry of the help registry: the single source for
// `freebuff-auth help` and `freebuff-auth <command> --help`.
type CommandHelp struct {
	Name     string
	Aliases  []string
	Group    string
	Args     string // shown after the name in the overview and usage line
	Summary  string
	Options  [][2]string
	Examples []string
	Notes    []string
}

const (
	groupAccounts = "Accounts"
	groupRun      = "Switch & run"
	groupBucks    = "Freebucks"
	groupHistory  = "Shared history"
	groupServe    = "Gateway"
	groupMaint    = "Maintenance"
)

var helpGroups = []string{groupAccounts, groupRun, groupBucks, groupHistory, groupServe, groupMaint}

const queryNote = "<query> is an account number, alias, email or user id."

// Commands returns the help registry in display order.
func Commands() []CommandHelp {
	return []CommandHelp{
		{Name: "list", Aliases: []string{"ls"}, Group: groupAccounts,
			Args: "[--active] [--no-credits] [--refresh]", Summary: "Accounts with Bucks and running sessions",
			Options: [][2]string{
				{"--active", "Only the active account"},
				{"--no-credits", "Skip the balance fetch (no network)"},
				{"--refresh", "Ignore the 60 s balance cache"},
			},
			Examples: []string{"freebuff-auth list", "freebuff-auth list --no-credits --json"}},
		{Name: "relogin", Group: groupAccounts, Args: "<query>",
			Summary:  "Log an account in again in its own profile (keeps its chats)",
			Notes:    []string{"Use it when list, credits or doctor say accounts share one login."},
			Examples: []string{"freebuff-auth relogin 2"}},
		{Name: "login", Group: groupAccounts, Args: "[--alias NAME]",
			Summary:  "Log in a new account in its own isolated profile",
			Options:  [][2]string{{"--alias NAME", "Display name for the new account"}},
			Notes:    []string{"Runs `freebuff login` with FREEBUFF_CONFIG_DIR set to a fresh profile; the live dir is untouched."},
			Examples: []string{"freebuff-auth login --alias work"}},
		{Name: "import", Group: groupAccounts, Args: "<profile-dir> [--alias NAME]",
			Summary:  "Copy a profile into freebuff-auth and register it",
			Examples: []string{"freebuff-auth import D:/backup/manicode --alias laptop"}},
		{Name: "export", Group: groupAccounts, Args: "<query> <folder> [--chats]",
			Summary: "Write an account as a Freebuff profile folder, to import on another computer",
			Notes: []string{"The folder holds the login token (in credentials.json): treat it like a password.",
				"--chats also copies the account's chats and prompt history."},
			Examples: []string{"freebuff-auth export work D:/move/work", "freebuff-auth export 2 ~/backup/acc2 --chats"}},
		{Name: "rename", Group: groupAccounts, Args: "<query> <name|--clear>",
			Summary:  "Set or clear an account's display name",
			Notes:    []string{"Only the name changes; the profile folder stays where it is (the keychain item is keyed by its path)."},
			Examples: []string{"freebuff-auth rename 2 personal", "freebuff-auth rename personal --clear"}},
		{Name: "remove", Aliases: []string{"rm"}, Group: groupAccounts, Args: "<query> --yes [--force]",
			Summary:  "Forget an account (its files are kept)",
			Options:  [][2]string{{"--yes", "Confirm"}, {"--force", "Allow while a session of it is running"}},
			Examples: []string{"freebuff-auth remove old --yes"}},

		{Name: "switch", Aliases: []string{"use"}, Group: groupRun, Args: "[<query>] [--run] [--no-activate] [-- <args>]",
			Summary: "Make an account active (interactive picker without a query)",
			Options: [][2]string{
				{"--run", "Run Freebuff right after switching"},
				{"--no-activate", "Run the chosen account without changing the active one"},
			},
			Notes:    []string{"Picker: ↑/↓ or j/k move · enter select · r rename · d remove · c refresh Bucks · q quit."},
			Examples: []string{"freebuff-auth switch", "freebuff-auth switch work --run"}},
		{Name: "rotate", Group: groupRun, Args: "[--run]", Summary: "Activate the next account in the list",
			Examples: []string{"freebuff-auth rotate --run"}},
		{Name: "run", Group: groupRun, Args: "[auto [<threshold>] | -a <query>] [--continue <chat-id>] [--fork|--force] [--no-credits] [-- <freebuff-args>]",
			Summary: "Run Freebuff as the active account, or any account with -a",
			Options: [][2]string{
				{"auto [<threshold>]", "Pick the idle account (no running session, fresh balance) whose daily pool resets soonest (parallel-safe); default threshold 20 (quota-exempt counts); an explicit nonnegative decimal N needs a fresh known balance strictly above N"},
				{"-a, --account <query>", "Run this account without touching global state (parallel-safe)"},
				{"--continue <chat-id>", "Resume that chat (same as -- --continue <chat-id>); busy chats follow --fork/--force"},
				{"--fork", "If the chat is open in another session, continue in a copy of it"},
				{"--force", "Resume a chat another session is using (they overwrite each other)"},
				{"--no-credits", "Skip the balance check in the banner"},
			},
			Notes:    []string{"While Freebuff runs, freebuff-auth watches its chats: if another session overwrites one, the overwritten version is saved as a new chat (see history conflicts)."},
			Examples: []string{"freebuff-auth run", "freebuff-auth run -a work", "freebuff-auth run auto", "freebuff-auth run auto 5", "freebuff-auth run auto --continue <chat-id>", "freebuff-auth run -a personal -- --continue", "freebuff-auth run -a work --fork -- --continue <chat-id>"}},
		{Name: "ask", Group: groupRun, Args: "[auto [<threshold>] | -a <query>] [--model <model>] <prompt>",
			Summary: "Send one prompt in one shot and print the reply (streams to the terminal)",
			Options: [][2]string{
				{"auto [<threshold>]", "Pick the idle account whose daily pool resets soonest (same rule as run auto; default threshold 20)"},
				{"-a, --account <query>", "Use this account without touching global state"},
				{"--model <model>", "Model to ask; default the account's active model. An explicit model may start one session (see below)"},
			},
			Notes:    []string{"Because the prompt is given on the command line, ask admits one billable session when the account has none, without a separate confirmation. serve --native keeps its 409 session_start_required.", "Human output streams deltas as they arrive; --json buffers the reply into one object."},
			Examples: []string{"freebuff-auth ask --model deepseek-v4.1-flash-high 'say hai'", "freebuff-auth ask auto 0 --model deepseek-v4.1-flash-high 'say hai'", "freebuff-auth ask -a work 'summarize this'"}},
		{Name: "models", Group: groupRun, Args: "[-a <query>] [--all]",
			Summary: "List an account's model IDs with names and open/locked state",
			Options: [][2]string{
				{"-a, --account <query>", "Read this account's catalog (default the active one)"},
				{"--all", "Also show locked models"},
			},
			Notes:    []string{"IDs come from the account's live Freebuff catalog and can change when the server refreshes it; pass one to ask --model or serve."},
			Examples: []string{"freebuff-auth models", "freebuff-auth models -a work --all", "freebuff-auth --json models -a 2"}},
		{Name: "sessions", Group: groupRun, Args: "[--idle|--working]", Summary: "Freebuff processes started by freebuff-auth, working or idle",
			Options: [][2]string{
				{"--idle", "Show only idle sessions"},
				{"--working", "Show only working sessions"},
			},
			Examples: []string{"freebuff-auth sessions", "freebuff-auth sessions --idle", "freebuff-auth sessions --working", "freebuff-auth --json sessions"}},

		{Name: "credits", Group: groupBucks, Args: "[<query>|--all] [--refresh] [--cached] [--source session|usage|auto]",
			Summary: "Freebucks balance: daily pool, wallet, monthly bonus",
			Options: [][2]string{
				{"--all", "Every account"},
				{"--refresh", "Always ask the server (the default for credits)"},
				{"--cached", "Show the cached value only (no network)"},
				{"--source", "session, usage or auto (default: fall back to usage on 404/405)"},
			},
			Notes:    []string{"Reads GET /api/v1/freebuff/session with each account's own token, read-only. When that endpoint is missing, POST /api/v1/usage carries the token in the body only."},
			Examples: []string{"freebuff-auth credits", "freebuff-auth credits --all"}},

		{Name: "history", Group: groupHistory, Args: "<status|enable|disable|sync|doctor|export|conflicts>",
			Summary: "Share chat history (/history, --continue) across accounts",
			Options: [][2]string{
				{"status", "Mode, shared chats, linked profiles"},
				{"enable --yes [--mode link|sync]", "Turn sharing on (backs up projects/ first)"},
				{"disable --yes [--keep-only-active]", "Copy chats back into every profile and turn it off"},
				{"sync", "Merge chats now (sync mode)"},
				{"doctor [--fix]", "Find and repair broken links or half-done migrations"},
				{"export [--project P] <dir>", "Copy chats without log.jsonl"},
				{"conflicts [--clear <fork-id>]", "Chats saved because another session overwrote them"},
			},
			Notes:    []string{"Only projects/ and message-history.json are shared; credentials and device keys never are."},
			Examples: []string{"freebuff-auth history enable --yes", "freebuff-auth history status"}},

		{Name: "serve", Group: groupServe, Args: "[--port N] [--host ADDR] [--keyed|--keyless] [--external] [--native] | monitor [--once] [--json]",
			Summary: "Local OpenAI-compatible gateway (loopback only) and its read-only monitor",
			Options: [][2]string{
				{"--port N", "Listen port on loopback (default 8877)"},
				{"--host ADDR", "Loopback bind address (default 127.0.0.1; 0.0.0.0 is refused)"},
				{"--keyless", "No local API key (loopback only; the default; no key file is created or read)"},
				{"--keyed", "Generate and require a local API key (opt in; --keyless is the default)"},
				{"--external", "Opt in to the external OpenAI-compatible upstream (requires all FREEBUFF_GATEWAY_* settings)"},
				{"--native", "Alias for the default: the built-in native Freebuff provider (existing authorized active idle session only)"},
				{"monitor --once", "Print one snapshot of a running gateway"},
				{"monitor --json", "Print one stable-key JSON snapshot (implies --once)"},
			},
			Notes: []string{
				"Keyless is the default: no key is created or read. Pass --keyed to generate a local key in the auth home and print it once.",
				"Native is the default provider. It refuses any FREEBUFF_GATEWAY_UPSTREAM_* variable, even if partial, and never falls back to an external upstream.",
				"Pass --external to use an external OpenAI-compatible upstream, configured only with FREEBUFF_GATEWAY_UPSTREAM_URL (base ending /v1, https or loopback), FREEBUFF_GATEWAY_UPSTREAM_KEY and FREEBUFF_GATEWAY_MODEL.",
				"--external cannot be combined with --native, and external settings without --external are refused with a hint.",
				"--keyed and --keyless are mutually exclusive.",
				"The monitor is local and read-only; Ctrl+C closes the monitor only, never the gateway.",
			},
			Examples: []string{"freebuff-auth serve", "freebuff-auth serve --keyed", "freebuff-auth serve --external", "freebuff-auth serve monitor --once", "freebuff-auth serve monitor --json"}},
		{Name: "current", Group: groupMaint, Summary: "The active account"},
		{Name: "status", Group: groupMaint, Summary: "All accounts plus running sessions"},
		{Name: "paths", Aliases: []string{"path"}, Group: groupMaint, Args: "<query>", Summary: "Where an account's files live"},
		{Name: "doctor", Group: groupMaint, Args: "[--no-network] [--fix [--prune]]",
			Summary: "Check binary, registry, profiles, history and the balance API",
			Options: [][2]string{
				{"--fix", "Repair interrupted relogins and remove empty folders left by failed logins"},
				{"--prune", "With --fix: also delete unused profile folders whose chats all exist elsewhere (backed up first)"},
			}},
		{Name: "backup", Group: groupMaint, Args: "<list|restore FILE>", Summary: "Registry backups (taken before every change)"},
		{Name: "clean", Group: groupMaint, Summary: "Prune old backups (keeps the newest five of each kind)"},
		{Name: "alias", Group: groupMaint, Args: "<set|clear|list>", Summary: "Low-level alias commands (rename is the friendly form)"},
		{Name: "setup", Group: groupMaint, Args: "[--yes]",
			Summary:  "Check that Freebuff is installed, and install it with npm if not",
			Options:  [][2]string{{"--yes", "Install without asking (for scripts)"}},
			Examples: []string{"freebuff-auth setup", "freebuff-auth setup --yes"}},
		{Name: "update", Aliases: []string{"upgrade"}, Group: groupMaint, Args: "[--check] [--auto on|off]",
			Summary: "Install the newest freebuff-auth from npm",
			Options: [][2]string{
				{"--check", "Only say whether a newer release exists"},
				{"--auto on|off", "Install new releases automatically after a command (default off)"},
			},
			Examples: []string{"freebuff-auth update", "freebuff-auth update --check", "freebuff-auth update --auto on"}},
		{Name: "monitor", Group: groupMaint, Args: "[--cwd DIR] [--terminal NAME]... [--check] [--reserve | --verify ID [--recover]] [--compact] [--watch SECONDS] [--table]",
			Summary: "Inspect sessions and coordinate terminal reuse",
			Options: [][2]string{
				{"--cwd DIR", "Project directory to monitor (absolute path used)"},
				{"--terminal NAME", "Terminal or Orca handle to include (repeatable)"},
				{"--check", "Require ready terminals in the specified project"},
				{"--reserve", "Reserve one eligible terminal for this Orca chat for 5 minutes"},
				{"--verify ID", "Check dispatch progress on one project terminal"},
				{"--recover", "With --verify, allow one guarded Enter on a reserved session"},
				{"--compact", "Only print decision fields in JSON"},
				{"--watch SECONDS", "Refresh every N seconds (N >= 5); not with --check"},
				{"--table", "Render the default table output"},
			},
			Examples: []string{"freebuff-auth monitor", "freebuff-auth monitor --cwd /work --terminal term_example --check --json"}},
		{Name: "version", Group: groupMaint, Summary: "Version, commit and platform (also --version, -V)"},
		{Name: "help", Group: groupMaint, Args: "[<command>]", Summary: "This overview, or one command's details"},
	}
}

func findCommand(name string) (CommandHelp, bool) {
	for _, c := range Commands() {
		if c.Name == name {
			return c, true
		}
		for _, a := range c.Aliases {
			if a == name {
				return c, true
			}
		}
	}
	return CommandHelp{}, false
}

// wantsHelp reports whether args (before `--`) ask for help.
func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--help" || a == "-h" {
			return true
		}
	}
	return false
}

func (a *App) usage() { a.printOverview(ui.Out) }

func (a *App) printOverview(s *ui.Stream) {
	s.Printf("%s %s  %s\n\n", s.AccentBold("freebuff-auth"), s.Dim(Version), "multi-account manager for the Freebuff CLI")
	s.Printf("%s\n  freebuff-auth <command> [options]\n", s.Bold("Usage"))

	cmds := Commands()
	width := 0
	for _, c := range cmds {
		if w := ui.Width(commandLabel(c)); w > width {
			width = w
		}
	}
	for _, g := range helpGroups {
		s.Printf("\n%s\n", s.Bold(g))
		for _, c := range cmds {
			if c.Group != g {
				continue
			}
			s.Printf("  %s  %s\n", s.Accent(ui.Pad(commandLabel(c), width)), c.Summary)
		}
	}
	s.Printf("\n%s\n", s.Bold("Global options"))
	s.Printf("  %s  %s\n", ui.Pad("--json", width), "Machine-readable output: {\"ok\":true,\"data\":…} / {\"ok\":false,\"error\":…}")
	s.Printf("  %s  %s\n", ui.Pad("--no-color", width), "Plain output (also NO_COLOR=1)")
	s.Printf("  %s  %s\n", ui.Pad("-h, --help", width), "Help for any command")
	s.Printf("\n%s\n", s.Dim(queryNote))
	s.Printf("%s\n", s.Dim("Docs: https://github.com/mahdyarief/freebuff-auth-go"))
}

func commandLabel(c CommandHelp) string {
	names := append([]string{c.Name}, c.Aliases...)
	return strings.Join(names, ", ")
}

func (a *App) printCommandHelp(s *ui.Stream, c CommandHelp) {
	s.Printf("%s  %s\n\n", s.AccentBold("freebuff-auth "+c.Name), c.Summary)
	usage := "freebuff-auth " + c.Name
	if c.Args != "" {
		usage += " " + c.Args
	}
	s.Printf("%s\n  %s\n", s.Bold("Usage"), usage)
	if len(c.Aliases) > 0 {
		s.Printf("  %s\n", s.Dim("alias: "+strings.Join(c.Aliases, ", ")))
	}
	if len(c.Options) > 0 {
		s.Printf("\n%s\n", s.Bold("Options"))
		width := 0
		for _, o := range c.Options {
			if w := ui.Width(o[0]); w > width {
				width = w
			}
		}
		for _, o := range c.Options {
			s.Printf("  %s  %s\n", s.Accent(ui.Pad(o[0], width)), o[1])
		}
	}
	if len(c.Examples) > 0 {
		s.Printf("\n%s\n", s.Bold("Examples"))
		for _, e := range c.Examples {
			s.Printf("  %s %s\n", s.Dim("$"), e)
		}
	}
	notes := c.Notes
	if strings.Contains(c.Args, "<query>") {
		notes = append(append([]string{}, notes...), queryNote)
	}
	if len(notes) > 0 {
		s.Println()
		for _, n := range notes {
			s.Printf("%s\n", s.Dim(n))
		}
	}
}

// cmdHelp handles `help [<command>]`.
func (a *App) cmdHelp() error {
	if len(a.args) > 1 {
		c, ok := findCommand(a.args[1])
		if !ok {
			return fmt.Errorf("unknown command: %s", a.args[1])
		}
		a.printCommandHelp(ui.Out, c)
		return nil
	}
	a.usage()
	return nil
}
