//go:build linux

package activity

import (
	"os"
	"path/filepath"
	"strconv"
)

func loadTreeOS() (ProcTree, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	tree := ProcTree{}
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue // process exited between listing and reading
		}
		pid, ppid, ok := parseProcStat(string(data))
		if !ok {
			continue
		}
		tree = addChild(tree, ppid, pid)
	}
	return tree, nil
}
