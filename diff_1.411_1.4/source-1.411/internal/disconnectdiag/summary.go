package disconnectdiag

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

func reasonText(reason string) string {
	switch reason {
	case "duration_limit":
		return "达到设定观测时长"
	case "instance_limit":
		return "达到客户端实例上限"
	case "disk_budget":
		return "记录容量达到设定上限"
	case "operator_stop":
		return "用户停止"
	case "gui_closed":
		return "用户关闭窗口"
	case "error":
		return "观测发生错误"
	default:
		return reason
	}
}

func formatMS(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d < time.Minute {
		return fmt.Sprintf("%.1f 秒", d.Seconds())
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分 %d 秒", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d 小时 %d 分", int(d.Hours()), int(d.Minutes())%60)
}

func formatLocal(utc string) string {
	t, err := time.Parse(time.RFC3339Nano, utc)
	if err != nil {
		return utc
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

// renderSummaryText produces the human-readable Chinese summary. It never
// upgrades an observation into a server-side or optimization verdict.
func renderSummaryText(s Summary) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("QQ堂客户端掉线与连接观察摘要")
	line("================================")
	line("观测开始：%s", formatLocal(s.StartedUTC))
	line("观测结束：%s", formatLocal(s.EndedUTC))
	line("观测时长：%s", formatMS(s.ElapsedMS))
	line("结束原因：%s", reasonText(s.Reason))
	line("采样间隔：约 %s；配置服务器（configs/network.json 的 server_ip）：%s", formatMS(s.IntervalMS), s.ConfiguredServer)
	line("")

	line("一、客户端进程（按 PID + 创建时间识别）")
	if len(s.Instances) == 0 {
		line("- 本次没有观察到确切的 runtime/client-patched/Client.exe。")
	} else {
		alive := 0
		for _, inst := range s.Instances {
			if !inst.Exited {
				alive++
				line("- PID %d（创建时间 %s）：%s 开始观测；结束时仍在运行；最近连接数 %d。", inst.Identity.PID, inst.Identity.CreatedHex(), formatLocal(inst.StartedUTC), inst.LastConnections)
				continue
			}
			if inst.ExitCodeKnown {
				line("- PID %d（创建时间 %s）：%s 开始观测；%s 退出；退出码 0x%08X（十进制 %d）。仅记录操作系统报告的退出码，不能据此判断会话是否正常。", inst.Identity.PID, inst.Identity.CreatedHex(), formatLocal(inst.StartedUTC), formatLocal(inst.EndedUTC), inst.ExitCodeRaw, inst.ExitCodeRaw)
			} else {
				line("- PID %d（创建时间 %s）：%s 开始观测；%s 退出；退出码未能读取（%s）。", inst.Identity.PID, inst.Identity.CreatedHex(), formatLocal(inst.StartedUTC), formatLocal(inst.EndedUTC), inst.ExitError)
			}
		}
		if alive > 0 {
			line("- 结束时仍有 %d 个客户端进程；进程仍在只说明本机进程存活，不能证明游戏会话仍在线。", alive)
		}
	}
	line("")

	line("二、目标游戏的 TCP 连接变化（仅这些确切进程的行）")
	line("- 新建 %d 条，消失 %d 条，状态变化 %d 次；其中配置服务器匹配：新建 %d 条，消失 %d 条。", s.TCP.Added, s.TCP.Removed, s.TCP.StateChanged, s.TCP.ConfiguredAdded, s.TCP.ConfiguredRemoved)
	if s.TCP.ConfiguredZeroTransitions > 0 {
		line("- 配置服务器连接归零：本地 TCP 表观察到 %d 次从有到无的变化。该事实不能证明服务器主动断开、服务器踢人或互联网中断。", s.TCP.ConfiguredZeroTransitions)
	}
	if s.TCP.UnknownPeriods > 0 {
		line("- TCP 查询失败：%d 次未知时段，累计约 %d 秒；未知期间不按 0 条连接处理。", s.TCP.UnknownPeriods, s.TCP.UnknownSeconds)
	}
	if s.TCP.LastState != "" {
		line("- 结束前 TCP 观测状态：%s。", s.TCP.LastState)
	}
	line("")

	line("三、本机网络接口 up/down 摘要")
	line("- 结束时：%d 个非回环接口中 %d 个处于 Up。", s.Interfaces.LastUp+s.Interfaces.LastDown, s.Interfaces.LastUp)
	line("- 本窗口内 up/down 变化 %d 次；接口查询未知 %d 次（约 %d 秒）。", s.Interfaces.Changes, s.Interfaces.UnknownPeriods, s.Interfaces.UnknownSeconds)
	line("- 接口 Up/正常不代表到游戏服务器的实际可达性，也不能证明服务器没有断开会话。")
	line("")

	line("四、辅机优化观测（独立于 TCP 存活）")
	switch s.Aux.State {
	case AuxCountersMoving, AuxCountersNoMove, AuxHookIncomplete, AuxNonValidSample, AuxHostMode:
		line("- 状态：%s。", auxStateText(s.Aux.State))
		if n := s.Aux.Native; n != nil {
			if n.Records.Examined > 0 {
				r := n.Records
				if r.Kind1 == 0 {
					line("- 记录：有效%d/%d，尚无绘制样本；未取得显示偏移证据。", r.Valid, r.Examined)
				} else {
					line("- 绘制记录：有效%d/%d，绘制%d；零偏移%d/非零偏移%d，最大 |dx|=%d / |dy|=%dpx；unknown=%d，filtered=%d；原因计数(0..11)=%v。", r.Valid, r.Examined, r.Kind1, r.Kind1ZeroOffset, r.Kind1NonZeroOffset, r.MaxAbsDX, r.MaxAbsDY, r.Unknown, r.Filtered, r.ReasonCounts)
				}
				line("- 仅每秒最新至多32条稀疏样本；原因频次不代表驻留时间或故障根因。")
			}
			line("- 钩子：%d/5（移动 %d/4，绘制 %d/1），installed=%t。挂钩状态只能证实接线，不能替代画面手感验收。", n.MovementHooks+n.DrawHooks, n.MovementHooks, n.DrawHooks, n.Installed)
			line("- 接收/推进/绘制：accepted %d / autonomyTicks %d / autonomyDraws %d（当前 strict-30px autonomy 头）。", n.Counters.Accepted, n.Autonomy.Ticks, n.Autonomy.Draws)
			line("- trajectory 原始计数：published %d / ticks %d / draws %d；trajectory 为 0 不单独判失效。", n.Trajectory.Published, n.Trajectory.Ticks, n.Trajectory.Draws)
			line("- autonomy 头：published %d / ticks %d / draws %d / entered %d / released %d / blocked %d / unsupported %d / resets %d。", n.Autonomy.Published, n.Autonomy.Ticks, n.Autonomy.Draws, n.Autonomy.Entered, n.Autonomy.Released, n.Autonomy.Blocked, n.Autonomy.Unsupported, n.Autonomy.Resets)
			line("- legacy 原始计数：bypassed %d / draws %d / predicted %d / corrected %d / pathFailures %d。", n.Counters.Bypassed, n.Counters.Draws, n.Counters.Predicted, n.Counters.Corrected, n.Counters.PathFailures)
			line("- trajectory 其余字段：cuts %d / unknownCommits %d / cornerCuts %d / extrapolations %d / limited %d。", n.Trajectory.Cuts, n.Trajectory.UnknownCommits, n.Trajectory.CornerCuts, n.Trajectory.Extrapolations, n.Trajectory.Limited)
			line("- routeRevision %d，sceneTick %d；scene 绑定=%t；主机模式=%t，练习模式=%t，game 存在=%t；观测代 %d。", n.Counters.RouteRevision, n.Counters.SceneTick, n.SceneBound, n.HostMode, n.PracticeMode, n.GamePresent, n.Generation)
			r := n.Records
			if r.Examined > 0 || r.Valid > 0 {
				line("- AutonomyRecord 最新≤32条：examined %d，valid %d，unknown %d，filtered %d；published %d，record代 %d，sceneTick 范围 %d..%d。", r.Examined, r.Valid, r.Unknown, r.Filtered, r.Published, r.Generation, r.SceneStartTick, r.CurrentSceneTick)
				line("- kind1 实际显示差量：有效 %d 条，零偏移 %d，非零偏移 %d；max |dx|=%d，|dy|=%d。nativeX/Y 只到 1/%d px，差量为估计整数像素。", r.Kind1, r.Kind1ZeroOffset, r.Kind1NonZeroOffset, r.MaxAbsDX, r.MaxAbsDY, autonomyQ)
				line("- reason 直方图：%s。NoPath/Stale/ClockGap 等仅为记录事实，不据此判根因、掉线或优化失效。", reasonHistogramText(r))
				if r.Unknown > 0 {
					line("- 记录 unknown %d 条（双读/序号/槽位不稳或读取失败），未混入有效统计。", r.Unknown)
				}
			}
			line("- 最近窗口 %d 秒增量：accepted +%d，autonomyTicks +%d，autonomyDraws +%d；trajectory +%d/+%d；legacy draws +%d，predicted +%d；双读稳定=%t。", n.WindowSeconds, n.AcceptedDelta, n.AutonomyTicksDelta, n.AutonomyDrawsDelta, n.TrajectoryTicksDelta, n.TrajectoryDrawsDelta, n.LegacyDrawsDelta, n.PredictedDelta, n.TwoReadsStable)
			line("- accepted、autonomyTicks、autonomyDraws 分开看；trajectory 为 0 或 legacy State.draws=0 都不单独判失效，源码存在分支也不代表本次实际进入。")
			if s.Aux.State == AuxCountersNoMove {
				line("- 窗口内未见增长不等于失效：NPC 静止或离图也会正常没有新计数；需要更长样本或服务端/画面证据。")
			}
		} else {
			line("- 本窗口未得到可解析的只读计数值；不据此判失效。")
		}
	case AuxUnknownVersion:
		line("- 状态：版本/hash/模块头未知。按严格已知 hash 策略未读内存，本工具不据此判失效。")
	case AuxReadUnknown:
		line("- 状态：只读计数读取失败，本轮记为 unknown；不据此判失效。")
	case AuxSampleReady:
		keys := make([]string, 0, len(s.Aux.Values))
		for key := range s.Aux.Values {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		line("- 状态：已取得只读数值样本（观察时间 %s，匹配 PID %d）。", formatLocal(s.Aux.ObservedUTC), s.Aux.SamplePID)
		line("- 本工具未内置辅机优化判定规则，以下仅为数值，不宣称启用、正常或失效：")
		for i, key := range keys {
			if i >= 16 {
				line("  - ……另有 %d 项未列出", len(keys)-16)
				break
			}
			line("  - %s = %g", key, s.Aux.Values[key])
		}
		line("- TCP 连接存在不能证明辅机优化正常；优化是否生效仍待后续授权适配规则判定。")
	default:
		line("- 状态：尚无有效辅机样本。")
		line("- 未取得与当前确切 Client.exe 的 PID/创建时间匹配的有效只读计数；本工具不写启用、正常或失效结论。")
		line("- 无游戏进程、主机模式、版本未知或计数读取失败都只表示缺少有效样本，不表示辅机优化失效。")
	}
	line("")

	line("五、手动标记")
	if s.MarkTotal == 0 {
		line("- 本次没有手动标记。")
	} else {
		line("- 共 %d 次手动标记；标记前 30 秒的时间线已写入对应 mark 事件，之后的事件继续记录。", s.MarkTotal)
		for i, mark := range s.Marks {
			if i >= 10 {
				line("- ……另有 %d 次标记未列出", s.MarkTotal-10)
				break
			}
			line("- %s：当时存活客户端 %d 个，配置服务器连接 %d 条，TCP 查询%s。", formatLocal(mark.UTC), mark.Alive, mark.Configured, boolText(mark.TCPUnknown, "未知", "正常返回"))
		}
	}
	line("")

	line("六、观察范围与结论边界")
	line("- 只观察确切 Client.exe（PID + 创建时间）及其 TCP 表行、本机接口 up/down 摘要；不记录其他程序。")
	line("- TCP 查询失败记为未知；未知不等于 0 个连接。")
	line("- 连接新建、消失或归零都只是本机 TCP 表的观察事实，不能证明服务器踢人、服务器未断开或互联网中断。")
	line("- 退出码 0 仅表示操作系统报告的退出码为 0，不能代表会话正常结束。")
	line("- 客户端进程仍存活、或本机接口正常，都不能证明服务器没有断开该会话。")
	line("- 无服务器同时间日志时，服务端原因待确认；本工具不访问正式服、真实账号或服务端日志。")
	line("- 辅机优化仅只读已知正式版的固定计数前缀、模式标志和 5 处钩子；也可显式使用数值快照。未知版本不读计数，没有有效样本时不判失效。")
	line("- 不读取账号、密码、聊天、网络包载荷或玩家对象；不注入、不钩键、不结束游戏进程。")
	line("")
	line("事件日志：events.jsonl（逐行 JSONL）。本摘要不包含账号、密码、聊天内容或包载荷。")
	line("待确认：服务器是否在同一时间段主动断开该会话，需要服务端日志确认。")
	return b.String()
}

func boolText(value bool, yes, no string) string {
	if value {
		return yes
	}
	return no
}

func auxStateText(state AuxState) string {
	switch state {
	case AuxCountersMoving:
		return "有分支计数增长（各环节独立观察）"
	case AuxCountersNoMove:
		return "计数已取得，窗口内未见增长（不判失效）"
	case AuxHookIncomplete:
		return "辅机钩子未安装/已变化（仅事实）"
	case AuxNonValidSample:
		return "当前非有效辅机样本（不判失效）"
	case AuxHostMode:
		return "主机模式：辅机优化不适用（不判失效）"
	case AuxUnknownVersion:
		return "版本/hash/模块头未知（未读内存）"
	case AuxReadUnknown:
		return "只读计数读取失败（unknown）"
	case AuxSampleReady:
		return "已取得只读数值样本（未判定）"
	default:
		return "尚无有效辅机样本（不判失效）"
	}
}

func summaryLimitations() []string {
	return []string{
		"TCP 表查询失败记为未知，不按 0 条连接处理。",
		"连接新建、消失或归零只是本机观察事实，不能证明服务器踢人或互联网中断。",
		"客户端退出码 0 不能代表会话正常结束。",
		"客户端进程存活或本机接口正常都不能证明服务器未断开。",
		"服务器原因需要服务端同一时间段日志确认；本工具不访问服务端。",
		"辅机优化状态只来自显式只读计数；无有效样本时不写启用/正常/失效结论。",
		"挂钩状态、accepted/predicted/draws 计数都不能替代画面手感验收；draws=0 不单独判失效。",
		"固定版本白名单仅只读诊断计数、模式标志和钩子；不读取账号、密码、聊天、包载荷或玩家对象。",
	}
}
