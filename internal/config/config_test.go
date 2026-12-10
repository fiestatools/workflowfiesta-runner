package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"workflowfiesta-runner/internal/config"
)

func TestLoad_Defaults(t *testing.T) {
	os.Unsetenv("WORKFLOWFIESTA_API_URL")
	os.Unsetenv("WORKFLOWFIESTA_TOKEN")
	os.Unsetenv("DOCKER_SOCKET")

	cfg := config.Load(filepath.Join(t.TempDir(), "credentials.env"))

	if cfg.APIURL != config.DefaultAPIURL {
		t.Errorf("expected default API URL %q, got %s", config.DefaultAPIURL, cfg.APIURL)
	}
	if cfg.DockerSocket != "/var/run/docker.sock" {
		t.Errorf("expected default docker socket, got %s", cfg.DockerSocket)
	}
	if cfg.Token != "" {
		t.Errorf("expected empty token, got %s", cfg.Token)
	}
}

func TestLoad_EnvVars(t *testing.T) {
	os.Setenv("WORKFLOWFIESTA_API_URL", "http://my-api:3001")
	os.Setenv("WORKFLOWFIESTA_TOKEN", "my-token")
	os.Setenv("WORKFLOWFIESTA_LABELS", "linux,x86_64,gpu")
	defer func() {
		os.Unsetenv("WORKFLOWFIESTA_API_URL")
		os.Unsetenv("WORKFLOWFIESTA_TOKEN")
		os.Unsetenv("WORKFLOWFIESTA_LABELS")
	}()

	cfg := config.Load(filepath.Join(t.TempDir(), "credentials.env"))

	if cfg.APIURL != "http://my-api:3001" {
		t.Errorf("expected custom API URL, got %s", cfg.APIURL)
	}
	if cfg.Token != "my-token" {
		t.Errorf("expected token, got %s", cfg.Token)
	}
	if len(cfg.Labels) != 3 {
		t.Errorf("expected 3 labels, got %d", len(cfg.Labels))
	}
}

func TestCredentialsFile_RoundTrip(t *testing.T) {
	t.Setenv("WORKFLOWFIESTA_API_URL", "")
	t.Setenv("WORKFLOWFIESTA_TOKEN", "")
	t.Setenv("WORKFLOWFIESTA_RUNNER_ID", "")
	t.Setenv("WORKFLOWFIESTA_RUNNER_NAME", "")

	credentialsPath := config.CredentialsPath(filepath.Join(t.TempDir(), "service", "runner.yaml"))
	written := &config.Config{
		APIURL:   "http://localhost:3001",
		Token:    "tok_abc",
		RunnerID: "id-001",
		Name:     "my-runner",
	}

	if err := config.WriteCredentialsFile(credentialsPath, written); err != nil {
		t.Fatalf("WriteCredentialsFile: %v", err)
	}

	loaded := config.Load(credentialsPath)

	if loaded.APIURL != written.APIURL || loaded.Token != written.Token || loaded.RunnerID != written.RunnerID || loaded.Name != written.Name {
		t.Errorf("loaded credentials %+v, want %+v", loaded, written)
	}

	data, err := os.ReadFile(credentialsPath)
	if err != nil {
		t.Fatalf("read credentials file: %v", err)
	}

	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if !strings.HasPrefix(line, "export ") {
			t.Errorf("every line should start with 'export ' so the file can be sourced, got %q", line)
		}
	}
}

func TestWriteCredentialsFile_FileMode(t *testing.T) {
	credentialsPath := filepath.Join(t.TempDir(), "credentials.env")

	if err := config.WriteCredentialsFile(credentialsPath, &config.Config{Token: "tok"}); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(credentialsPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("credentials file mode = %o, want 0600", info.Mode().Perm())
	}
}
