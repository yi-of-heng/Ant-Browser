//go:build !windows && (!darwin || !cgo)

package backend

import "fmt"

func activateBrowserProcessOS(_ int) error {
	return fmt.Errorf("当前平台暂不支持定位浏览器窗口")
}
