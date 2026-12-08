//go:build !darwin && !linux

package store

import "os"

// The current native projection contract binds a POSIX archive device and inode.
func sameNativeFile(_ os.FileInfo, _, _ uint64) bool { return false }
