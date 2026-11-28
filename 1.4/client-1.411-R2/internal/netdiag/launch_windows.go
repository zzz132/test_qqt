package netdiag

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrAlreadyRunning is returned when the selected install root already has a
// game or launcher process running.
var ErrAlreadyRunning = errors.New("所选安装目录下已有游戏或启动器在运行")

// ErrLauncherInvalid is returned when the launcher file fails path validation.
var ErrLauncherInvalid = errors.New("QQTang-Client.exe 校验未通过")

// LaunchResult identifies the started launcher process.
type LaunchResult struct {
	PID int
}

// LaunchClientLauncher starts the existing launcher of the selected root with
// only QQT_SOCKET_OBSERVE=1 added to the child environment. It never kills or
// modifies running processes and never changes global settings.
func LaunchClientLauncher(rootPath string) (LaunchResult, error) {
	resolved, err := ResolveRoot(rootPath)
	if err != nil {
		return LaunchResult{}, err
	}
	root, rootFinal, err := OpenInstallRoot(resolved)
	if err != nil {
		return LaunchResult{}, fmt.Errorf("%w: 无法打开安装目录", ErrLauncherInvalid)
	}
	defer root.Close()

	launcherPath := filepath.Join(rootFinal, "QQTang-Client.exe")
	info, err := root.Lstat("QQTang-Client.exe")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return LaunchResult{}, fmt.Errorf("%w: 未找到启动器", ErrLauncherInvalid)
		}
		return LaunchResult{}, fmt.Errorf("%w: 无法读取启动器信息", ErrLauncherInvalid)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return LaunchResult{}, fmt.Errorf("%w: 启动器不是普通文件", ErrLauncherInvalid)
	}
	if info.Size() <= 0 || info.Size() > moduleSizeLimit {
		return LaunchResult{}, fmt.Errorf("%w: 启动器大小异常", ErrLauncherInvalid)
	}
	file, err := root.Open("QQTang-Client.exe")
	if err != nil {
		return LaunchResult{}, fmt.Errorf("%w: 无法打开启动器", ErrLauncherInvalid)
	}
	final, ok := finalPathOfFile(file)
	_ = file.Close()
	if !ok || !pathWithinRoot(rootFinal, final) || !strings.EqualFold(filepath.Clean(final), filepath.Clean(launcherPath)) {
		return LaunchResult{}, fmt.Errorf("%w: 启动器真实路径不在安装目录白名单内", ErrLauncherInvalid)
	}

	processes, err := listClientProcesses()
	if err != nil {
		return LaunchResult{}, errors.New("无法确认是否已有游戏或启动器在运行，为避免重复启动已取消")
	}
	var running []string
	for _, process := range processes {
		if !processFromInstall(rootFinal, process) {
			continue
		}
		running = append(running, fmt.Sprintf("%s（PID %d）", process.Name, process.PID))
	}
	if len(running) > 0 {
		return LaunchResult{}, fmt.Errorf("%w：%s。请由你本人先完全退出游戏和启动器后再试；本工具不会结束任何进程。",
			ErrAlreadyRunning, strings.Join(running, "、"))
	}

	command := exec.Command(launcherPath)
	command.Dir = rootFinal
	command.Env = childEnvironment()
	command.SysProcAttr = nil // the launcher is an interactive window on purpose
	if err := command.Start(); err != nil {
		return LaunchResult{}, errors.New("启动器未能启动")
	}
	result := LaunchResult{PID: command.Process.Pid}
	_ = command.Process.Release()
	return result, nil
}

// childEnvironment copies the current environment but removes observation or
// bypass switches, then adds exactly QQT_SOCKET_OBSERVE=1 for the child only.
func childEnvironment() []string {
	blocked := map[string]bool{
		"QQT_SOCKET_OBSERVE":    true,
		"QQT_RECEIVE_PREFLIGHT": true,
	}
	var environment []string
	for _, item := range os.Environ() {
		key, _, ok := strings.Cut(item, "=")
		if ok && blocked[strings.ToUpper(key)] {
			continue
		}
		environment = append(environment, item)
	}
	environment = append(environment, "QQT_SOCKET_OBSERVE=1")
	return environment
}
