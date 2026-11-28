//go:build windows

package launcherapp

import (
	"context"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"qqtang/internal/game/activitycontent"
	"strings"
	"time"
)

func lockActivityClientLaunch(clientRoot string) (func(), error) {
	name, err := windows.UTF16PtrFromString(`Local\QQTangActivityLaunch-` + activitycontent.Hash([]byte(strings.ToLower(filepath.Clean(clientRoot)))))
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		return nil, err
	}
	status, err := windows.WaitForSingleObject(handle, 5000)
	if err != nil || (status != windows.WAIT_OBJECT_0 && status != windows.WAIT_ABANDONED) {
		windows.CloseHandle(handle)
		return nil, fmt.Errorf("另一个启动器正在准备游戏，请稍后重试")
	}
	return func() { _ = windows.ReleaseMutex(handle); _ = windows.CloseHandle(handle) }, nil
}
func installedActivityVersion(root string) string {
	b, e := os.ReadFile(filepath.Join(root, ".activity-content-installed.json"))
	if e != nil {
		return ""
	}
	var m activitycontent.Manifest
	if json.Unmarshal(b, &m) != nil || m.Validate() != nil {
		return ""
	}
	return m.Version
}
func (manager *Manager) updateActivityContent(address string) error {
	p := manager.paths()
	ctx, cancel := context.WithTimeout(manager.startupCtx(), 4*time.Minute)
	defer cancel()
	updater := activitycontent.Updater{Root: p.clientRoot, URL: address, Running: func() bool { return len(processesByPath(p.client)) > 0 }}
	if _, err := updater.Update(ctx); err != nil {
		return fmt.Errorf("活动资源更新未完成：%w；原有完整资源会保留，请稍后重试", err)
	}
	return nil
}
