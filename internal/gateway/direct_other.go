//go:build !linux

package gateway

func directSelfUID() int {
	return 0
}

// scanDirectProcs fails closed on platforms without a process scanner.
func scanDirectProcs() (directSnapshot, error) {
	return directSnapshot{}, errDirectUnsupported
}
