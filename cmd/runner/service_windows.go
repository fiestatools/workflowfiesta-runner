//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"golang.org/x/sys/windows"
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

// Service-specific exit codes. Windows describes these using the Win32 error
// with the same number, so stay above the system range (0-15999) to avoid
// misleading text such as "The system cannot find the file specified".
// Documented in README.md.
const (
	exitEventLog    uint32 = 20001
	exitConfig      uint32 = 20002
	exitCredentials uint32 = 20003
	exitGitBash     uint32 = 20004
	exitRuntime     uint32 = 20005
)

const eventLogCommand = `Get-WinEvent -FilterHashtable @{LogName='Application'; ProviderName='` + serviceName + `'} -MaxEvents 5 | Format-List TimeCreated,Message`

// setupProblem is a missing or invalid service prerequisite.
type setupProblem struct {
	exitCode uint32
	err      error
}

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
		warnings, err := installService(files, account)
		if err != nil {
			return err
		}
		cmd.Printf("Installed %s.\n", serviceName)
		if len(warnings) > 0 {
			cmd.Println("\nThe service may not start until you fix the following:")
			for _, warning := range warnings {
				cmd.Printf("  - %v\n", warning)
			}
		}
		cmd.Println("\nThese checks ran as the current user. Make sure the service's Log On account can also read these files.")
		cmd.Printf("Start the service with:\n  Start-Service %s\nIf it does not start, see the reason with:\n  %s\n", serviceName, eventLogCommand)
		return nil
	}}
	install.Flags().StringVar(&account, "account", `NT SERVICE\`+serviceName, "Virtual or managed service account (for password-based accounts use Services > Log On before starting)")
	service.AddCommand(install,
		&cobra.Command{Use: "uninstall", Short: "Remove the stopped Windows service", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error { return uninstallService() }},
		&cobra.Command{Use: "run", Hidden: true, Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error { return svc.Run(serviceName, files) }},
	)
	rootCmd.AddCommand(service)
}

func installService(files serviceFiles, account string) ([]error, error) {
	if account == "" {
		return nil, errors.New("a service account is required")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	configPath, err := filepath.Abs(files.configPath)
	if err != nil {
		return nil, err
	}
	credentialsPath, err := filepath.Abs(files.credentialsPath)
	if err != nil {
		return nil, err
	}
	m, err := mgr.Connect()
	if err != nil {
		return nil, fmt.Errorf("connect to Service Control Manager: %w", err)
	}
	defer m.Disconnect()
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: "WorkflowFiesta Runner", Description: "Runs WorkflowFiesta jobs locally under the service logon account.",
		StartType: mgr.StartAutomatic, ServiceStartName: account,
	}, "service", "run", "--config", configPath, "--credentials", credentialsPath)
	if err != nil {
		return nil, fmt.Errorf("install %s: %w", serviceName, err)
	}
	defer s.Close()
	if err := eventlog.InstallAsEventCreate(serviceName, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil {
		return nil, errors.Join(fmt.Errorf("register event source: %w", err), s.Delete())
	}

	var warnings []error
	_, _, problems := serviceFiles{configPath: configPath, credentialsPath: credentialsPath}.check()
	for _, problem := range problems {
		warnings = append(warnings, problem.err)
	}
	// Virtual accounts resolve only once the service exists.
	if allowed, err := accountCanExecute(exe, account); err != nil {
		log.Debugf("check executable permissions: %v", err)
	} else if !allowed {
		warnings = append(warnings, fmt.Errorf(`%s may not have permission to run %s. Files moved from a user folder keep their private permissions. To fix: icacls "%s" /reset`, account, exe, exe))
	}
	return warnings, nil
}

// accountCanExecute reports whether path's access list lets account, or a group
// every service belongs to, run it.
// ponytail: ignores deny entries and other group memberships, so callers should
// only warn. Use AuthzAccessCheck if exact effective access is ever needed.
func accountCanExecute(path, account string) (bool, error) {
	sid, _, _, err := windows.LookupSID("", account)
	if err != nil {
		return false, fmt.Errorf("look up %s: %w", account, err)
	}
	sids := []*windows.SID{sid}
	for _, known := range []windows.WELL_KNOWN_SID_TYPE{windows.WinWorldSid, windows.WinAuthenticatedUserSid, windows.WinBuiltinUsersSid, windows.WinServiceSid} {
		group, err := windows.CreateWellKnownSid(known)
		if err != nil {
			return false, err
		}
		sids = append(sids, group)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return false, err
	}
	if dacl == nil {
		return true, nil // No access list means unrestricted.
	}
	const execute = windows.FILE_EXECUTE | windows.GENERIC_EXECUTE | windows.GENERIC_ALL
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return false, err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 || ace.Mask&execute == 0 {
			continue
		}
		aceSID := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		for _, sid := range sids {
			if aceSID.Equals(sid) {
				return true, nil
			}
		}
	}
	return false, nil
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

// check loads the service prerequisites and reports every problem, not only the first.
func (files serviceFiles) check() (*localconfig.LocalConfig, *config.Config, []setupProblem) {
	var problems []setupProblem
	policy, err := localconfig.LoadRequired(files.configPath)
	if err != nil {
		problems = append(problems, setupProblem{exitConfig, err})
	}
	cfg, err := config.LoadFromCredentials(files.credentialsPath)
	if err != nil {
		problems = append(problems, setupProblem{exitCredentials, fmt.Errorf("read credentials: %w", err)})
	}
	if _, found := interpreter.ResolveBash(); !found {
		problems = append(problems, setupProblem{exitGitBash, errors.New("Git Bash is required for Windows local jobs. Install Git for Windows for all users")})
	}
	return policy, cfg, problems
}

// prepare returns the exit code of the first problem and an error listing all of them.
func (files serviceFiles) prepare() (*runner.Runner, uint32, error) {
	policy, cfg, problems := files.check()
	if len(problems) > 0 {
		var errs []error
		for _, problem := range problems {
			errs = append(errs, problem.err)
		}
		return nil, problems[0].exitCode, errors.Join(errs...)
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
	return runner.New(cfg), 0, nil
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
		return true, exitEventLog
	}
	defer events.Close()
	log.AddHook(serviceWarnings{})
	r, exitCode, err := files.prepare()
	if err != nil {
		_ = events.Error(1, err.Error())
		return true, exitCode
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
				return true, exitRuntime
			}
			return false, 0
		}
	}
}
