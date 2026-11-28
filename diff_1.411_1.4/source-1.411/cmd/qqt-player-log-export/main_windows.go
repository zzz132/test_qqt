//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"qqtang/internal/playerdiagnostics"
)

var messageBox = windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")
var openFile = windows.NewLazySystemDLL("comdlg32.dll").NewProc("GetOpenFileNameW")

type openFileName struct {
	Size             uint32
	Owner            uintptr
	Instance         uintptr
	Filter           *uint16
	CustomFilter     *uint16
	MaxCustomFilter  uint32
	FilterIndex      uint32
	File             *uint16
	MaxFile          uint32
	FileTitle        *uint16
	MaxFileTitle     uint32
	InitialDirectory *uint16
	Title            *uint16
	Flags            uint32
	FileOffset       uint16
	ExtensionOffset  uint16
	DefaultExtension *uint16
	Data             uintptr
	Hook             uintptr
	Template         *uint16
	Reserved         uintptr
	ReservedWord     uint32
	FlagsEx          uint32
}

func popup(text string, icon uintptr) {
	title, _ := windows.UTF16PtrFromString("QQ堂玩家日志导出")
	message, _ := windows.UTF16PtrFromString(text)
	messageBox.Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), icon)
}
func chooseRoot() (string, error) {
	text := utf16.Encode([]rune("QQ堂游戏 Client.exe\x00Client.exe\x00QQ堂启动器 QQTang-Client.exe\x00QQTang-Client.exe\x00\x00"))
	buffer := make([]uint16, 32768)
	title, _ := windows.UTF16PtrFromString("选择出问题的 QQ堂客户端或启动器")
	dialog := openFileName{
		Size: uint32(unsafe.Sizeof(openFileName{})), Filter: &text[0], FilterIndex: 1,
		File: &buffer[0], MaxFile: uint32(len(buffer)), Title: title,
		Flags: 0x80000 | 0x1000 | 0x800 | 0x8,
	}
	ok, _, _ := openFile.Call(uintptr(unsafe.Pointer(&dialog)))
	if ok == 0 {
		return "", errors.New("cancelled")
	}
	return playerdiagnostics.ResolveRoot(windows.UTF16ToString(buffer))
}
func selectRoot(explicit string, noUI bool) (string, error) {
	if explicit != "" {
		return playerdiagnostics.ResolveRoot(explicit)
	}
	exe, _ := os.Executable()
	current, _ := os.Getwd()
	for _, candidate := range []string{filepath.Dir(exe), current} {
		if root, err := playerdiagnostics.ResolveRoot(candidate); err == nil {
			return root, nil
		}
	}
	roots := playerdiagnostics.RunningRoots()
	if len(roots) == 1 {
		return roots[0], nil
	}
	if noUI {
		return "", errors.New("请使用 -root 指定游戏目录")
	}
	return chooseRoot()
}
func main() {
	root := flag.String("root", "", "QQ堂安装目录")
	output := flag.String("output-dir", "", "日志 ZIP 保存目录，默认桌面")
	noUI := flag.Bool("no-ui", false, "用于只读自动验收，结果写到标准输出")
	watchPID := flag.Uint("watch-pid", 0, "自动诊断：仅等待指定游戏进程的异常")
	watchCreated := flag.Uint64("watch-created", 0, "指定进程的创建 FILETIME，防止 PID 重用")
	watchReady := flag.String("watch-ready-event", "", "诊断已就绪的本地事件名称")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "不支持额外的位置参数")
		os.Exit(2)
	}
	automatic := *watchPID != 0
	if automatic && (*root == "" || *watchCreated == 0) {
		fmt.Fprintln(os.Stderr, "自动诊断缺少游戏目录或进程创建时间")
		os.Exit(2)
	}
	selected, err := selectRoot(*root, *noUI || automatic)
	if err != nil {
		if err.Error() == "cancelled" {
			return
		}
		fail(err, *noUI || automatic)
		return
	}
	directory := *output
	if directory == "" {
		directory, err = windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
		if err != nil {
			directory = filepath.Join(selected, "诊断日志")
		}
	}
	var result playerdiagnostics.Result
	if automatic {
		result, err = playerdiagnostics.Watch(playerdiagnostics.WatchConfig{
			Root: selected, PID: uint32(*watchPID), Created: *watchCreated,
			ReadyEvent: *watchReady, OutputDirectory: directory,
		})
	} else {
		result, err = playerdiagnostics.Export(selected, directory)
	}
	if err != nil {
		fail(err, *noUI || automatic)
		return
	}
	if result.Archive == "" {
		return // Normal game exits and duplicate watchers do not show a dialog.
	}
	if *noUI {
		data, _ := json.Marshal(result)
		fmt.Println(string(data))
		return
	}
	popup(completionMessage(result), 0x40)
}
func completionMessage(result playerdiagnostics.Result) string {
	message := "日志已导出到：\n" + result.Archive +
		"\n\n请将这份文件发给：924162422-海豚"
	if result.Processes == 0 {
		message += "\n\n本次游戏已关闭，包内包含现存日志和版本资料。"
	}
	return message
}
func fail(err error, noUI bool) {
	if noUI {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	popup("日志导出未完成。\n"+err.Error(), 0x10)
	os.Exit(1)
}
