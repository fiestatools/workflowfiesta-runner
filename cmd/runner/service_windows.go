//go:build windows

package main

import (
	"context"

	log "github.com/sirupsen/logrus"
	"golang.org/x/sys/windows/svc"
)

func runAsWindowsService() bool {
	isService, err := svc.IsWindowsService()
	if err != nil || !isService {
		return false
	}

	rootCmd.SilenceUsage = true
	rootCmd.SilenceErrors = true

	if err := svc.Run("workflowfiesta-runner", windowsService{}); err != nil {
		log.Errorf("run as windows service: %v", err)
	}
	return true
}

type windowsService struct{}

func (windowsService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- rootCmd.ExecuteContext(ctx)
	}()

	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}

	for {
		select {
		case err := <-done:
			if err != nil && ctx.Err() == nil {
				log.Errorf("runner stopped: %v", err)
				return true, 1
			}
			return false, 0

		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				status <- request.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
			}
		}
	}
}
