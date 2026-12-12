package main

import "syscall"

// disableDumpable stops processes of the same user, such as steps, from reading yafe's memory and environment
// through /proc or ptrace. Processes started by yafe are dumpable again after exec.
func disableDumpable() error {
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return errno
	}
	return nil
}
