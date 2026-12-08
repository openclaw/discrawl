//go:build darwin || linux

package store

import (
	"os"
	"syscall"
)

func sameNativeFile(info os.FileInfo, dev, inode uint64) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint64(stat.Dev) == dev && uint64(stat.Ino) == inode
}
