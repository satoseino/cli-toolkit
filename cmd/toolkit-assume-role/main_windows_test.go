package main

import "syscall"

// withoutTerminal starts a process with no console (DETACHED_PROCESS).
func withoutTerminal() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: 0x00000008}
}
