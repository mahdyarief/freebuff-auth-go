//go:build !linux && !darwin && !windows

package activity

func loadTreeOS() (ProcTree, error) {
	return nil, errUnsupported
}
