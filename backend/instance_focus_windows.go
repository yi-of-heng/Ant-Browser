//go:build windows

package backend

import "fmt"

const swRestoreBrowserWindow = 9

var (
	procShowBrowserWindow          = user32WindowMarker.NewProc("ShowWindow")
	procSetForegroundBrowserWindow = user32WindowMarker.NewProc("SetForegroundWindow")
)

func activateBrowserProcessOS(pid int) error {
	for _, window := range findTopLevelWindowsForProfileMarker(uint32(pid)) {
		if !window.visible || window.owned || !window.titled {
			continue
		}
		procShowBrowserWindow.Call(window.hwnd, swRestoreBrowserWindow)
		if result, _, err := procSetForegroundBrowserWindow.Call(window.hwnd); result != 0 {
			return nil
		} else if err != nil {
			return fmt.Errorf("无法置前浏览器窗口：%w", err)
		}
	}
	return fmt.Errorf("未找到进程 %d 的可见浏览器窗口", pid)
}
