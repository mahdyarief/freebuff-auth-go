package orca

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyWorkerListUsesUnboundChat(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "orca")
	const fixture = `#!/bin/sh
set -eu
test "$ORCA_TERMINAL_HANDLE" = term_fixture
case "$1 $2" in
 "orchestration worker-list") test -z "${ORCA_AGENT_SESSION_ID+x}" ;;
 *) test "$ORCA_AGENT_SESSION_ID" = chat_fixture ;;
esac
echo '{"ok":true,"result":{}}'
`
	if err := os.WriteFile(bin, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ORCA_CLI_COMMAND", bin)
	t.Setenv("ORCA_AGENT_SESSION_ID", "chat_fixture")
	t.Setenv("ORCA_TERMINAL_HANDLE", "term_fixture")
	q := orcaQuery(context.Background())
	for _, args := range [][]string{
		{"orchestration", "worker-list", "--limit", "100"},
		{"orchestration", "worker-list", "--limit", "100", "--cursor", "next"},
		{"orchestration", "inbox", "--terminal", "term_fixture"},
		{"terminal", "list"},
		{"terminal", "read", "--terminal", "term_fixture", "--screen"},
	} {
		if err := q(&struct{}{}, args...); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		if os.Getenv("ORCA_AGENT_SESSION_ID") != "chat_fixture" {
			t.Fatal("parent binding changed")
		}
	}
}
