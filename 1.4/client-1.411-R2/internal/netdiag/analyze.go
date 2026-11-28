package netdiag

import (
	"fmt"
	"sort"
	"strings"
)

type probeAggregate struct {
	label  string
	target string
	port   int
	tier   string
	total  int
	counts map[string]int
	minMS  int64
	maxMS  int64
}

func aggregateProbes(report *Report) []probeAggregate {
	tierByEndpoint := make(map[string]string)
	for _, endpoint := range report.Endpoints {
		tierByEndpoint[endpoint.Label] = endpoint.Tier
	}
	index := make(map[string]*probeAggregate)
	var order []string
	for _, observation := range report.Probes {
		key := observation.Endpoint + "|" + observation.Target + fmt.Sprintf("|%d", observation.Port)
		aggregate, ok := index[key]
		if !ok {
			aggregate = &probeAggregate{
				label:  observation.Endpoint,
				target: observation.Target,
				port:   observation.Port,
				tier:   tierByEndpoint[observation.Endpoint],
				counts: make(map[string]int),
			}
			index[key] = aggregate
			order = append(order, key)
		}
		for _, attempt := range observation.Attempts {
			aggregate.total++
			aggregate.counts[attempt.Category]++
			if attempt.Category == ProbeOK {
				if aggregate.minMS == 0 || attempt.Milliseconds < aggregate.minMS {
					aggregate.minMS = attempt.Milliseconds
				}
				if attempt.Milliseconds > aggregate.maxMS {
					aggregate.maxMS = attempt.Milliseconds
				}
			}
		}
	}
	result := make([]probeAggregate, 0, len(order))
	for _, key := range order {
		result = append(result, *index[key])
	}
	return result
}

func outcomeText(aggregate probeAggregate) string {
	var parts []string
	order := []string{ProbeOK, ProbeRefused, ProbeTimeout, ProbeUnreachable, ProbeReset, ProbeDNS, ProbeOther}
	for _, category := range order {
		if count := aggregate.counts[category]; count > 0 {
			parts = append(parts, fmt.Sprintf("%s %d 次", ProbeCategoryLabel(category), count))
		}
	}
	text := fmt.Sprintf("%s %s:%d — 共 %d 次：%s", aggregate.label, aggregate.target, aggregate.port, aggregate.total, strings.Join(parts, "、"))
	if aggregate.counts[ProbeOK] > 0 {
		text += fmt.Sprintf("；成功耗时 %d-%d ms", aggregate.minMS, aggregate.maxMS)
	}
	return text
}

