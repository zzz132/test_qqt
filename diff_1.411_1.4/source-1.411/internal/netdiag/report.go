package netdiag

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrReportWrite is returned when no candidate output directory is writable.
var ErrReportWrite = errors.New("无法写入报告文件")

// SaveResult describes where the report files were actually written.
type SaveResult struct {
	Dir          string
	Base         string
	TXTPath      string
	JSONPath     string
	ZIPPath      string
	UsedFallback bool
	Notes        []string
}

// RenderTXT renders the player-facing Chinese text report.
func RenderTXT(report *Report) []byte {
	var buffer bytes.Buffer
	buffer.WriteString("\xEF\xBB\xBF")
	line := func(format string, args ...any) {
		fmt.Fprintf(&buffer, format+"\r\n", args...)
	}
	line("QQ堂联机诊断报告")
	line("================")
	line("工具版本：%s　　报告编号：%s", report.ToolVersion, report.RunID)
	line("源码版本：%s", report.SourceRevision)
	line("生成时间：%s", report.GeneratedAt.Format("2006-01-02 15:04:05 -07:00"))
	line("身份：%s　　阶段：%s　　（共同排查编号：%s）", report.RoleLabel, report.StageLabel, valueOr(report.CommonCode, "未填写"))
	line("启动方式：%s", launchLabel(report.Launch))
	if report.Launch.Note != "" {
		line("  %s", report.Launch.Note)
	}
	line("计划采样：%d 秒　　实际采样：%d 秒%s", report.PlannedSeconds, report.ActualSeconds, interruptedText(report.Interrupted))
	if len(report.ManualMarks) > 0 {
		line("")
		line("玩家标记的故障时间点（在工具窗口按回车记录，不截屏、不操作游戏）：")
		for index, mark := range report.ManualMarks {
			line("  %d. %s（采样第 %d 秒）", index+1, mark.Clock, mark.OffsetSeconds)
		}
	}
	line("")
	line("一、结论摘要（观测、可能原因、下一步）")
	if len(report.Conclusions) == 0 {
		line("  本次没有生成可用结论，请查看下面的原始观测项。")
	}
	for index, conclusion := range report.Conclusions {
		line("%d. %s", index+1, conclusion.Title)
		for _, observed := range conclusion.Observed {
			line("   观测：%s", observed)
		}
		if conclusion.Possible != "" {
			line("   可能原因：%s", conclusion.Possible)
		}
		for _, next := range conclusion.Next {
			line("   下一步：%s", next)
		}
	}
	line("")
	line("二、安装目录与配置（只读取白名单键，不复制原始配置）")
	line("  安装目录：已识别（路径不写入报告）")
	for _, file := range report.ConfigFiles {
		note := ""
		if file.Note != "" {
			note = "（" + file.Note + "）"
		}
		line("  %s：%s%s", file.File, FileStatusLabel(file.Status), note)
	}
	for _, note := range report.ConfigNotes {
		line("  提示：%s", note.Text)
	}
	line("")
	line("三、配置的服务器端点")
	if len(report.Endpoints) == 0 {
		line("  未识别到端点。")
	}
	for _, endpoint := range report.Endpoints {
		probe := "主动 TCP 测试"
		if !endpoint.Probed {
			probe = "未主动测试"
		}
		line("  [%s] %s %s 端口 %d（%s，%s）%s", TierLabel(endpoint.Tier), endpoint.Label, endpoint.Target, endpoint.Port, endpoint.Proto, probe, suffixNote(endpoint.ProbeNote))
	}
	if len(report.DNS) > 0 {
		line("")
		line("四、域名解析")
		for _, dns := range report.DNS {
			addresses := "无地址"
			if len(dns.Addresses) > 0 {
				addresses = strings.Join(dns.Addresses, "、")
			}
			line("  %s：%s，%s", dns.Host, dnsStatusLabel(dns.Status), addresses)
		}
	}
	line("")
	line("五、TCP 连接测试（连接后立即关闭，不发送账号或认证数据）")
	if len(report.Probes) == 0 {
		line("  没有完成任何 TCP 连接尝试。")
	}
	for _, observation := range report.Probes {
		for _, attempt := range observation.Attempts {
			line("  第 %d 轮（第 %d 秒）%s %s:%d — 第 %d 次：%d ms，%s", observation.Round+1, observation.OffsetSeconds, observation.Endpoint, observation.Target, observation.Port, attempt.Number, attempt.Milliseconds, ProbeCategoryLabel(attempt.Category))
		}
	}
	line("")
	line("六、游戏进程观察（仅操作系统连接表，不注入、不读写内存、不抓包）")
	switch report.Process.Status {
	case ProcessObserved:
		line("  结果：已观察到本安装目录下的客户端")
	case ProcessNotObserved:
		line("  结果：采样期间未观察到（不代表零连接或正常）")
	default:
		line("  结果：未知（枚举失败）")
	}
	if report.Process.Note != "" {
		line("  说明：%s", report.Process.Note)
	}
	for _, instance := range report.Process.Instances {
		creation := "创建时间不可用"
		if instance.CreationTracked {
			creation = "创建时间已记录"
		}
		line("  实例 %s：PID %d，%s，轮次 %d-%d，共 %d 次", instance.Instance, instance.PID, creation, instance.FirstRound, instance.LastRound, instance.Samples)
	}
	if len(report.Process.TCP) > 0 {
		line("  TCP：")
		for _, row := range report.Process.TCP {
			line("    实例 %s 本地 %s:%d → %s:%d　%s（轮次 %d-%d，共 %d 次）", row.Instance, row.LocalAddress, row.LocalPort, row.RemoteAddress, row.RemotePort, row.StateLabel, row.FirstRound, row.LastRound, row.Samples)
		}
	}
	if len(report.Process.UDP) > 0 {
		line("  UDP 绑定（只证明绑定，不证明能收发）：")
		for _, row := range report.Process.UDP {
			line("    实例 %s 本地 %s:%d（轮次 %d-%d，共 %d 次）", row.Instance, row.LocalAddress, row.LocalPort, row.FirstRound, row.LastRound, row.Samples)
		}
	}
	line("")
	line("七、UDP 与游戏内接收")
	for _, native := range report.NativeReceive {
		line("  接收观察 PID %d：%s；有效样本 %d，可见时间跨度 %d ms", native.TargetPID, nativeStatusLabel(native.Status), native.EffectiveSamples, native.ObserverSpanMs)
		for _, failure := range native.HelperFailures {
			line("    通道状态=%s，读取阶段=%s，Windows错误=%d", failure.Status, failure.ReaderOpenStage, failure.Win32Error)
		}
		for _, socket := range native.Sockets {
			if socket.ComparableDeltas == 0 {
				continue
			}
			delta := socket.KnownDeltaTotals
			line("    %s：比较区间 %d 个，底层成功返回 +%d、失败 +%d、游戏数据返回 +%d、拒绝 +%d、解压 +%d、控制消耗 +%d", socket.SocketTag, socket.ComparableDeltas, delta.RawSucceeded, delta.RawFailed, delta.Type2Returned, delta.Rejected, delta.Decompressed, delta.ControlConsumed)
			if socket.LowerBound {
				line("      不完整观察：以上正增量仅是下界。")
			}
			if socket.Latest.RawLast.Known {
				line("      最近底层返回=%d，Winsock错误=%d（10035为非阻塞暂时无数据，不等于丢包）。", socket.Latest.RawLast.Result, socket.Latest.RawLast.WSAError)
			}
		}
	}
	line("  接收统计是调用次数，不是字节数；零值或计数缺失都不能证明对方未发包。游戏逻辑应用指定玩家数据仍未验证。")
	line("  远程 UDP：%s。%s", udpStatusLabel(report.UDP.RemoteStatus), report.UDP.RemoteNote)
	line("  本机回环：%s%s。%s", udpStatusLabel(report.UDP.LoopbackStatus), loopbackTime(report.UDP.LoopbackMS), report.UDP.LoopbackNote)
	line("  说明：如果症状是“游戏内接收不到别人的包”，上面的 TCP 测试成功并不代表接收正常；UDP 绑定也不能证明收到数据。")
	line("")
	line("八、系统与安全摘要")
	system := report.System
	line("  系统：%s（Build %s，%s）；系统摘要状态：%s", valueOr(system.OSVersion, "未知"), valueOr(system.OSBuild, "未知"), valueOr(system.Arch, "未知"), systemStatusLabel(system.Status))
	if system.StatusNote != "" {
		line("  说明：%s", system.StatusNote)
	}
	if system.Adapters != nil {
		line("  网卡：总数 %d，已启用 %d，含 IPv4 %d，无线 %s，VPN/隧道 %s", system.Adapters.Total, system.Adapters.Up, system.Adapters.IPv4, countOrUnknown(system.Adapters.Wireless), countOrUnknown(system.Adapters.VPN))
	} else {
		line("  网卡：未知")
	}
	line("  默认路由：%s；系统代理：%s；PAC：%s；代理服务器：%s", boolLabel(system.DefaultRoute), boolLabel(system.ProxyEnabled), boolLabel(system.ProxyPAC), boolLabel(system.ProxyServerSet))
	line("  （不导出代理地址、PAC 原文或完整网卡描述）")
	if system.Firewall != nil {
		for _, profile := range system.Firewall.Profiles {
			line("  防火墙配置 %s：启用=%s，默认入站=%s，默认出站=%s", profile.Name, yesNo(profile.Enabled), valueOr(profile.DefaultInbound, "未知"), valueOr(profile.DefaultOutbound, "未知"))
		}
		firewall := system.Firewall
		switch firewall.RuleQuery {
		case "ok":
			if firewall.RuleCount == 0 {
				line("  精确匹配本安装组件的防火墙规则：查询成功，未找到（不代表被拦截）")
			} else {
				line("  精确匹配规则：共 %d 条（允许 %d，阻止 %d，其中启用中的阻止 %d）", firewall.RuleCount, firewall.AllowRules, firewall.BlockRules, firewall.BlockRulesEnabled)
			}
		case "partial":
			line("  精确匹配规则：查询不完整（%s），已找到 %d 条（允许 %d，阻止 %d，启用中的阻止 %d）；不能据此判断没有规则。", ruleReasonLabel(firewall.RuleReason), firewall.RuleCount, firewall.AllowRules, firewall.BlockRules, firewall.BlockRulesEnabled)
		default:
			line("  精确匹配规则：未知（%s，查询状态 %s），不能据此判断没有规则。", ruleReasonLabel(firewall.RuleReason), valueOr(firewall.RuleQuery, "unavailable"))
		}
		for _, rule := range firewall.MatchingRules {
			line("  匹配规则明细：%s 方向=%s 动作=%s 配置=%s 启用=%s", rule.Component, rule.Direction, rule.Action, rule.Profile, yesNo(rule.Enabled))
		}
	} else {
		line("  防火墙：未知（查询失败或不可用，不代表没有规则）")
	}
	if system.AV != nil {
		products := "未登记"
		if len(system.AV.Products) > 0 {
			products = strings.Join(system.AV.Products, "、")
		}
		line("  防护软件：%s；Defender 实时保护：%s；状态：%s", products, boolLabel(system.AV.DefenderRealtime), system.AV.Status)
	} else {
		line("  防护软件：未知")
	}
	for _, note := range system.Notes {
		line("  提示：%s", note)
	}
	line("")
	line("九、模块指纹（仅供双方比对，不同版本不直接等于外挂）")
	for _, module := range report.Modules {
		if module.Status == ModuleOK {
			line("  %s（%s）：%d 字节，SHA256 %s", module.Component, module.RelativePath, module.Size, module.SHA256)
		} else {
			line("  %s（%s）：%s", module.Component, module.RelativePath, ModuleStatusLabel(module.Status))
		}
	}
	line("")
	line("十、尚未验证的项目")
	for _, item := range report.Unverified {
		line("  - %s", item)
	}
	line("")
	line("十一、隐私与使用说明")
	line("  %s", report.Privacy)
	line("  本报告不是修复器；不会自动上传，也不需要关闭防火墙或杀毒软件。")
	return buffer.Bytes()
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func launchLabel(launch LaunchEvidence) string {
	if launch.Mode == "diagnostic" {
		if launch.Started {
			return "诊断启动（仅子进程设置 QQT_SOCKET_OBSERVE=1）"
		}
		return "诊断启动未完成"
	}
	return "普通启动/外部启动（未设置观察变量）"
}

func interruptedText(interrupted bool) string {
	if interrupted {
		return "（采样被提前结束）"
	}
	return ""
}

func suffixNote(note string) string {
	if strings.TrimSpace(note) == "" {
		return ""
	}
	return "；" + note
}

func ruleReasonLabel(reason string) string {
	switch reason {
	case "query_failed":
		return "权限或防火墙服务查询失败"
	case "truncated":
		return "规则较多，明细被截断"
	case "profiles_unavailable":
		return "防火墙配置查询失败"
	case "component_missing":
		return "未找到客户端程序，未查询"
	case "no_status":
		return "脚本未返回状态"
	default:
		return valueOr(reason, "原因未知")
	}
}

func dnsStatusLabel(status string) string {
	switch status {
	case DNSLiteral:
		return "IPv4 直连，无需解析"
	case DNSOK:
		return "解析成功"
	case "dns_error":
		return "解析失败"
	case "timeout":
		return "解析超时"
	case "no_ipv4":
		return "没有 IPv4 结果"
	case DNSSkipped:
		return "未查询"
	default:
		return "解析异常"
	}
}

func udpStatusLabel(status string) string {
	switch status {
	case "ok":
		return "正常"
	case "failed":
		return "失败"
	case "timeout":
		return "超时"
	case "unavailable":
		return "不可用"
	default:
		return "未知"
	}
}

func loopbackTime(milliseconds int64) string {
	if milliseconds <= 0 {
		return ""
	}
	return fmt.Sprintf("（%d ms）", milliseconds)
}

func systemStatusLabel(status string) string {
	switch status {
	case "ok":
		return "已取得"
	case "partial":
		return "部分取得"
	default:
		return "未知"
	}
}

func countOrUnknown(value int) string {
	if value < 0 {
		return "未知"
	}
	return fmt.Sprintf("%d", value)
}

func boolLabel(value *bool) string {
	if value == nil {
		return "未知"
	}
	return yesNo(*value)
}

func yesNo(value bool) string {
	if value {
		return "是"
	}
	return "否"
}

// RenderJSON renders the JSON report. It is not BOM-prefixed so that parsers
// accept it directly.
func RenderJSON(report *Report) ([]byte, error) {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// ScrubSecrets removes known local identifiers from rendered bytes as a defense
// in depth. Only path-like values are replaced so that a short user name can
// never corrupt SHA256 hex strings or structural keys; reports are assembled
// from whitelisted fields already.
func ScrubSecrets(data []byte, secrets []string) []byte {
	for _, secret := range secrets {
		secret = strings.TrimSpace(secret)
		if len(secret) < 3 {
			continue
		}
		if !strings.ContainsAny(secret, `\/:`) {
			continue
		}
		data = bytes.ReplaceAll(data, []byte(secret), []byte("[已隐去]"))
		jsonEncoded, err := json.Marshal(secret)
		if err == nil && len(jsonEncoded) > 2 {
			inner := jsonEncoded[1 : len(jsonEncoded)-1]
			if len(inner) >= 3 {
				data = bytes.ReplaceAll(data, inner, []byte("[已隐去]"))
			}
		}
	}
	return data
}

// ValidateJSON verifies that scrubbed JSON is still parseable.
func ValidateJSON(data []byte) error {
	var probe any
	return json.Unmarshal(data, &probe)
}

func buildZIP(names []string, contents [][]byte, modified time.Time) ([]byte, error) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for index, name := range names {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetModTime(modified)
		file, err := writer.CreateHeader(header)
		if err != nil {
			_ = writer.Close()
			return nil, err
		}
		if _, err := file.Write(contents[index]); err != nil {
			_ = writer.Close()
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func randomSuffix() string {
	var raw [3]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	}
	return hex.EncodeToString(raw[:])
}

// SaveReport writes TXT, JSON and ZIP without ever overwriting an existing
// report. It falls back through the provided directories in order.
func SaveReport(report *Report, txt, jsonData []byte, dirs []string, now time.Time, suffix func() string) (SaveResult, error) {
	if suffix == nil {
		suffix = randomSuffix
	}
	var notes []string
	seen := make(map[string]bool)
	var candidates []string
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		key := strings.ToLower(filepath.Clean(abs))
		if seen[key] {
			continue
		}
		seen[key] = true
		candidates = append(candidates, abs)
	}
	if len(candidates) == 0 {
		return SaveResult{}, ErrReportWrite
	}
	for index, dir := range candidates {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			notes = append(notes, fmt.Sprintf("输出目录不可用（第 %d 个候选）", index+1))
			continue
		}
		result, err := writeReportFiles(report, txt, jsonData, dir, now, suffix)
		if err == nil {
			result.UsedFallback = index > 0
			result.Notes = notes
			return result, nil
		}
		notes = append(notes, fmt.Sprintf("写入第 %d 个候选目录失败", index+1))
	}
	return SaveResult{Notes: notes}, ErrReportWrite
}

func writeReportFiles(report *Report, txt, jsonData []byte, dir string, now time.Time, suffix func() string) (SaveResult, error) {
	for attempt := 0; attempt < 8; attempt++ {
		random := suffix()
		if len(random) < 4 {
			random = (random + randomSuffix())[:6]
		}
		base := fmt.Sprintf("qqt-netdiag_%s_%s", now.Format("20060102-150405"), random)
		txtPath := filepath.Join(dir, base+".txt")
		jsonPath := filepath.Join(dir, base+".json")
		zipPath := filepath.Join(dir, base+".zip")
		if pathExists(txtPath) || pathExists(jsonPath) || pathExists(zipPath) {
			continue
		}
		txtFile, err := os.OpenFile(txtPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			return SaveResult{}, err
		}
		_, writeErr := txtFile.Write(txt)
		closeErr := txtFile.Close()
		if writeErr != nil || closeErr != nil {
			_ = os.Remove(txtPath)
			return SaveResult{}, errors.New("text report write failed")
		}
		jsonFile, err := os.OpenFile(jsonPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			_ = os.Remove(txtPath)
			if os.IsExist(err) {
				continue
			}
			return SaveResult{}, err
		}
		_, writeErr = jsonFile.Write(jsonData)
		closeErr = jsonFile.Close()
		if writeErr != nil || closeErr != nil {
			_ = os.Remove(txtPath)
			_ = os.Remove(jsonPath)
			return SaveResult{}, errors.New("json report write failed")
		}
		zipBytes, err := buildZIP([]string{base + ".txt", base + ".json"}, [][]byte{txt, jsonData}, now)
		if err != nil {
			_ = os.Remove(txtPath)
			_ = os.Remove(jsonPath)
			return SaveResult{}, err
		}
		zipFile, err := os.OpenFile(zipPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			_ = os.Remove(txtPath)
			_ = os.Remove(jsonPath)
			if os.IsExist(err) {
				continue
			}
			return SaveResult{}, err
		}
		_, writeErr = zipFile.Write(zipBytes)
		closeErr = zipFile.Close()
		if writeErr != nil || closeErr != nil {
			_ = os.Remove(txtPath)
			_ = os.Remove(jsonPath)
			_ = os.Remove(zipPath)
			return SaveResult{}, errors.New("zip report write failed")
		}
		return SaveResult{
			Dir: dir, Base: base,
			TXTPath: txtPath, JSONPath: jsonPath, ZIPPath: zipPath,
		}, nil
	}
	return SaveResult{}, errors.New("report name collision")
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// DefaultOutputDirs returns the standard fallback chain for report output.
func DefaultOutputDirs(exePath, outFlag string) []string {
	var dirs []string
	if strings.TrimSpace(outFlag) != "" {
		dirs = append(dirs, outFlag)
	}
	if exePath != "" {
		dirs = append(dirs, filepath.Dir(exePath))
	}
	if cwd, err := os.Getwd(); err == nil {
		dirs = append(dirs, cwd)
	}
	if cache, err := os.UserCacheDir(); err == nil {
		dirs = append(dirs, filepath.Join(cache, "QQTangNetDiag", "reports"))
	}
	if temp := os.TempDir(); temp != "" {
		dirs = append(dirs, filepath.Join(temp, "QQTangNetDiag-reports"))
	}
	return dirs
}
