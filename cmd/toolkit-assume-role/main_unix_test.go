//go:build !windows

package main

import "syscall"

// withoutTerminal starts a process in a new session, which has no controlling
// terminal.
func withoutTerminal() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
