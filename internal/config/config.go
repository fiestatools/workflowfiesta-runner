package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"workflowfiesta-runner/internal/localconfig"
)

// DefaultAPIURL is the production WorkflowFiesta SaaS endpoint. Self-hosted
// instances should set WORKFLOWFIESTA_API_URL or pass --api-url explicitly.
const DefaultAPIURL = "https://api.workflowfiesta.com"

type Config struct {
	APIURL              string
	Token               string
	RunnerID            string
	Name                string
	DockerSocket        string
	Labels              []string
	ExecutorType        string                   // "docker", "kubernetes", or "local"
	KubeNamespace       string                   // KUBERNETES_NAMESPACE
	KubeImagePullSecret string                   // KUBERNETES_IMAGE_PULL_SECRET
	LocalConfigPath     string                   // path to runner.yaml (local executor only)
	LocalConfig         *localconfig.LocalConfig // loaded local config (set by run-local)
	MaxConcurrentJobs   int                      // max simultaneous jobs (0 → default 4)
	Version             string                   // binary version (set from ldflags by main)
}

// CredentialsFilePath returns the path to the auto-saved credentials file.
func CredentialsFilePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".workflowfiesta", "credentials.env")
}

func CredentialsPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "credentials.env")
}

func WriteCredentialsFile(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	content := fmt.Sprintf(
		"export WORKFLOWFIESTA_API_URL=%s\nexport WORKFLOWFIESTA_TOKEN=%s\nexport WORKFLOWFIESTA_RUNNER_ID=%s\nexport WORKFLOWFIESTA_RUNNER_NAME=%s\n",
		cfg.APIURL,
		cfg.Token,
		cfg.RunnerID,
		cfg.Name,
	)
	return os.WriteFile(path, []byte(content), 0o600)
}

// applyCredentialsFile reads a credentials.env file (written by `register --config`
// or the GUI registration wizard) and fills in any fields not already set via env vars.
func applyCredentialsFile(cfg *Config, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "export ")
		kv := strings.SplitN(line, "=", 2)
		if len(kv) != 2 || kv[1] == "" {
			continue
		}
		switch kv[0] {
		case "WORKFLOWFIESTA_API_URL":
			cfg.APIURL = kv[1]
		case "WORKFLOWFIESTA_TOKEN":
			cfg.Token = kv[1]
		case "WORKFLOWFIESTA_RUNNER_ID":
			cfg.RunnerID = kv[1]
		case "WORKFLOWFIESTA_RUNNER_NAME":
			cfg.Name = kv[1]
		}
	}
}

func Load(credentialsPath string) *Config {
	labels := []string{}
	if raw := os.Getenv("WORKFLOWFIESTA_LABELS"); raw != "" {
		for _, l := range strings.Split(raw, ",") {
			l = strings.TrimSpace(l)
			if l != "" {
				labels = append(labels, l)
			}
		}
	}

	dockerSocket := os.Getenv("DOCKER_SOCKET")
	if dockerSocket == "" {
		dockerSocket = "/var/run/docker.sock"
	}

	// Determine executor type: explicit override, k8s auto-detect, Windows default, or docker.
	executorType := os.Getenv("CONTAINER_RUNTIME")
	if executorType == "" {
		switch {
		case os.Getenv("KUBERNETES_SERVICE_HOST") != "":
			executorType = "kubernetes"
		case runtime.GOOS == "windows":
			executorType = "local"
		default:
			executorType = "docker"
		}
	}

	localConfigPath := os.Getenv("LOCAL_CONFIG_PATH")
	if localConfigPath == "" {
		localConfigPath = localconfig.DefaultPath()
	}

	maxConcurrentJobs := 4
	if raw := os.Getenv("WORKFLOWFIESTA_MAX_CONCURRENT_JOBS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			maxConcurrentJobs = n
		}
	}

	cfg := &Config{
		APIURL:              getEnv("WORKFLOWFIESTA_API_URL", DefaultAPIURL),
		Token:               os.Getenv("WORKFLOWFIESTA_TOKEN"),
		RunnerID:            os.Getenv("WORKFLOWFIESTA_RUNNER_ID"),
		Name:                getEnv("WORKFLOWFIESTA_RUNNER_NAME", "unnamed-runner"),
		DockerSocket:        dockerSocket,
		Labels:              labels,
		ExecutorType:        executorType,
		KubeNamespace:       getEnv("KUBERNETES_NAMESPACE", "default"),
		KubeImagePullSecret: os.Getenv("KUBERNETES_IMAGE_PULL_SECRET"),
		LocalConfigPath:     localConfigPath,
		MaxConcurrentJobs:   maxConcurrentJobs,
	}

	// Fall back to the saved credentials file if no token was found in env vars.
	if cfg.Token == "" {
		applyCredentialsFile(cfg, credentialsPath)
	}

	return cfg
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}
