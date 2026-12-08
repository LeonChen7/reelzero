package logger

import "os"

// consoleSyncer writes to a standard stream and makes Sync a no-op.
// fsync on a terminal or pipe fails on some systems (EBADF on macOS,
// EINVAL on Linux), which would make every logger.Sync() return an error
// even though nothing was lost: console output is unbuffered.
type consoleSyncer struct{ f *os.File }

func (c consoleSyncer) Write(p []byte) (int, error) { return c.f.Write(p) }
func (consoleSyncer) Sync() error                   { return nil }
