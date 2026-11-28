package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/netdiag"
)

var version = netdiag.ToolVersion

func main() {
	restore := setupConsoleUTF8()
	code := run()
	restore()
	os.Exit(code)
}

func run() int {
	flags := flag.NewFlagSet("qqt-netdiag", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	rootFlag := flags.String("root", "", "游戏安装目录或 QQTang-Client.exe 路径")
	outFlag := flags.String("out", "", "报告输出目录（默认工具旁，失败时自动回退）")
	durationFlag := flags.Duration("duration", netdiag.DefaultDuration, "采样时长，例如 60s（5s-10m）")
	nonInteractive := flags.Bool("noninteractive", false, "不询问，直接采样并输出报告路径")
	roleFlag := flags.String("role", "unspecified", "身份：joiner、host、unspecified")
	stageFlag := flags.String("stage", "unknown", "阶段：enter、start、match、receive、none、unknown")
	codeFlag := flags.String("code", "", "共同排查编号（字母数字，最多 16 位）")
	launchObserved := flags.Bool("launch-observed", false, "诊断启动：仅对子进程设置 QQT_SOCKET_OBSERVE=1，需交互使用")
	showVersion := flags.Bool("version", false, "显示版本")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "QQ堂联机诊断工具（本地只读观测，不修改设置、不上传）")
		fmt.Fprintln(os.Stderr, "用法：qqt-netdiag.exe [参数]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(os.Args[1:]); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Printf("qqt-netdiag %s\n", version)
		return 0
	}
	role, ok := netdiag.ParseRole(*roleFlag)
	if !ok {
		fmt.Fprintln(os.Stderr, "错误：-role 只能是 joiner、host 或 unspecified。")
		return 2
	}
	stage, ok := netdiag.ParseStage(*stageFlag)
	if !ok {
		fmt.Fprintln(os.Stderr, "错误：-stage 只能是 enter、start、match、receive、none 或 unknown。")
		return 2
	}
	if *durationFlag < netdiag.MinDuration || *durationFlag > netdiag.MaxDuration {
		fmt.Fprintf(os.Stderr, "错误：采样时长必须在 %s 到 %s 之间。\n", netdiag.MinDuration, netdiag.MaxDuration)
		return 2
	}
	if err := netdiag.ValidateCommonCode(*codeFlag); err != nil {
		fmt.Fprintln(os.Stderr, "错误："+err.Error())
		return 2
	}
	launch := *launchObserved
	if launch && *nonInteractive {
		fmt.Fprintln(os.Stderr, "错误：-launch-observed 需要交互窗口，不能与 -noninteractive 同时使用。")
		return 2
	}
	interactive := !*nonInteractive && stdinIsConsole()
	if launch && !interactive {
		fmt.Fprintln(os.Stderr, "错误：诊断启动需要在交互式控制台窗口中运行。")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	executable, _ := os.Executable()
	if interactive {
		return runInteractive(ctx, executable, *rootFlag, *outFlag, *durationFlag, role, stage, *codeFlag, launch)
	}
	return runNonInteractive(ctx, executable, *rootFlag, *outFlag, *durationFlag, role, stage, *codeFlag)
}

func runNonInteractive(ctx context.Context, executable, rootFlag, outFlag string, duration time.Duration, role netdiag.Role, stage netdiag.Stage, code string) int {
	fmt.Fprintln(os.Stderr, "提示：未使用 -launch-observed 时不会设置 QQT_SOCKET_OBSERVE，真实游戏接收计数可能未启用。")
	options := netdiag.Options{
		Root:       rootFlag,
		RootSource: "命令行",
		Role:       role,
		Stage:      stage,
		CommonCode: code,
		Duration:   duration,
		OutDirs:    netdiag.DefaultOutputDirs(executable, outFlag),
	}
	report, saved, err := netdiag.Execute(ctx, options)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[netdiag] error=%s\n", err.Error())
		return exitCodeFor(err)
	}
	fmt.Printf("[netdiag] stage=%s\n", report.Stage)
	fmt.Printf("[netdiag] report_txt=%s\n", saved.TXTPath)
	fmt.Printf("[netdiag] report_json=%s\n", saved.JSONPath)
	fmt.Printf("[netdiag] report_zip=%s\n", saved.ZIPPath)
	fmt.Printf("[netdiag] conclusions=%d unverified=%d\n", len(report.Conclusions), len(report.Unverified))
	if saved.UsedFallback {
		fmt.Printf("[netdiag] output_fallback=true dir=%s\n", saved.Dir)
	}
	fmt.Println("报告已生成；本工具不会自动上传，请手动回传 ZIP。")
	return 0
}

