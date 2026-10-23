//go:build darwin && cgo

package backend

/*
#cgo LDFLAGS: -framework AppKit
int antActivateBrowserProcess(int pid);
*/
import "C"

import "fmt"

func activateBrowserProcessOS(pid int) error {
	if C.antActivateBrowserProcess(C.int(pid)) == 0 {
		return fmt.Errorf("macOS 无法激活进程 %d 的窗口", pid)
	}
	return nil
}
