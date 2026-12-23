package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/gateway"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

type askOptions struct {
	auto        bool
	account     string
	model       string
	min         float64
	explicitMin bool
	prompt      string
}

const askUsage = "usage: freebuff-auth ask [auto [<threshold>] | -a <query>] [--model <model>] <prompt>"

// askAutoModel is the public alias reported when no --model was requested.
const askAutoModel = "freebuff-auto"

func parseAskArgs(args []string) (askOptions, error) {
	var o askOptions
	i := 0
	if len(args) > 0 && args[0] == "auto" {
		o.auto = true
		// Same default gate as run auto; an explicit value overrides it.
		o.min = autoMinBucks
		i++
		if i < len(args) && !strings.HasPrefix(args[i], "-") {
			n, err := parseAutoThreshold(args[i])
			if err != nil {
				return o, err
			}
			o.min, o.explicitMin = n, true
			i++
		}
	}
	for ; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			o.prompt = strings.Join(args[i+1:], " ")
			i = len(args)
		case arg == "-a" || arg == "--account":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return o, fmt.Errorf("%s", askUsage)
			}
			i++
			o.account = strings.TrimSpace(args[i])
		case arg == "--model":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return o, fmt.Errorf("%s", askUsage)
			}
			i++
			o.model = strings.TrimSpace(args[i])
		case arg == "--json":
			continue
		case strings.HasPrefix(arg, "-"):
			return o, fmt.Errorf("%s", askUsage)
		default:
			o.prompt = strings.Join(args[i:], " ")
			i = len(args)
		}
	}
	if strings.TrimSpace(o.prompt) == "" {
		return o, fmt.Errorf("%s", askUsage)
	}
	if o.auto && o.account != "" {
		return o, fmt.Errorf("ask auto picks the account itself; drop -a")
	}
	return o, nil
}

func (a *App) cmdAsk(mgr *registry.Manager) error {
	opts, err := parseAskArgs(a.args[1:])
	if err != nil {
		return err
	}
	state, err := mgr.List()
	if err != nil {
		return err
	}

	var acc registry.Account
	switch {
	case opts.auto:
		picked, err := a.pickAutoAccount(mgr, &state, opts.min, opts.explicitMin, false)
		if err != nil {
			return err
		}
		acc = *picked
	case opts.account != "":
		idx, err := registry.ResolveIndex(&state, opts.account)
		if err != nil {
			return err
		}
		acc = state.Accounts[idx]
	default:
		if len(state.Accounts) == 0 {
			return fmt.Errorf("no accounts registered")
		}
		if state.Active == "" && len(state.Accounts) == 1 {
			acc = state.Accounts[0]
			break
		}
		for _, candidate := range state.Accounts {
			if candidate.Key == state.Active {
				acc = candidate
				break
			}
		}
		if acc.Key == "" {
			return fmt.Errorf("no active account")
		}
	}

	store := runs.NewStore()
	// A claim left by a previous run under this PID would look foreign now.
	if err := store.Stop(os.Getpid()); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("checking running sessions: %w", err)
	}
	if pid, err := gatewayClaimHolder(store, acc.Key); err != nil {
		return err
	} else if pid != 0 {
		return fmt.Errorf("account %s is held by the running gateway (pid %d); stop it first", registry.Sanitize(acc.Email), pid)
	}
	if store.HasUncertainClaims() {
		return fmt.Errorf("ask: damaged run records in %s; inspect and clear them first", mgr.Root+"/run")
	}

	chat, _, err := gateway.NewNativeProvider(mgr.Root)
	if err != nil {
		return err
	}
	sched := gateway.NewNativeScheduler(mgr.Root, chat)
	sched.PinNativeAccount(acc.Key)
	defer sched.ReleaseIdleClaims()

	// The prompt was given on the command line, so the operator has already
	// asked for this one-shot turn; admit one session when needed.
	ctx := gateway.WithSessionConsent(context.Background(), func(context.Context, string) bool { return true })

	payload := map[string]any{
		"messages": []map[string]string{{"role": "user", "content": opts.prompt}},
		// Human output streams deltas as they arrive; --json waits for one object.
		"stream": !a.jsonMode,
	}
	if opts.model != "" {
		payload["model"] = opts.model
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}

	var reply strings.Builder
	emit := func(chunk []byte) error {
		text := askReplyText(chunk)
		reply.WriteString(text)
		if !a.jsonMode {
			ui.Out.Printf("%s", text)
		}
		return nil
	}
	if err := sched.Chat(ctx, body, emit); err != nil {
		return askError(err, acc, opts)
	}

	if a.jsonMode {
		model := opts.model
		if model == "" {
			model = askAutoModel
		}
		return a.jsonOutputMap(map[string]any{
			"account": registry.Sanitize(acc.Email),
			"model":   model,
			"text":    reply.String(),
		})
	}
	return nil
}

// askReplyText extracts assistant text from one emitted chat payload, whether
// it is a full completion (message) or a stream delta.
func askReplyText(chunk []byte) string {
	var resp struct {
		Choices []struct {
			Delta   struct{ Content string `json:"content"` } `json:"delta"`
			Message struct{ Content string `json:"content"` } `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(chunk, &resp) != nil {
		return ""
	}
	var b strings.Builder
	for _, c := range resp.Choices {
		b.WriteString(c.Delta.Content)
		b.WriteString(c.Message.Content)
	}
	return b.String()
}

// askError turns the scheduler's fail-closed codes into a next step. It never
// retries and never starts a second session.
func askError(err error, acc registry.Account, opts askOptions) error {
	var apiErr *gateway.APIError
	if !errors.As(err, &apiErr) || apiErr == nil {
		return err
	}
	name := registry.Sanitize(acc.Email)
	switch apiErr.Code {
	case "model_mismatch":
		return fmt.Errorf("account %s's active session uses a different model; wait for it to end or pass the matching --model (freebuff-auth ask -a %s --model <model> ...)", name, name)
	case "model_not_allowed", "catalog_unavailable":
		model := opts.model
		if model == "" {
			model = askAutoModel
		}
		return fmt.Errorf("model %q is not in account %s's open catalog; run freebuff-auth list --refresh to check the account", model, name)
	case "no_session_available", "session_busy":
		return fmt.Errorf("account %s is busy in another freebuff-auth session (see freebuff-auth sessions)", name)
	case "insufficient_balance":
		return fmt.Errorf("account %s does not have enough Freebucks to start a session", name)
	case "no_active_session":
		return fmt.Errorf("account %s has no active session; pass --model <model> to start one", name)
	}
	return err
}
