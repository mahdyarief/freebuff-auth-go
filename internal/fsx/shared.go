package fsx

import "io"

// ReadShared reads a whole file while letting other processes move it aside
// or delete it. On Windows a plain os.ReadFile opens without
// FILE_SHARE_DELETE, so while freebuff-auth reads a chat, Freebuff cannot
// quarantine it (renameSync of the file itself) or delete it from /history:
// both fail with EBUSY. Read every file a running Freebuff may touch with
// this.
//
// Windows still refuses to *replace* a file by rename while any handle is
// open, whatever the share mode (measured with Bun: EPERM either way). Keep
// reads short; Freebuff logs such a failed checkpoint and the next save
// rewrites the whole transcript.
func ReadShared(path string) ([]byte, error) {
	f, err := openShared(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}
