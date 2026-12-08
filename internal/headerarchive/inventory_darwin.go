package headerarchive

import (
	"os"
	"syscall"
)

func inventoryDiskBytes(root *os.Root) (total, available *uint64) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, nil
	}
	defer dir.Close()

	var stats syscall.Statfs_t
	if err := syscall.Fstatfs(int(dir.Fd()), &stats); err != nil || stats.Bsize == 0 {
		return nil, nil
	}
	size := uint64(stats.Blocks) * uint64(stats.Bsize)
	free := uint64(stats.Bavail) * uint64(stats.Bsize)
	return &size, &free
}