func runInteractive(ctx context.Context, executable, rootFlag, outFlag string, duration time.Duration, role netdiag.Role, stage netdiag.Stage, code string, launch bool) int {
	fmt.Println("QQ堂联机诊断工具 v" + version)
	fmt.Println("只观测本机：不修改设置、不结束进程、不上传、不操作游戏。")
	fmt.Println("请房主与连接失败的一方都运行本工具，并填写同一个共同排查编号。")
	fmt.Println()

	rootPath, ok := interactiveRoot(rootFlag)
	if !ok {
		waitExit()
		return 3
	}

	role, ok = askRole(role)
	if !ok {
		return 0
	}
	stage, ok = askStage(stage)
	if !ok {
		return 0
	}
	code, ok = askCode(code)
	if !ok {
		return 0
	}

	launched := false
	launcherPID := 0
	if launch {
		fmt.Println()
		fmt.Println("【诊断启动说明】")
		fmt.Println("- 本工具不会结束任何进程；请先由你本人完全退出正在运行的 QQTang-Client.exe 和 Client.exe。")
		fmt.Println("- 工具会打开你已安装的启动器，临时开启接收计数；不会修改系统网络设置。")
		fmt.Print("继续请按回车；取消请输入 n 后回车：")
		answer, _ := readConsoleLine()
		if strings.EqualFold(strings.TrimSpace(answer), "n") {
			fmt.Println("已取消诊断启动。")
			return 0
		}
		result, err := netdiag.LaunchClientLauncher(rootPath)
		if err != nil {
			fmt.Println()
			fmt.Println(err.Error())
			fmt.Println("请由你本人先完全退出已有游戏和启动器后重试；本工具没有结束任何进程。")
			waitExit()
			return 3
		}
		launched = true
		launcherPID = result.PID
		fmt.Printf("已启动启动器（PID %d）。\n", result.PID)
		fmt.Println("请在弹出的启动器/游戏中手动登录，并做好复现准备，此时先不要重试故障。")
		fmt.Println("准备好后切回本窗口，按回车开始采样，再回游戏复现。")
		fmt.Print("按回车开始：")
		_, _ = readConsoleLine()
		fmt.Println("采样开始。请切回游戏复现；如果故障刚发生，切回本窗口按回车标记时间点（不截屏、不操作游戏）。")
	} else {
		fmt.Println()
		fmt.Println("提示：普通模式不会启动游戏，也不会设置 QQT_SOCKET_OBSERVE；真实游戏接收计数可能未启用。")
		fmt.Println("      如需诊断启动，请退出游戏后重新运行并加 -launch-observed。")
		countdown(3, "3 秒后开始采样，请切回游戏复现问题……")
		fmt.Println("采样开始。如果故障刚发生，切回本窗口按回车标记时间点（不截屏、不操作游戏）。")
	}
	flushConsoleInput()

	lastLength := 0
	progress := func(remaining time.Duration, marks int) {
		if remaining <= 0 {
			fmt.Println()
			fmt.Println("采样结束，正在整理报告……")
			lastLength = 0
			return
		}
		seconds := int((remaining + time.Second - 1) / time.Second)
		text := fmt.Sprintf("采样中：剩余 %d 秒；按回车标记刚发生的故障（已标记 %d 次）", seconds, marks)
		padding := ""
		if lastLength > len(text) {
			padding = strings.Repeat(" ", lastLength-len(text))
		}
		fmt.Printf("\r%s%s", text, padding)
		lastLength = len(text)
	}
	onMark := func(at time.Time) {
		if lastLength > 0 {
			fmt.Println()
			lastLength = 0
		}
		fmt.Printf("已标记故障时间点：%s（继续采样）\n", at.Format("15:04:05"))
	}

	options := netdiag.Options{
		Root:            rootPath,
		RootSource:      "交互选择",
		Role:            role,
		Stage:           stage,
		CommonCode:      code,
		Duration:        duration,
		OutDirs:         netdiag.DefaultOutputDirs(executable, outFlag),
		Progress:        progress,
		OnMark:          onMark,
		PollMarker:      pollEnterKey,
		LaunchRequested: launch,
		LaunchStarted:   launched,
		LauncherPID:     launcherPID,
	}
	report, saved, err := netdiag.Execute(ctx, options)
	if lastLength > 0 {
		fmt.Println()
	}
	if err != nil {
		fmt.Println()
		fmt.Println("生成报告失败：" + err.Error())
		waitExit()
		return exitCodeFor(err)
	}
	fmt.Println()
	if report.Interrupted {
		fmt.Println("采样被提前结束，已用现有数据生成报告。")
	} else {
		fmt.Printf("采样完成：实际 %d 秒。\n", report.ActualSeconds)
	}
	if len(report.Conclusions) > 0 {
		fmt.Println("主要结论：")
		for index, conclusion := range report.Conclusions {
			if index >= 4 {
				break
			}
			fmt.Printf("  %d. %s\n", index+1, conclusion.Title)
			if len(conclusion.Observed) > 0 {
				fmt.Printf("     观测：%s\n", conclusion.Observed[0])
			}
		}
	}
	fmt.Println()
	fmt.Println("报告已保存（不会自动上传，请回传 ZIP）：")
	fmt.Println("  ZIP ：" + saved.ZIPPath)
	fmt.Println("  TXT ：" + saved.TXTPath)
	fmt.Println("  JSON：" + saved.JSONPath)
	if saved.UsedFallback {
		fmt.Println("注意：首选输出目录不可写，报告已回退到实际位置：" + saved.Dir)
	}
	fmt.Println("请让房主与加入方填写同一个共同排查编号，并各自回传 ZIP。")
	waitExit()
	return 0
}

