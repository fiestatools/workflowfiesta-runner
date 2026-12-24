//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func dacl(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

func TestPrivateFileAndFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "parent", "private")
	// Not CreatePrivateDir: the temporary folder is usually inside the profile.
	for range 2 { // An existing folder is not an error.
		if err := createProtectedDir(dir); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "credentials.env")
	file, err := CreatePrivateFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	// Whoever created the file must be able to read it, elevated or not.
	if _, err := os.ReadFile(path); err != nil {
		t.Fatal(err)
	}

	entries := 2
	if !windows.GetCurrentProcessToken().IsElevated() {
		entries = 3 // The owner.
	}
	for _, p := range []string{filepath.Dir(dir), dir, path} {
		got := dacl(t, p)
		if !strings.HasPrefix(got, "D:P") || strings.Count(got, "(A;") != entries || !strings.Contains(got, ";;;SY)") || !strings.Contains(got, ";;;BA)") {
			t.Errorf("%s has unexpected permissions: %s", p, got)
		}
	}
}
