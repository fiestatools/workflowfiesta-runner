//go:build !windows

package platform

import "os"

// CreatePrivateFile creates a new file that only its owner can access.
// It fails if the file already exists.
func CreatePrivateFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
}

// CreatePrivateDir creates path and any missing parents for its owner only.
func CreatePrivateDir(path string) error {
	return os.MkdirAll(path, 0o700)
}
