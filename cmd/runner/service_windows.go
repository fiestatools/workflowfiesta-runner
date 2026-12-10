//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"

	"workflowfiesta-runner/internal/config"
	"workflowfiesta-runner/internal/interpreter"
	"workflowfiesta-runner/internal/localconfig"
	"workflowfiesta-runner/internal/localui"
	"workflowfiesta-runner/internal/runner"
)

const serviceName = "WorkflowFiestaRunner"

type serviceFiles struct {
	configPath      string
	credentialsPath string
}

func init() {
	var files serviceFiles
	var account string
	service := &cobra.Command{Use: "service", Short: "Manage the native Windows runner service"}
	base := filepath.Join(os.Getenv("ProgramData"), "WorkflowFiesta")
	service.PersistentFlags().StringVar(&files.configPath, "config", filepath.Join(base, "runner.yaml"), "Local executor configuration file")
	service.PersistentFlags().StringVar(&files.credentialsPath, "credentials", filepath.Join(base, "credentials.env"), "Runner registration credentials file")
	install := &cobra.Command{Use: "install", Short: "Install the local runner as an automatic Windows service", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := installService(files, account); err != nil {
			return err
		}
		cmd.Printf("Installed %s. Configure its Log On account and file permissions before starting it with Start-Service %s.\n", serviceName, serviceName)
		return nil
	}}
	install.Flags().StringVar(&account, "account", `NT SERVICE\`+serviceName, "Virtual or managed service account (for password-based accounts use Services > Log On before starting)")
	service.AddCommand(install,
		&cobra.Command{Use: "uninstall", Short: "Remove the stopped Windows service", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error { return uninstallService() }},
		&cobra.Command{Use: "run", Hidden: true, Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error { return svc.Run(serviceName, files) }},
	)
	rootCmd.AddCommand(service)
}

func installService(files serviceFiles, account string) error {
	if account == "" {
		return errors.New("a service account is required")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	configPath, err := filepath.Abs(files.configPath)
	if err != nil {
		return err
	}
	credentialsPath, err := filepath.Abs(files.credentialsPath)
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to Service Control Manager: %w", err)
	}
	defer m.Disconnect()
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: "WorkflowFiesta Runner", Description: "Runs WorkflowFiesta jobs locally under the service logon account.",
		StartType: mgr.StartAutomatic, ServiceStartName: account,
	}, "service", "run", "--config", configPath, "--credentials", credentialsPath)
	if err != nil {
		return fmt.Errorf("install %s: %w", serviceName, err)
	}
	defer s.Close()
	if err := eventlog.InstallAsEventCreate(serviceName, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil {
		return errors.Join(fmt.Errorf("register event source: %w", err), s.Delete())
	}
	return nil
}

func uninstallService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	state, err := s.Query()
	if err != nil {
		return err
	}
	if state.State != svc.Stopped {
		return fmt.Errorf("stop %s before uninstalling", serviceName)
	}
	if err = s.Delete(); err != nil {
		return err
	}
	return eventlog.Remove(serviceName)
}

func (files serviceFiles) prepare() (*runner.Runner, error) {
	policy, err := localconfig.LoadRequired(files.configPath)
	if err != nil {
		return nil, err
	}
	cfg, err := config.LoadFromCredentials(files.credentialsPath)
	if err != nil {
		return nil, err
	}
	if _, found := interpreter.ResolveBash(); !found {
		return nil, errors.New("Git Bash is required for Windows local jobs. Install Git for Windows for all users")
	}
	cfg.Version = version
	cfg.ExecutorType = "local"
	cfg.LocalConfigPath = files.configPath
	cfg.LocalConfig = policy
	policy.Headless = true
	policy.Unattended = true
	if policy.Confirm != "never" {
		log.Warnf("Service confirmation policy is %q. Jobs requiring interactive approval will be denied.", policy.Confirm)
	}
	localui.Headless = true
	return runner.New(cfg), nil
}

// Only service processes install this hook. Open the event source for each
// warning so background workers can finish logging during SCM shutdown.
type serviceWarnings struct{}

func (serviceWarnings) Levels() []log.Level {
	return []log.Level{log.WarnLevel, log.ErrorLevel, log.FatalLevel, log.PanicLevel}
}

func (serviceWarnings) Fire(entry *log.Entry) error {
	events, err := eventlog.Open(serviceName)
	if err != nil {
		return err
	}
	defer events.Close()
	// Preserve structured error and job fields without terminal formatting.
	text, err := (&log.TextFormatter{DisableColors: true, DisableTimestamp: true}).Format(entry)
	if err != nil {
		return err
	}
	if entry.Level == log.WarnLevel {
		return events.Warning(1, string(text))
	}
	return events.Error(1, string(text))
}

func (files serviceFiles) Execute(_ []string, controls <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending, WaitHint: 10000}
	events, err := eventlog.Open(serviceName)
	if err != nil {
		return true, 1
	}
	defer events.Close()
	log.AddHook(serviceWarnings{})
	r, err := files.prepare()
	if err != nil {
		_ = events.Error(1, err.Error())
		return true, 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.WithOnRegistrationRevoked(func(_ string) {
		_ = events.Error(1, "Runner registration revoked. Update the service credentials and restart the service.")
		cancel()
	})
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	state := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- state
	var checkpoint <-chan time.Time

	for {
		select {
		case change := <-controls:
			switch change.Cmd {
			case svc.Interrogate:
				status <- state
			case svc.Stop, svc.Shutdown:
				if state.State == svc.StopPending {
					continue
				}
				state = svc.Status{State: svc.StopPending, WaitHint: 10000, CheckPoint: 1}
				status <- state
				cancel()
				ticker := time.NewTicker(3 * time.Second)
				defer ticker.Stop()
				checkpoint = ticker.C
			}
		case <-checkpoint:
			state.CheckPoint++
			status <- state
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				_ = events.Error(1, err.Error())
				return true, 3
			}
			return false, 0
		}
	}
}
