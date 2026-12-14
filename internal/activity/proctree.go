package activity

import (
	"errors"
	"strconv"
	"strings"
)

// errUnsupported is returned by LoadTree on operating systems with no
// process-tree implementation. Callers fall back to the peers heuristic.
var errUnsupported = errors.New("activity: process tree unsupported on this OS")

// ProcTree maps a parent pid to its direct children.
type ProcTree map[int][]int

// LoadTree reads the current process tree from the OS.
func LoadTree() (ProcTree, error) {
	return loadTree()
}

// Descendants returns root and every pid below it in the tree. The root
// itself is included so a caller can test membership directly; cycles are
// tolerated. A nil tree or a zero root yields an empty set.
func (t ProcTree) Descendants(root int) map[int]bool {
	out := map[int]bool{}
	if t == nil || root == 0 {
		return out
	}
	stack := []int{root}
	for len(stack) > 0 {
		pid := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if out[pid] {
			continue
		}
		out[pid] = true
		stack = append(stack, t[pid]...)
	}
	return out
}

// addChild records pid under ppid in tree, creating the map if needed.
func addChild(tree ProcTree, ppid, pid int) ProcTree {
	if tree == nil {
		tree = ProcTree{}
	}
	if pid == 0 {
		return tree
	}
	tree[ppid] = append(tree[ppid], pid)
	return tree
}

// loadTree is a seam for tests; the OS files provide loadTreeOS.
var loadTree = loadTreeOS

// parseProcStat parses one Linux /proc/<pid>/stat line. The comm field in
// parentheses may contain spaces and parentheses, so parsing resumes after
// the last ')': the next fields are state, then ppid.
func parseProcStat(data string) (pid, ppid int, ok bool) {
	closeIdx := strings.LastIndexByte(data, ')')
	if closeIdx < 0 || closeIdx+1 >= len(data) {
		return 0, 0, false
	}
	rest := strings.Fields(data[:closeIdx])
	if len(rest) == 0 {
		return 0, 0, false
	}
	pidVal, err := strconv.Atoi(strings.TrimSpace(rest[0]))
	if err != nil {
		return 0, 0, false
	}
	after := strings.Fields(data[closeIdx+1:])
	if len(after) < 2 {
		return 0, 0, false
	}
	ppidVal, err := strconv.Atoi(after[1])
	if err != nil {
		return 0, 0, false
	}
	return pidVal, ppidVal, true
}
