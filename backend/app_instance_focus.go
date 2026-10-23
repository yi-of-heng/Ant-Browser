package backend

import (
	"fmt"
	"strings"
)

// BrowserInstanceFocus brings an already-running profile window to the front.
// It never starts a profile or changes its browser data.
func (a *App) BrowserInstanceFocus(profileID string) (bool, error) {
	profileID = strings.TrimSpace(profileID)
	if a == nil || a.browserMgr == nil || profileID == "" {
		return false, fmt.Errorf("未找到实例")
	}
	a.browserMgr.Mutex.Lock()
	profile, exists := a.browserMgr.Profiles[profileID]
	if !exists || profile == nil {
		a.browserMgr.Mutex.Unlock()
		return false, fmt.Errorf("未找到实例")
	}
	if !profile.Running {
		a.browserMgr.Mutex.Unlock()
		return false, fmt.Errorf("实例未运行")
	}
	userDataDir := a.browserMgr.ResolveUserDataDir(profile)
	trackedPID := profile.Pid
	a.browserMgr.Mutex.Unlock()

	// Prefer a verified process for this user data dir. A stored PID can be
	// stale (or zero after attaching to a running browser).
	processes, err := findBrowserUserDataProcesses(userDataDir)
	if err != nil {
		return false, fmt.Errorf("查找浏览器窗口失败：%w", err)
	}
	pid := selectProfileBrowserPID(processes, trackedPID)
	if pid <= 0 {
		return false, fmt.Errorf("未找到该实例的浏览器进程，请刷新状态后重试")
	}
	if err := activateBrowserProcessOS(pid); err != nil {
		return false, fmt.Errorf("定位浏览器窗口失败：%w", err)
	}
	return true, nil
}

func selectProfileBrowserPID(processes []browserUserDataProcess, trackedPID int) int {
	for _, process := range processes {
		if process.PID > 0 && process.PID == trackedPID && !isBrowserChildProcessCommandLine(process.CommandLine) {
			return trackedPID
		}
	}
	for _, process := range processes {
		if process.PID > 0 && !isBrowserChildProcessCommandLine(process.CommandLine) {
			return process.PID
		}
	}
	return 0
}