// BuildConclusions derives cautious, evidence-linked interpretations. It never
// upgrades observations to "all clear".
func BuildConclusions(report *Report) []Conclusion {
	var conclusions []Conclusion

	if report.Stage == string(StageReceive) {
		observed := []string{"本次选择的阶段是：游戏内接收不到别人的数据。"}
		if len(report.ManualMarks) > 0 {
			var marks []string
			for _, mark := range report.ManualMarks {
				marks = append(marks, mark.Clock+"（采样第 "+fmt.Sprint(mark.OffsetSeconds)+" 秒）")
			}
			observed = append(observed, "玩家标记了故障时间点："+strings.Join(marks, "、"))
		}
		observed = append(observed, "TCP 连接测试只描述到配置服务器的 TCP 端口，不能说明游戏内是否能收到远端数据；UDP 绑定也只是前置证据。")
		conclusions = append(conclusions, Conclusion{
			Title:    "症状：游戏内接收不到别人的数据",
			Observed: observed,
			Possible: "可能是远端数据没有到达本机（UDP 入站被拦截、房主侧未发出或单向链路），也可能是房间或游戏同步问题；仅凭本机观察无法区分。",
			Next: []string{
				"让房主和加入方在同一时间各运行本工具，并在故障刚发生时切回工具窗口按回车标记时间点。",
				"记录是只有你看不到别人，还是所有人都看不到你；换一个网络（例如手机热点）复测并保留两份报告。",
			},
		})
	}

	conclusions = append(conclusions, nativeConclusions(report.NativeReceive)...)
	var configProblems []string
	for _, file := range report.ConfigFiles {
		if file.Status != FileOK {
			configProblems = append(configProblems, file.File+"："+FileStatusLabel(file.Status))
		}
	}
	if len(configProblems) > 0 {
		conclusions = append(conclusions, Conclusion{
			Title:    "安装目录中的白名单配置读取不完整",
			Observed: configProblems,
			Possible: "安装目录不完整、客户端文件被移动/覆盖，或客户端版本与预期不同。",
			Next: []string{
				"确认选择的是 QQTang-Client.exe 所在目录，并重新运行启动器完成一次修复或更新。",
				"若使用压缩包客户端，请先完整解压，不要在压缩包内直接运行。",
			},
		})
	}

	var warnings, notices []string
	for _, note := range report.ConfigNotes {
		switch note.Severity {
		case SeverityWarn:
			warnings = append(warnings, note.Text)
		case SeverityNotice:
			notices = append(notices, note.Text)
		}
	}
	if len(warnings) > 0 {
		conclusions = append(conclusions, Conclusion{
			Title:    "配置中存在问题或缺少可测试目标",
			Observed: warnings,
			Possible: "客户端配置不完整，导致无法确认要连接哪台服务器。",
			Next:     []string{"重新运行启动器让配置匹配当前服务器后再测；必要时重新安装客户端。"},
		})
	}
	if len(notices) > 0 {
		conclusions = append(conclusions, Conclusion{
			Title:    "部分配置只能给出“可能错配”提示",
			Observed: notices,
			Possible: "多服务器、多线路、域名与 IPv4 混用都可能造成地址条目不同；未取得解析结果时无法比较。",
			Next:     []string{"让房主用相同排查编号运行本工具，比较双方报告中的地址关系，不要只凭这一项判断故障。"},
		})
	}

	var dnsFailures []string
	for _, dns := range report.DNS {
		if dns.Status == "dns_error" || dns.Status == "timeout" || dns.Status == "error" || dns.Status == "no_ipv4" {
			dnsFailures = append(dnsFailures, dns.Host+"：解析失败（"+dns.Status+"）")
		}
	}
	if len(dnsFailures) > 0 {
		conclusions = append(conclusions, Conclusion{
			Title:    "服务器域名没有取得 IPv4 解析结果",
			Observed: dnsFailures,
			Possible: "本机 DNS、代理/VPN、hosts 文件或网络出口异常；也可能是域名已变更。",
			Next: []string{
				"暂时关闭或切换代理/VPN 后重试（只做对比，不必长期关闭）。",
				"记录同一排查编号，让房主运行本工具并比对配置目标。",
			},
		})
	}

	aggregates := aggregateProbes(report)
	var core, optional []probeAggregate
	for _, aggregate := range aggregates {
		if aggregate.tier == TierOptional {
			optional = append(optional, aggregate)
		} else {
			core = append(core, aggregate)
		}
	}
	if len(core) == 0 {
		if len(report.Endpoints) > 0 {
			conclusions = append(conclusions, Conclusion{
				Title:    "没有完成核心 TCP 连接测试",
				Observed: []string{"配置中没有可用的 TCP 目标，或域名未解析成功。"},
				Possible: "配置缺失/无效，或 DNS 未取得地址。",
				Next:     []string{"先处理配置读取或域名解析问题，再重新采样。"},
			})
		}
	} else {
		var observed []string
		anyOK, anyRefused, anyTimeout, anyUnreachable, anyFail := false, false, false, false, false
		unstableEndpoint := false
		for index, aggregate := range core {
			if aggregate.counts[ProbeOK] > 0 && aggregate.counts[ProbeOK] < aggregate.total {
				unstableEndpoint = true
			}
			if index < 4 {
				observed = append(observed, outcomeText(aggregate))
			}
			for category, count := range aggregate.counts {
				if count == 0 {
					continue
				}
				switch category {
				case ProbeOK:
					anyOK = true
				case ProbeRefused:
					anyRefused = true
					anyFail = true
				case ProbeTimeout:
					anyTimeout = true
					anyFail = true
				case ProbeUnreachable:
					anyUnreachable = true
					anyFail = true
				default:
					anyFail = true
				}
			}
		}
		conclusion := Conclusion{Title: "核心 TCP 连接结果", Observed: observed}
		switch {
		case anyOK && !anyFail:
			conclusion.Possible = "配置目标的核心 TCP 端口有服务响应，只说明该端口可达；不能证明房间加入、UDP 同步或双方网络兼容性。"
			conclusion.Next = []string{
				"继续让房主与加入方用同一排查编号各运行一次本工具，比对目标地址、端口和指纹。",
				"保留房间内失败现象；本工具不会操作游戏，也不修改任何设置。",
			}
		case anyOK && anyFail:
			conclusion.Possible = "不同配置端点的连接结果不同；某个端口开放、另一个端口关闭，不表示同一连接发生了间歇故障。需先核对失败端口的用途和服务状态。"
			if unstableEndpoint {
				conclusion.Possible = "同一端点在本次窗口中既有成功也有失败，可能存在间歇连接异常、限流或中间设备拦截，需结合双方报告继续定位。"
			}
			conclusion.Next = []string{"换一个网络（例如手机热点）复测并保留两份报告；让房主运行同工具对照。"}
		case !anyOK && anyRefused && !anyTimeout && !anyUnreachable:
			conclusion.Possible = "目标主机给出明确拒绝（RST）：常见于服务未启动、端口未开放，或目标地址/端口与当前服务器不一致。"
			conclusion.Next = []string{"确认启动器已指向当前服务器并重新打开房间；让房主用相同排查编号运行本工具。"}
		case !anyOK && anyTimeout && !anyRefused && !anyUnreachable:
			conclusion.Possible = "连接没有任何回应：常见于目标离线、路由或 VPN 不通、防火墙丢包，或地址填写错误。"
			conclusion.Next = []string{"检查本机默认路由和代理/VPN 状态；换网络复测；不要关闭防火墙或杀毒软件。"}
		case !anyOK && anyUnreachable:
			conclusion.Possible = "系统报告网络不可达：优先检查本机网络连接、VPN/代理与目标网段。"
			conclusion.Next = []string{"恢复默认网络出口后重测；让房主运行同工具，确认目标服务器仍在运行。"}
		default:
			conclusion.Possible = "连接尝试未能完成，且错误类别不一致；单次现象不足以定位原因。"
			conclusion.Next = []string{"重新采样一次并保留两份报告；让房主与加入方使用同一排查编号。"}
		}
		conclusions = append(conclusions, conclusion)
	}
	if len(optional) > 0 {
		var failed []string
		for _, aggregate := range optional {
			if aggregate.counts[ProbeOK] == 0 && aggregate.total > 0 {
				failed = append(failed, outcomeText(aggregate))
			}
		}
		if len(failed) > 0 {
			conclusions = append(conclusions, Conclusion{
				Title:    "辅助端口未连通（不等于不能联机）",
				Observed: failed,
				Possible: "认证/网页等辅助服务可能独立部署或未对外开放，这类端口失败很常见。",
				Next:     []string{"以核心通道和双方报告为准，不要仅因辅助端口失败判断无法联机。"},
			})
		}
	}

	switch report.Process.Status {
	case ProcessUnavailable:
		conclusions = append(conclusions, Conclusion{
			Title:    "未取得游戏进程连接状态",
			Observed: []string{"进程或连接表枚举失败，相关项目按未知处理。"},
			Possible: "系统接口暂不可用，或权限受限。",
			Next:     []string{"重新运行本工具；若持续失败，请保留报告并说明现象。"},
		})
	case ProcessNotObserved:
		conclusions = append(conclusions, Conclusion{
			Title:    "采样期间没有观察到本安装目录下的 Client.exe",
			Observed: []string{"未观察到游戏进程，被动连接采样为“未观察”，不代表零流量或网络正常。"},
			Possible: "采样时客户端未启动、已退出，或选择错了安装目录。",
			Next:     []string{"先启动客户端并进入房间，再重新运行本工具采样。"},
		})
	case ProcessObserved:
		var observed []string
		observed = append(observed, fmt.Sprintf("观察到 %d 个客户端实例，TCP 连接记录 %d 条，UDP 绑定记录 %d 条。", len(report.Process.Instances), len(report.Process.TCP), len(report.Process.UDP)))
		if report.Process.Restarted {
			observed = append(observed, "采样期间客户端进程集合发生变化（可能重启）；实例已按 PID 与创建时间分开记录。")
		}
		boundUDP := false
		for _, row := range report.Process.UDP {
			for _, endpoint := range report.Endpoints {
				if endpoint.Proto == "udp" && row.LocalPort == endpoint.Port {
					boundUDP = true
				}
			}
		}
		if boundUDP {
			observed = append(observed, "客户端已绑定配置中的 UDP 端口；这只证明绑定，不证明能收发或能连上房主。")
		}
		conclusions = append(conclusions, Conclusion{
			Title:    "本机游戏进程的连接状态",
			Observed: observed,
			Possible: "以上只来自本机系统连接表；不包含游戏内状态、房间状态或收发包内容。",
			Next: []string{
				"把本报告与房主报告按同一排查编号对照，比较目标地址和端口关系。",
				"如需继续定位，记录失败发生的时间点后重新采样一次。",
			},
		})
	}

	if report.System.Firewall != nil {
		firewall := report.System.Firewall
		enabled := 0
		for _, profile := range firewall.Profiles {
			if profile.Enabled {
				enabled++
			}
		}
		if firewall.BlockRulesEnabled > 0 {
			conclusions = append(conclusions, Conclusion{
				Title:    "找到启用中的、精确匹配本安装组件的防火墙阻止规则",
				Observed: []string{fmt.Sprintf("规则查询状态 %s，共 %d 条匹配（允许 %d，阻止 %d），其中启用中的阻止规则 %d 条。", firewall.RuleQuery, firewall.RuleCount, firewall.AllowRules, firewall.BlockRules, firewall.BlockRulesEnabled)},
				Possible: "这些阻止规则可能拦截游戏联网；是否实际拦截仍需结合规则方向和防护软件日志。",
				Next:     []string{"在 Windows 防火墙设置中查看这些规则的作用；不要为了排查整体关闭防火墙。"},
			})
		}
		if firewall.RuleQuery == "ok" && enabled > 0 && firewall.RuleCount == 0 {
			conclusions = append(conclusions, Conclusion{
				Title:    "防火墙已启用，查询成功且未找到精确匹配本安装组件的规则",
				Observed: []string{fmt.Sprintf("有 %d 个防火墙配置文件处于启用状态，精确匹配客户端程序的规则数为 0。", enabled)},
				Possible: "没有专门规则不一定代表被拦截；游戏可能在首次联网时弹窗询问。",
				Next:     []string{"回到游戏时留意是否有防火墙询问窗口；不要为了排查关闭防火墙或杀毒软件。"},
			})
		} else if firewall.RuleQuery != "ok" {
			conclusions = append(conclusions, Conclusion{
				Title:    "防火墙匹配规则查询不完整或未知",
				Observed: []string{fmt.Sprintf("查询状态 %s（%s），已找到 %d 条规则；相关项目按未知处理。", valueOr(firewall.RuleQuery, "unavailable"), ruleReasonLabel(firewall.RuleReason), firewall.RuleCount)},
				Possible: "权限不足、防火墙服务不可用或规则太多导致明细被截断；不能据此判断没有规则。",
				Next:     []string{"如需确认，请在 Windows 防火墙设置中手动查看客户端程序的规则；本工具不会提权。"},
			})
		}
	}
	if report.System.AV != nil && len(report.System.AV.Products) > 0 {
		conclusions = append(conclusions, Conclusion{
			Title:    "本机存在第三方或系统防护软件",
			Observed: []string{"已登记防护产品：" + strings.Join(report.System.AV.Products, "、")},
			Possible: "防护软件可能对游戏联网进行询问或拦截，但本工具没有验证，也不能代替防护软件日志。",
			Next:     []string{"如怀疑拦截，请查看防护软件自身的拦截记录；不要直接关闭防护软件。"},
		})
	}

	return conclusions
}

