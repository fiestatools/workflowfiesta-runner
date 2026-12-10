//go:build !windows

package main

func runAsWindowsService() bool {
	return false
}
