//go:build !linux && !darwin

package headerarchive

import "os"

func inventoryDiskBytes(_ *os.Root) (total, available *uint64) {
	return nil, nil
}
