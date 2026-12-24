package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"workflowfiesta-runner/internal/config"
)

func TestRegisterSavesCredentials(t *testing.T) {
	requests, status := 0, http.StatusCreated
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"uid":"id-1","token":"tok-1","name":"my runner"}`))
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "new", "credentials.env")
	register := func() error {
		rootCmd.SetArgs([]string{"register", "--code", "RNR-test", "--api-url", server.URL, "--credentials", path})
		return rootCmd.Execute()
	}

	// A rejected code must not leave a file that blocks the next attempt.
	status = http.StatusBadRequest
	if err := register(); err == nil {
		t.Fatal("expected a rejected registration to fail")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("credentials file left behind: %v", err)
	}

	status = http.StatusCreated
	if err := register(); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFromCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "tok-1" || cfg.RunnerID != "id-1" || cfg.Name != "my runner" || cfg.APIURL != server.URL {
		t.Fatalf("unexpected credentials: %+v", cfg)
	}

	// An existing file must be kept, and the one-time code must not be used.
	before := requests
	if err := register(); err == nil {
		t.Fatal("expected an existing credentials file to be refused")
	}
	if requests != before {
		t.Fatal("registration code was used although the file already exists")
	}
	if cfg, err := config.LoadFromCredentials(path); err != nil || cfg.Token != "tok-1" {
		t.Fatalf("existing credentials changed: %v", err)
	}
}
