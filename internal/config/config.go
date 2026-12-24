package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"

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
	KubeDefaultImage    string                   // KUBERNETES_DEFAULT_IMAGE, used when a job has no dockerImage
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

// readCredentials reads the credentials.env format emitted by registration.
func readCredentials(cfg *Config, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Windows PowerShell can write UTF-8 or UTF-16 with a byte-order mark.
	contents, _, err := transform.String(unicode.BOMOverride(transform.Nop), string(data))
	if err != nil {
		return fmt.Errorf("decode credentials %s: %w", path, err)
	}
	for _, line := range strings.Split(contents, "\n") {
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
	return nil
}

func Load() *Config {
	cfg := loadEnvironment()
	if cfg.Token == "" {
		_ = readCredentials(cfg, CredentialsFilePath())
	}
	return cfg
}

// LoadFromCredentials uses only the specified registration for the service.
func LoadFromCredentials(path string) (*Config, error) {
	cfg := loadEnvironment()
	cfg.Token, cfg.RunnerID, cfg.Name, cfg.APIURL = "", "", "unnamed-runner", DefaultAPIURL
	if err := readCredentials(cfg, path); err != nil {
		return nil, err
	}
	if cfg.Token == "" {
		return nil, fmt.Errorf("missing WORKFLOWFIESTA_TOKEN in %s", path)
	}
	return cfg, nil
}

func loadEnvironment() *Config {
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

	return &Config{
		APIURL:              getEnv("WORKFLOWFIESTA_API_URL", DefaultAPIURL),
		Token:               os.Getenv("WORKFLOWFIESTA_TOKEN"),
		RunnerID:            os.Getenv("WORKFLOWFIESTA_RUNNER_ID"),
		Name:                getEnv("WORKFLOWFIESTA_RUNNER_NAME", "unnamed-runner"),
		DockerSocket:        dockerSocket,
		Labels:              labels,
		ExecutorType:        executorType,
		KubeNamespace:       getEnv("KUBERNETES_NAMESPACE", "default"),
		KubeImagePullSecret: os.Getenv("KUBERNETES_IMAGE_PULL_SECRET"),
		KubeDefaultImage:    os.Getenv("KUBERNETES_DEFAULT_IMAGE"),
		LocalConfigPath:     localConfigPath,
		MaxConcurrentJobs:   maxConcurrentJobs,
	}
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}
