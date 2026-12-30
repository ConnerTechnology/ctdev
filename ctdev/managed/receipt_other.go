//go:build !linux

package managed

import (
	"errors"
	"os"
)

func checkOwnership(string, os.FileInfo, os.FileMode) error {
	return errors.New("managed profile receipts require NixOS")
}