// BuildUnverified lists what this tool intentionally does not prove.
func BuildUnverified(report *Report) []string {
	unverified := []string{
		"远程 UDP 通断：没有已证实、无需账号的响应协议，本版不发送远程 UDP 探测包，保持未知。",
		"STUN/NAT 类型与端口映射：本版不推断，也不根据私网或共享地址段判断 NAT 类型、端口映射是否失败。",
		"游戏内握手、房间状态、道具与同步：本工具不注入、不读写游戏内存、不抓取包载荷，未验证。",
		"双方网络兼容性与房主侧状态：单方报告不能证明，需要房主与加入方使用同一排查编号各运行一次并比对。",
		"防火墙与第三方防护是否实际拦截：只读取系统摘要，未做绕过或放行测试。",
		"本工具只能定位本机观察到的现象，不能修复问题，也不会修改任何设置。",
	}
	if report.Process.Status != ProcessObserved {
		unverified = append(unverified, "游戏进程连接：本次为未观察/未知，不能当作零连接或零流量。")
	}
	unverified = append(unverified, "游戏逻辑是否应用某个指定玩家的数据、对方是否已发包、实际网络丢包率：接收计数无法单独证明，仍未验证。")
	unverified = append(unverified, "接收观察最多关联本次窗口的4个客户端实例；旧客户端、未启用通道或代数变化可能没有可用增量。")
	if len(report.ManualMarks) > 0 {
		unverified = append(unverified, "手工标记只记录时间点，不代表当时的网络状态已被抓取或复现。")
	}
	for _, dns := range report.DNS {
		if dns.Status != DNSLiteral && dns.Status != DNSOK {
			unverified = append(unverified, "域名与其它通道的地址一致性：因 "+dns.Host+" 未取得解析结果，尚未比较。")
			break
		}
	}
	return unverified
}

// NormalizeReviewOrder keeps deterministic ordering for tests and output.
func NormalizeReviewOrder(report *Report) {
	sort.SliceStable(report.ConfigNotes, func(i, j int) bool {
		return severityRank(report.ConfigNotes[i].Severity) < severityRank(report.ConfigNotes[j].Severity)
	})
}

func severityRank(severity string) int {
	switch severity {
	case SeverityWarn:
		return 0
	case SeverityNotice:
		return 1
	default:
		return 2
	}
}
