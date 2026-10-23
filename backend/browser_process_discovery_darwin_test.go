//go:build darwin

package backend

import "testing"

func TestCommandLineHasUserDataDir(t *testing.T) {
	dir := "/tmp/Ant Browser/profile 1"
	tests := []struct {
		command string
		want    bool
	}{
		{"/path/Chromium --remote-debugging-port=9001 --user-data-dir=" + dir + " --no-first-run", true},
		{"/path/Chromium --user-data-dir=\"" + dir + "\" --no-first-run", true},
		{"/path/Chromium --user-data-dir=" + dir, true},
		{"/path/Chromium --user-data-dir=" + dir + "-other --no-first-run", false},
		{"/path/Chromium --user-data-dir=/tmp/else", false},
	}
	for _, test := range tests {
		if got := commandLineHasUserDataDir(test.command, dir); got != test.want {
			t.Errorf("commandLineHasUserDataDir(%q) = %v, want %v", test.command, got, test.want)
		}
	}
}
