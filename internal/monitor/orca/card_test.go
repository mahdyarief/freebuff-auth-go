package orca

import (
	"strings"
	"testing"
)

func TestSingleConfirmedCard(t *testing.T) {
	prefix := "You are working inside Orca, a multi-age"
	brief := prefix + strings.Repeat("a", 4017-len(prefix))
	card := "Enter a coding task or / for commands ╰────╯ ┌────┐X " + prefix + "… 📄 4,017 chars └────┘"
	if !previewMatches(card, brief) {
		t.Fatal("expected match")
	}
	for _, v := range []string{"x " + card, card + card, card + " text", strings.Replace(card, "4,017", "4,018", 1), strings.Replace(card, "Orca", "Orcb", 1)} {
		if previewMatches(v, brief) {
			t.Fatal("unsafe preview accepted")
		}
	}
}

func TestHelperCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		"node\x00/home/test/web-access/1/server.js\x00":                              true,
		"node\x00task.js\x00/home/test/web-access/1/server.js\x00":                   false,
		"node\x00/home/test/server.js":                                               false,
		"uv\x00run\x00--no-project\x00--python\x003.12\x00/tmp/mcp_servers/stdio.py": true,
		"sh\x00/tmp/mcp_servers/stdio.py":                                            false,
		"node\x00/home/test/web-access/../server.js":                                 false,
	} {
		if serviceKey(cmd) != want {
			t.Errorf("unexpected classification for %q", cmd)
		}
	}
}
