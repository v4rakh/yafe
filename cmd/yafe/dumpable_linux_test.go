package main

import (
	"syscall"
	"testing"
)

func TestDisableDumpable(t *testing.T) {
	if err := disableDumpable(); err != nil {
		t.Fatalf("disableDumpable() error = %v", err)
	}
	dumpable, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_GET_DUMPABLE, 0, 0)
	if errno != 0 {
		t.Fatalf("PR_GET_DUMPABLE error = %v", errno)
	}
	if dumpable != 0 {
		t.Errorf("dumpable = %d, want 0", dumpable)
	}
}
