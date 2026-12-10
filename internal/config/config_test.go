package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/text/encoding/unicode"

	"workflowfiesta-runner/internal/config"
)

func TestLoad_Defaults(t *testing.T) {
	os.Unsetenv("WORKFLOWFIESTA_API_URL")
	os.Unsetenv("WORKFLOWFIESTA_TOKEN")
	os.Unsetenv("DOCKER_SOCKET")
	// Redirect HOME so the credentials fallback file cannot be found.
	tmp := t.TempDir()
	orig := os.Getenv("HOME")
	os.Setenv("HOME", tmp)
	defer os.Setenv("HOME", orig)

	cfg := config.Load()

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

	cfg := config.Load()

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

func TestLoadFromCredentialsIsolatesServiceRegistration(t *testing.T) {
	t.Setenv("WORKFLOWFIESTA_TOKEN", "interactive-token")
	t.Setenv("WORKFLOWFIESTA_API_URL", "https://interactive.invalid")
	path := filepath.Join(t.TempDir(), "credentials.env")
	if _, err := config.LoadFromCredentials(path); err == nil {
		t.Fatal("missing credentials accepted")
	}
	if err := os.WriteFile(path, []byte("WORKFLOWFIESTA_RUNNER_NAME=service-only\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadFromCredentials(path); err == nil {
		t.Fatal("inherited interactive token")
	}
	if err := os.WriteFile(path, []byte("export WORKFLOWFIESTA_TOKEN=service=token\r\nWORKFLOWFIESTA_RUNNER_ID=my-id\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFromCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "service=token" || cfg.RunnerID != "my-id" || cfg.APIURL != config.DefaultAPIURL {
		t.Fatal("did not load the service registration in isolation")
	}
}

func TestLoadPowerShellCredentials(t *testing.T) {
	const registration = "WORKFLOWFIESTA_TOKEN=test-token\r\nWORKFLOWFIESTA_RUNNER_NAME=Montréal\r\n"
	for _, tc := range []struct {
		name     string
		encoding unicode.Endianness
	}{{"UTF16LE", unicode.LittleEndian}, {"UTF16BE", unicode.BigEndian}} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := unicode.UTF16(tc.encoding, unicode.UseBOM).NewEncoder().Bytes([]byte(registration))
			if err != nil {
				t.Fatal(err)
			}
			checkRegistration(t, data)
		})
	}
	t.Run("UTF8BOM", func(t *testing.T) { checkRegistration(t, []byte("\ufeff"+registration)) })
}

func checkRegistration(t *testing.T, data []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials.env")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFromCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "test-token" || cfg.Name != "Montréal" {
		t.Fatal("failed to decode token-first registration with Unicode name")
	}
}
