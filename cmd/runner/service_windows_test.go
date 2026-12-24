//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"workflowfiesta-runner/internal/localconfig"
)

func TestServiceSetupReportsEveryProblem(t *testing.T) {
	dir := t.TempDir()
	files := serviceFiles{
		configPath:      filepath.Join(dir, "runner.yaml"),
		credentialsPath: filepath.Join(dir, "credentials.env"),
	}

	_, code, err := files.prepare()
	if err == nil || code != exitConfig {
		t.Fatalf("missing files: got code %d, error %v; want code %d", code, err, exitConfig)
	}
	for _, path := range []string{files.configPath, files.credentialsPath} {
		if !strings.Contains(err.Error(), path) {
			t.Errorf("error does not mention %s: %v", path, err)
		}
	}

	if err := os.WriteFile(files.configPath, []byte("confirm: destructive\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code, err = files.prepare(); err == nil || code != exitCredentials {
		t.Fatalf("missing credentials: got code %d, error %v; want code %d", code, err, exitCredentials)
	}

	if err := os.WriteFile(files.credentialsPath, []byte("WORKFLOWFIESTA_TOKEN=test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Whether Git Bash is found depends on the machine running the test.
	if _, _, problems := files.check(); len(problems) > 1 || (len(problems) == 1 && problems[0].exitCode != exitGitBash) {
		t.Fatalf("valid files: unexpected problems %v", problems)
	}
}

func TestAccountCanExecute(t *testing.T) {
	const account = `NT AUTHORITY\LOCAL SERVICE`
	path := filepath.Join(t.TempDir(), "runner.exe")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	icacls := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("icacls", append([]string{path}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("icacls %v: %v\n%s", args, err, out)
		}
	}
	check := func(want bool) {
		t.Helper()
		if got, err := accountCanExecute(path, account); err != nil || got != want {
			t.Fatalf("accountCanExecute = %v, %v; want %v", got, err, want)
		}
	}

	// Administrators only, like an executable moved from a user's Downloads.
	icacls("/inheritance:r", "/grant:r", "*S-1-5-32-544:F")
	check(false)
	// Users: read and execute, as inherited under Program Files.
	icacls("/grant", "*S-1-5-32-545:RX")
	check(true)
}

func TestCheckOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.yaml")
	if err := checkOwner(path); err != nil {
		t.Fatalf("missing file: %v", err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkOwner(path); err != nil {
		t.Fatalf("own file: %v", err)
	}
	if out, err := exec.Command("icacls", path, "/setowner", "*S-1-5-19").CombinedOutput(); err != nil {
		t.Skipf("changing the owner needs elevation: %v\n%s", err, out)
	}
	if err := checkOwner(path); err == nil {
		t.Fatal("expected a warning for a file owned by LOCAL SERVICE")
	}
}

// Must also pass without elevation. The service is not installed here.
func TestGrantInstalledServiceReadWithoutService(t *testing.T) {
	if err := grantInstalledServiceRead(filepath.Join(t.TempDir(), "credentials.env")); err != nil {
		t.Fatal(err)
	}
}

func TestCreateStarterConfig(t *testing.T) {
	const account = `NT AUTHORITY\LOCAL SERVICE`
	dir := filepath.Join(t.TempDir(), "it's here") // Quotes must survive YAML.
	path := filepath.Join(dir, "runner.yaml")

	if created, err := createStarterConfig(path, account); err != nil || !created {
		t.Fatalf("createStarterConfig = %v, %v", created, err)
	}
	cfg, err := localconfig.LoadRequired(path)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "work")
	if cfg.WorkingDir() != work || cfg.Confirm != "destructive" || cfg.AuditLog != filepath.Join(dir, "logs", "audit.log") {
		t.Fatalf("unexpected starter config: %+v", cfg)
	}
	if allowed, err := accountCanExecute(work, account); err != nil || !allowed {
		t.Fatalf("service account has no access to the work folder: %v", err)
	}

	if err := os.WriteFile(path, []byte("confirm: never\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if created, err := createStarterConfig(path, account); err != nil || created {
		t.Fatalf("existing file: createStarterConfig = %v, %v", created, err)
	}
	if cfg, err = localconfig.LoadRequired(path); err != nil || cfg.Confirm != "never" {
		t.Fatalf("existing config was changed: %+v, %v", cfg, err)
	}
}
