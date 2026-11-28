//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"qqtang/internal/disconnectdiag"
)

func main() {
	cfg := &disconnectdiag.Config{}
	flag.StringVar(&cfg.Root, "root", "", "客户端安装根；省略时从工具位置向上查找 runtime/client-patched/Client.exe")
	flag.StringVar(&cfg.Output, "output", "", "精确的新会话目录（必须位于安装根内；省略时自动创建）")
	flag.BoolVar(&cfg.Background, "background", false, "后台启动，不抢当前游戏窗口焦点")
	flag.DurationVar(&cfg.Duration, "duration", 4*time.Hour, "最长观测时长（最大 4 小时）")
	flag.DurationVar(&cfg.Interval, "interval", time.Second, "TCP 采样间隔（1s-5s）")
	flag.StringVar(&cfg.AuxSnapshot, "aux-snapshot", "", "可选：显式只读数值快照文件；默认使用正式 1.31 固定白名单只读计数")
	flag.Parse()
	if flag.NArg() != 0 {
		fatal("不接受位置参数。")
		return
	}
	if err := cfg.Validate(); err != nil {
		fatal("无法开始掉线诊断：\r\n\r\n" + err.Error())
		return
	}
	defer cfg.Close()
	release, err := acquireSingleInstance(cfg.RootFinal)
	if err != nil {
		fatal(err.Error())
		return
	}
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	runGUI(ctx, cancel, cfg, disconnectdiag.DefaultDeps(cfg))
}

func acquireSingleInstance(root string) (func(), error) {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(root))))
	name := fmt.Sprintf(`Local\QQTangDisconnectWatch-%x`, sum[:8])
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateMutex(nil, false, ptr)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		return nil, errors.New("该安装已有掉线诊断在运行，请从任务栏打开已有监测窗口")
	}
	if err != nil {
		return nil, fmt.Errorf("无法创建单实例互斥: %w", err)
	}
	return func() { _ = windows.CloseHandle(handle) }, nil
}

func fatal(message string) {
	if err := messageBox("QQ堂掉线诊断", message); err != nil {
		fmt.Fprintln(os.Stderr, message)
	}
}
