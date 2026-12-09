package registry

// Lock takes an exclusive cross-process lock on path (created if missing);
// call Release on the result to drop it.
func Lock(path string) (interface{ Release() }, error) {
	return acquireLock(path)
}
