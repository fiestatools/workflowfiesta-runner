package runner

import (
	"os"
	"path/filepath"
	"testing"

	"workflowfiesta-runner/internal/api"
	"workflowfiesta-runner/internal/config"
	"workflowfiesta-runner/internal/localconfig"
)

func TestHeartbeatOrgID_UnattendedKeepsPolicyFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	for _, unattended := range []bool{true, false} {
		path := filepath.Join(t.TempDir(), "runner.yaml")
		r := &Runner{
			client: api.New("http://localhost:0", "test-token", "test-version"),
			cfg:    &config.Config{LocalConfigPath: path, LocalConfig: &localconfig.LocalConfig{Unattended: unattended}},
		}
		r.applyHeartbeatOrgID("org-1")
		if _, err := os.Stat(path); (err == nil) == unattended {
			t.Errorf("unattended=%v: policy file written=%v", unattended, err == nil)
		}
	}
}
