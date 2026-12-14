//go:build darwin

package activity

import "golang.org/x/sys/unix"

func loadTreeOS() (ProcTree, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	tree := ProcTree{}
	for _, p := range procs {
		tree = addChild(tree, int(p.Eproc.Ppid), int(p.Proc.P_pid))
	}
	return tree, nil
}
