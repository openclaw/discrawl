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

func nativeFileUsage(path string) (int64, int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	var fs syscall.Statfs_t
	if err = syscall.Statfs(path, &fs); err != nil {
		return 0, 0, err
	}
	return int64(info.Sys().(*syscall.Stat_t).Blocks) * 512, int64(fs.Bavail) * int64(fs.Bsize), nil
}
