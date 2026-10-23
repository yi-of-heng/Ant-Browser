//go:build darwin

package backend

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// macOS may detach a Chromium process from its original launcher after the
// application restarts. Recover the main process by its unique user data dir.
func findBrowserUserDataProcessesOS(userDataDir string) ([]browserUserDataProcess, error) {
	output, err := exec.Command("/bin/ps", "-axo", "pid=,command=").Output()
	if err != nil {
		return nil, err
	}
	var result []browserUserDataProcess
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 || pid == os.Getpid() {
			continue
		}
		commandLine := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), fields[0]))
		if isBrowserChildProcessCommandLine(commandLine) || !commandLineHasUserDataDir(commandLine, userDataDir) {
			continue
		}
		result = append(result, browserUserDataProcess{
			PID: pid, DebugPort: parseRemoteDebuggingPort(commandLine), CommandLine: commandLine,
		})
	}
	return result, nil
}

func commandLineHasUserDataDir(commandLine, userDataDir string) bool {
	target := "--user-data-dir=" + strings.TrimSpace(userDataDir)
	if target == "--user-data-dir=" {
		return false
	}
	for _, value := range []string{target, "--user-data-dir=\"" + userDataDir + "\"", "--user-data-dir='" + userDataDir + "'"} {
		index := strings.Index(commandLine, value)
		if index < 0 {
			continue
		}
		end := index + len(value)
		if end == len(commandLine) || commandLine[end] == ' ' || commandLine[end] == '\t' {
			return true
		}
	}
	return false
}

func terminateBrowserUserDataProcessOS(pid int, timeout time.Duration) error {
	if pid <= 0 {
		return nil
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if err := process.Kill(); err != nil {
		return err
	}
	return fmt.Errorf("process termination fallback does not wait for pid %d", pid)
}
