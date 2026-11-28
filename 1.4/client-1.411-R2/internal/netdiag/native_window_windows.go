//go:build windows

package netdiag

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// This window uses the user's cancellation context, rather than the OS table
// sampler context, so the reader can flush its final complete observation.
func collectNativeWindow(parent context.Context, root string, aliaser *Aliaser, duration time.Duration) []NativeReceiveReport {
	ctx, cancel := context.WithTimeout(parent, duration+8*time.Second)
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		return []NativeReceiveReport{{Status: NativeStatusUnknown, Unknowns: []NativeUnknown{NativeUnknownHelperPathRejected}}}
	}
	helper := filepath.Join(filepath.Dir(executable), NativeHelperFileName)
	deadline := time.Now().Add(duration)
	results := make(chan NativeReceiveReport, 4)
	seen := make(map[string]bool)
	jobs := 0
	startNew := func() {
		processes, listErr := listClientProcesses()
		if listErr != nil {
			return
		}
		for _, process := range processes {
			if jobs >= 4 {
				return
			}
			if !strings.EqualFold(process.Name, "Client.exe") || !clientImageAllowed(root, process.ExePath) {
				continue
			}
			key := fmt.Sprintf("%d|%d", process.PID, process.CreationTicks)
			if seen[key] {
				continue
			}
			remaining := time.Until(deadline)
			if remaining < time.Second {
				return
			}
			seen[key] = true
			jobs++
			target := NativeTarget{PID: process.PID, Created: process.CreationTicks, Image: process.ExePath, Instance: aliaser.Alias("inst", key)}
			go func() { results <- CollectNativeReceive(ctx, target, helper, remaining) }()
		}
	}
	startNew()
	ticker := time.NewTicker(time.Second)
	timer := time.NewTimer(time.Until(deadline))
	defer ticker.Stop()
	defer timer.Stop()
window:
	for {
		select {
		case <-ctx.Done():
			break window
		case <-timer.C:
			break window
		case <-ticker.C:
			startNew()
		}
	}
	var reports []NativeReceiveReport
	for index := 0; index < jobs; index++ {
		select {
		case result := <-results:
			reports = append(reports, result)
		case <-ctx.Done():
			// CommandContext stops only reader children owned by this tool.
			select {
			case result := <-results:
				reports = append(reports, result)
			case <-time.After(time.Second):
				reports = append(reports, NativeReceiveReport{Status: NativeStatusUnknown, Unknowns: []NativeUnknown{NativeUnknownContextDone}})
			}
		}
	}
	return reports
}

func nativeStatusLabel(status NativeReceiveStatus) string {
	switch status {
	case NativeStatusObservedComparable:
		return "取得同一观察代数内的可比较计数"
	case NativeStatusSingleFreshSample:
		return "仅取得一个有效样本，不能计算本次增量"
	case NativeStatusNoComparableSamples:
		return "样本代数变化或计数回退，没有可比较区间"
	default:
		return "未取得有效接收计数"
	}
}

func nativeConclusions(reports []NativeReceiveReport) []Conclusion {
	if len(reports) == 0 {
		return []Conclusion{{Title: "没有取得游戏接收计数", Observed: []string{"采样期间没有找到可关联的客户端实例。"}, Possible: "客户端尚未登录、已退出，或选择了另一份安装目录。", Next: []string{"通过“启动诊断工具.cmd”登录并做好复现准备，然后回工具开始采样。"}}}
	}
	var conclusions []Conclusion
	for _, report := range reports {
		observation := []string{fmt.Sprintf("PID %d：%s；有效样本 %d，重复 %d，拒绝 %d。", report.TargetPID, nativeStatusLabel(report.Status), report.EffectiveSamples, report.DuplicateSamples, report.RejectedSamples)}
		if report.Status != NativeStatusObservedComparable {
			for _, failure := range report.HelperFailures {
				observation = append(observation, fmt.Sprintf("只读通道状态 %s，阶段 %s，Windows错误 %d。", failure.Status, failure.ReaderOpenStage, failure.Win32Error))
			}
			conclusions = append(conclusions, Conclusion{Title: "游戏接收观察尚不可用", Observed: observation, Possible: "本次游戏未通过诊断启动、客户端版本不支持该计数，或只读通道不可用；这不能证明没有收到包。", Next: []string{"请先自行退出游戏和启动器，再用“启动诊断工具.cmd”打开游戏；手动登录后先开始采样，再复现。"}})
			continue
		}
		var rawOK, rawFailed, type2, rejected, controls uint64
		for _, socket := range report.Sockets {
			if socket.ComparableDeltas == 0 {
				continue
			}
			rawOK += socket.KnownDeltaTotals.RawSucceeded
			rawFailed += socket.KnownDeltaTotals.RawFailed
			type2 += socket.KnownDeltaTotals.Type2Returned
			rejected += socket.KnownDeltaTotals.Rejected
			controls += socket.KnownDeltaTotals.ControlConsumed
		}
		observation = append(observation, fmt.Sprintf("可比较区间内：底层接收成功返回 +%d、失败返回 +%d，游戏数据返回计数 +%d，本地拒绝 +%d，内部控制消耗 +%d。", rawOK, rawFailed, type2, rejected, controls))
		if report.LowerBoundOnly {
			observation = append(observation, "观察表不完整，正增量只能作为已观察到的下界；零值不能排除收包。")
		}
		possible := "这些是本机接收调用与转交计数；成功返回可包含零长度返回，不能据此证明某个玩家的数据已送达或计算丢包率。"
		if type2 > 0 {
			possible = "本机确有游戏数据经过接收包装层返回；若仍看不到其它玩家动作，需要继续比对双方状态及游戏内应用路径。该计数不标识具体玩家，也不证明游戏逻辑已经应用数据。"
		}
		if rejected > 0 {
			possible += " 同期观察到本地拒绝，需由开发者结合双方版本和时间点继续定位拒绝原因。"
		}
		conclusions = append(conclusions, Conclusion{Title: "本机游戏接收计数", Observed: observation, Possible: possible, Next: []string{"将本报告与同一排查编号、同一故障时间的房主报告一起回传。"}})
	}
	return conclusions
}