func interactiveRoot(rootFlag string) (string, bool) {
	if strings.TrimSpace(rootFlag) != "" {
		resolved, err := netdiag.ResolveRoot(rootFlag)
		if err != nil {
			fmt.Println("指定的安装目录无效：" + err.Error())
			return "", false
		}
		fmt.Println("使用指定安装目录：" + resolved)
		return resolved, true
	}
	executable, _ := os.Executable()
	if detected, source, ok := netdiag.DetectRoot(executable); ok {
		fmt.Printf("已自动识别安装目录（%s）：%s\n", source, detected)
		return detected, true
	}
	fmt.Println("未能自动识别安装目录。")
	for attempt := 0; attempt < 5; attempt++ {
		fmt.Print("请把 QQTang-Client.exe 或安装目录拖入本窗口后回车（直接回车退出）：")
		line, err := readConsoleLine()
		if err != nil || strings.TrimSpace(line) == "" {
			return "", false
		}
		resolved, err := netdiag.ResolveRoot(line)
		if err == nil {
			fmt.Println("使用安装目录：" + resolved)
			return resolved, true
		}
		fmt.Println("这个路径不是有效的 QQ堂客户端安装目录，请重试。")
	}
	return "", false
}

func askRole(current netdiag.Role) (netdiag.Role, bool) {
	if current != netdiag.RoleUnspecified {
		fmt.Printf("身份：%s\n", netdiag.RoleLabel(current))
		return current, true
	}
	fmt.Println()
	fmt.Println("请选择本次身份：")
	fmt.Println("  1. 我是加入方（进不去别人的房间，或看不到别人）")
	fmt.Println("  2. 我是房主（别人进不来，或别人看不到我）")
	fmt.Println("  3. 不确定/其他")
	index, ok := askChoice("请输入 1-3 后回车（直接回车=3）：", 3, 3)
	if !ok {
		return current, false
	}
	switch index {
	case 1:
		return netdiag.RoleJoiner, true
	case 2:
		return netdiag.RoleHost, true
	default:
		return netdiag.RoleUnspecified, true
	}
}

func askStage(current netdiag.Stage) (netdiag.Stage, bool) {
	if current != netdiag.StageUnknown {
		fmt.Printf("现象阶段：%s\n", netdiag.StageLabel(current))
		return current, true
	}
	fmt.Println()
	fmt.Println("请选择本次现象：")
	fmt.Println("  1. 进房失败")
	fmt.Println("  2. 开局失败")
	fmt.Println("  3. 对局中失败（掉线、卡住等）")
	fmt.Println("  4. 对局中接收不到别人的数据（看不到别人/不同步）")
	fmt.Println("  5. 尚未进入游戏/其他")
	index, ok := askChoice("请输入 1-5 后回车（直接回车=5）：", 5, 5)
	if !ok {
		return current, false
	}
	switch index {
	case 1:
		return netdiag.StageEnter, true
	case 2:
		return netdiag.StageStart, true
	case 3:
		return netdiag.StageMatch, true
	case 4:
		return netdiag.StageReceive, true
	default:
		return netdiag.StageNone, true
	}
}

func askCode(current string) (string, bool) {
	if strings.TrimSpace(current) != "" {
		fmt.Printf("共同排查编号：%s\n", current)
		return current, true
	}
	fmt.Println()
	fmt.Println("共同排查编号（可选）：房主与加入方填同一个短编号（字母数字，最多 16 位），便于对照两份报告。")
	for attempt := 0; attempt < 3; attempt++ {
		fmt.Print("请输入编号，直接回车跳过：")
		line, err := readConsoleLine()
		if err != nil {
			return "", false
		}
		line = strings.TrimSpace(line)
		if line == "" {
			return "", true
		}
		if err := netdiag.ValidateCommonCode(line); err != nil {
			fmt.Println("编号无效：" + err.Error())
			continue
		}
		return line, true
	}
	return "", true
}

func askChoice(prompt string, count, defaultIndex int) (int, bool) {
	for {
		fmt.Print(prompt)
		line, err := readConsoleLine()
		if err != nil {
			return 0, false
		}
		line = strings.TrimSpace(line)
		if line == "" {
			return defaultIndex, true
		}
		value, err := strconv.Atoi(line)
		if err == nil && value >= 1 && value <= count {
			return value, true
		}
		fmt.Println("输入无效，请重新输入数字。")
	}
}

func waitExit() {
	fmt.Print("按回车键退出……")
	_, _ = readConsoleLine()
}

func exitCodeFor(err error) int {
	switch {
	case errors.Is(err, netdiag.ErrRootNotFound), errors.Is(err, netdiag.ErrRootInvalid):
		return 3
	case errors.Is(err, netdiag.ErrReportWrite):
		return 4
	default:
		return 1
	}
}
