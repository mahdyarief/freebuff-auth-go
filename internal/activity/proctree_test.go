package activity

import (
	"os"
	"testing"
)

func TestDescendants(t *testing.T) {
	tree := ProcTree{1: {2, 3}, 2: {4}, 4: {5}, 9: {10}}
	got := tree.Descendants(1)
	for _, pid := range []int{1, 2, 3, 4, 5} {
		if !got[pid] {
			t.Fatalf("descendants(1) missing %d: %v", pid, got)
		}
	}
	if got[9] || got[10] {
		t.Fatalf("descendants(1) leaked unrelated subtree: %v", got)
	}
	if d := tree.Descendants(0); len(d) != 0 {
		t.Fatalf("descendants(0) = %v, want empty", d)
	}
	var nilTree ProcTree
	if d := nilTree.Descendants(1); len(d) != 0 {
		t.Fatalf("nil descendants = %v, want empty", d)
	}
	// Cycle tolerance.
	cyclic := ProcTree{1: {2}, 2: {1}}
	if d := cyclic.Descendants(1); len(d) != 2 {
		t.Fatalf("cyclic descendants = %v", d)
	}
}

func TestParseProcStatCommWithSpacesAndParens(t *testing.T) {
	cases := []struct {
		line string
		pid  int
		ppid int
	}{
		{"123 (node) S 1 123 123 0 -1 4194560 100 0", 123, 1},
		{"456 (my (weird) proc) R 123 456 456 0 -1 0 0 0", 456, 123},
		{"789 (a b c) S 42 789 0 0 -1 0", 789, 42},
	}
	for _, tc := range cases {
		pid, ppid, ok := parseProcStat(tc.line)
		if !ok || pid != tc.pid || ppid != tc.ppid {
			t.Fatalf("parseProcStat(%q) = %d,%d,%v want %d,%d,true", tc.line, pid, ppid, ok, tc.pid, tc.ppid)
		}
	}
	for _, bad := range []string{"", "no parens here", "1 (x) S"} {
		if _, _, ok := parseProcStat(bad); ok {
			t.Fatalf("parseProcStat(%q) unexpectedly ok", bad)
		}
	}
}

func TestLoadTreeFindsCurrentPIDUnderParent(t *testing.T) {
	tree, err := LoadTree()
	if err != nil {
		t.Skipf("LoadTree unsupported here: %v", err)
	}
	self := os.Getpid()
	if len(tree) == 0 {
		t.Fatal("empty tree")
	}
	ppid := os.Getppid()
	if !tree.Descendants(ppid)[self] {
		t.Fatalf("current pid %d not a descendant of parent %d", self, ppid)
	}
	// Direct edge parent -> self should normally be present too.
	found := false
	for _, child := range tree[ppid] {
		if child == self {
			found = true
		}
	}
	if !found {
		t.Fatalf("no direct edge %d -> %d in tree", ppid, self)
	}
}

func TestLoadTreeSeam(t *testing.T) {
	orig := loadTree
	loadTree = func() (ProcTree, error) { return ProcTree{1: {2}}, nil }
	defer func() { loadTree = orig }()
	tree, err := LoadTree()
	if err != nil || !tree.Descendants(1)[2] {
		t.Fatalf("seam tree = %v err=%v", tree, err)
	}
}
