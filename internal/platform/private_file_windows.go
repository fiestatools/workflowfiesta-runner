//go:build windows

package platform

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// privateAttributes gives full access to SYSTEM and Administrators only, with no
// inherited entries. aceFlags is "OICI" for folders, so their contents inherit it.
func privateAttributes(aceFlags string) (*windows.SecurityAttributes, error) {
	sddl := "D:P(A;" + aceFlags + ";FA;;;SY)(A;" + aceFlags + ";FA;;;BA)"
	if !windows.GetCurrentProcessToken().IsElevated() {
		// Without elevation the Administrators entry does not apply, and owning a
		// file does not include reading it, so give the owner access explicitly.
		sddl += "(A;" + aceFlags + ";FA;;;OW)"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return sa, nil
}

// CreatePrivateFile creates a new file that only administrators and SYSTEM can
// access, plus its owner when created without elevation. It fails if the file
// already exists. Go's file mode does not restrict access on Windows, so the
// access list is set as the file is created.
func CreatePrivateFile(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	sa, err := privateAttributes("")
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

// CreatePrivateDir creates path and any missing parents with the same access as
// CreatePrivateFile. Folders that already exist are not changed. Folders inside
// the user's profile keep its permissions, which are already private.
func CreatePrivateDir(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(strings.ToLower(path), strings.ToLower(filepath.Clean(home))+`\`) {
		return os.MkdirAll(path, 0o700)
	}
	return createProtectedDir(path)
}

func createProtectedDir(path string) error {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return nil
	}
	if parent := filepath.Dir(path); parent != path {
		if err := createProtectedDir(parent); err != nil {
			return err
		}
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	sa, err := privateAttributes("OICI")
	if err != nil {
		return err
	}
	err = windows.CreateDirectory(name, sa)
	if errors.Is(err, os.ErrExist) {
		// Another process may have just created it, but a file here is an error.
		if info, statErr := os.Stat(path); statErr == nil && info.IsDir() {
			return nil
		}
	}
	if err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	return nil
}
