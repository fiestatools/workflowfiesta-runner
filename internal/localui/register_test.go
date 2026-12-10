//go:build !nolocalui

package localui_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"workflowfiesta-runner/internal/localui"
)

// ── callRegisterAPI ───────────────────────────────────────────────────────────

func TestCallRegisterAPI_Success(t *testing.T) {
	localui.Version = "v1.2.3"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/runner/register" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("registration must not send Authorization, got %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("x-wf-client") != "runner" {
			t.Errorf("x-wf-client = %q", r.Header.Get("x-wf-client"))
		}
		if r.Header.Get("x-wf-client-version") != "v1.2.3" {
			t.Errorf("x-wf-client-version = %q", r.Header.Get("x-wf-client-version"))
		}
		if r.Header.Get("x-trace-id") == "" {
			t.Error("expected x-trace-id")
		}
		// Verify the request body shape.
		body, _ := io.ReadAll(r.Body)
		var req map[string]string
		_ = json.Unmarshal(body, &req)
		if req["code"] == "" {
			t.Errorf("request body missing 'code' field: %s", body)
		}
		if _, ok := req["documentsPath"]; !ok {
			t.Errorf("request body missing 'documentsPath' field: %s", body)
		}
		if _, ok := req["shell"]; !ok {
			t.Errorf("request body missing 'shell' field: %s", body)
		}
		if _, ok := req["name"]; ok {
			t.Errorf("request body should not include 'name' (server holds the name): %s", body)
		}

		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"uid":            "runner-abc-123",
			"token":          "tok_super_secret",
			"orgUid":         "org-xyz-789",
			"name":           "my-laptop",
			"environmentUid": "env-456",
		})
	}))
	defer srv.Close()

	result, err := localui.RegisterAPI(srv.URL, "RNR-fakecode")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.RunnerUID != "runner-abc-123" {
		t.Errorf("RunnerUID = %q, want %q", result.RunnerUID, "runner-abc-123")
	}
	if result.Token != "tok_super_secret" {
		t.Errorf("Token = %q, want %q", result.Token, "tok_super_secret")
	}
	if result.RunnerName != "my-laptop" {
		t.Errorf("RunnerName = %q, want %q", result.RunnerName, "my-laptop")
	}
	if result.OrgUID != "org-xyz-789" {
		t.Errorf("OrgUID = %q, want %q", result.OrgUID, "org-xyz-789")
	}
	if result.EnvironmentUID != "env-456" {
		t.Errorf("EnvironmentUID = %q, want %q", result.EnvironmentUID, "env-456")
	}
	if result.APIURL != srv.URL {
		t.Errorf("APIURL = %q, want %q", result.APIURL, srv.URL)
	}
}

func TestCallRegisterAPI_FriendlyErrorFromServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid or expired registration code"})
	}))
	defer srv.Close()

	_, err := localui.RegisterAPI(srv.URL, "RNR-bad")
	if err == nil {
		t.Fatal("expected error for 400 response")
	}
	if !strings.Contains(err.Error(), "expired") && !strings.Contains(err.Error(), "Invalid") {
		t.Errorf("error should surface server message, got: %v", err)
	}
}

func TestCallRegisterAPI_InvalidJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()

	_, err := localui.RegisterAPI(srv.URL, "RNR-x")
	if err == nil {
		t.Fatal("expected error for invalid JSON response")
	}
}

func TestCallRegisterAPI_ConnectionRefused(t *testing.T) {
	_, err := localui.RegisterAPI("http://localhost:19999", "RNR-x")
	if err == nil {
		t.Fatal("expected error for unreachable server")
	}
	if !strings.Contains(err.Error(), "connection") {
		t.Errorf("error should mention connection failure, got: %v", err)
	}
}

func TestCallRegisterAPI_TrailingSlashStripped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify the path is exactly /api/runner/register (no double slash).
		if r.URL.Path != "/api/runner/register" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"uid": "x", "token": "y"})
	}))
	defer srv.Close()

	// API URL with trailing slash — should still work.
	_, err := localui.RegisterAPI(srv.URL+"/", "RNR-x")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFrontendURLFrom(t *testing.T) {
	tests := []struct {
		name   string
		apiURL string
		want   string
	}{
		{"prod api domain", "https://api.workflowfiesta.com", "https://app.workflowfiesta.com"},
		{"staging api domain", "https://staging.api.workflowfiesta.com", "https://staging.app.workflowfiesta.com"},
		{"prod app domain unchanged", "https://app.workflowfiesta.com", "https://app.workflowfiesta.com"},
		{"staging app domain falls back to prod", "https://staging.app.workflowfiesta.com", "https://app.workflowfiesta.com"},
		{"self-hosted falls back to prod", "https://my-instance.example.com", "https://app.workflowfiesta.com"},
		{"localhost backend to frontend", "http://localhost:5000", "http://localhost:3000"},
		{"127.0.0.1 backend to frontend", "http://127.0.0.1:5000", "http://localhost:3000"},
		{"localhost other port falls back to prod", "http://localhost:8080", "https://app.workflowfiesta.com"},
		{"trailing slash stripped", "https://api.workflowfiesta.com/", "https://app.workflowfiesta.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := localui.FrontendURLFrom(tt.apiURL)
			if got != tt.want {
				t.Errorf("FrontendURLFrom(%q) = %q, want %q", tt.apiURL, got, tt.want)
			}
		})
	}
}
