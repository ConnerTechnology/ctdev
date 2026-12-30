package managed

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// The host creates the receipt directory and files through the VM's root
// management channel. A writable path cannot serve as proof of activation.
func checkOwnership(path string, info os.FileInfo, mode fs.FileMode) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || info.Mode() != mode {
		return fmt.Errorf("unexpected ownership or mode for %s", path)
	}
	return nil
}
