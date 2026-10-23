package backend

import "testing"

func TestSelectProfileBrowserPID(t *testing.T) {
	processes := []browserUserDataProcess{
		{PID: 11, CommandLine: "browser --type=renderer"},
		{PID: 22, CommandLine: "browser --user-data-dir=/tmp/profile"},
		{PID: 33, CommandLine: "browser --user-data-dir=/tmp/profile"},
	}
	if got := selectProfileBrowserPID(processes, 33); got != 33 {
		t.Fatalf("tracked process = %d, want 33", got)
	}
	if got := selectProfileBrowserPID(processes, 99); got != 22 {
		t.Fatalf("fallback process = %d, want 22", got)
	}
	if got := selectProfileBrowserPID(processes[:1], 0); got != 0 {
		t.Fatalf("child-only process = %d, want 0", got)
	}
}
