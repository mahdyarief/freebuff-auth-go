package cli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// pruneLeftovers reports unused profile folders and, with prune, deletes the
// ones that lose nothing: history sharing copies chats into the shared store,
// so a folder whose chats all live elsewhere is a duplicate, not a backup.
func pruneLeftovers(mgr *registry.Manager, kept []registry.Leftover, prune bool, checks *[]check, fixed *[]string) {
	type measured struct {
		lo  registry.Leftover
		st  registry.LeftoverStats
		err error
	}
	all := make([]measured, 0, len(kept))
	for _, lo := range kept {
		st, err := mgr.Measure(lo)
		all = append(all, measured{lo: lo, st: st, err: err})
	}

	// --fix alone only settles interrupted relogins and empty folders; a
	// non-empty folder may hold chats, so it stays unless --prune says so.
	if !prune {
		safe, held, signedIn := 0, 0, 0
		for _, m := range all {
			if m.err == nil && m.st.Chats == 0 {
				safe++
			}
			if m.err == nil && m.st.Chats > 0 {
				held++
			}
			if m.lo.HasLogin {
				signedIn++
			}
		}
		detail := fmt.Sprintf("%s no account uses", plural(len(all), "folder", "folders"))
		if signedIn > 0 {
			detail += fmt.Sprintf(" (%d still signed in)", signedIn)
		}
		if safe > 0 {
			detail += fmt.Sprintf("; %s hold no chat of their own", plural(safe, "does", "do"))
		}
		if held > 0 {
			detail += fmt.Sprintf("; %s hold %s only there", plural(held, "does", "do"), plural(held, "a chat", "chats"))
		}
		detail += "; they may hold chats. Bring one back with freebuff-auth import <folder>"
		if safe > 0 {
			detail += fmt.Sprintf("; doctor --fix --prune deletes the %s that lose nothing (backed up in backups/)", plural(safe, "duplicate", "duplicates"))
		}
		*checks = append(*checks, check{Name: "unused-profiles", OK: true, Detail: detail})
		return
	}

	removed := 0
	var failed, held []string
	for _, m := range all {
		name := filepath.Base(m.lo.Dir)
		if m.err != nil {
			failed = append(failed, name+" ("+m.err.Error()+")")
			continue
		}
		if m.st.Chats > 0 {
			held = append(held, fmt.Sprintf("%s (%d)", name, m.st.Chats))
			continue
		}
		if err := mgr.DeleteLeftover(m.lo); err != nil {
			failed = append(failed, name+" ("+err.Error()+")")
			continue
		}
		removed++
	}
	if removed > 0 {
		*fixed = append(*fixed, fmt.Sprintf("removed %s no account uses (backed up in backups/, logins signed out)", plural(removed, "unused profile", "unused profiles")))
	}
	if len(held) > 0 {
		*checks = append(*checks, check{Name: "unused-profiles", Warning: true,
			Detail: fmt.Sprintf("%s kept, each with a chat no other store has: %s. Bring one back with freebuff-auth import <folder>, or delete its folder to drop that chat",
				plural(len(held), "folder", "folders"), joinList(held))})
	}
	if len(failed) > 0 {
		*checks = append(*checks, check{Name: "unused-profiles", Warning: true,
			Detail: "could not remove " + joinList(failed)})
	}
}

// joinList renders names as "a, b and c" for check details.
func joinList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
