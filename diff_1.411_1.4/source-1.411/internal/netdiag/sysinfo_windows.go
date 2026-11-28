package netdiag

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	systemScriptTimeout = 25 * time.Second
	systemOutputLimit   = 64 << 10
)

const createNoWindow = 0x08000000

var (
	ntdll             = syscall.NewLazyDLL("ntdll.dll")
	procRtlGetVersion = ntdll.NewProc("RtlGetVersion")
)

type rtlOSVersionInfoW struct {
	Size         uint32
	MajorVersion uint32
	MinorVersion uint32
	BuildNumber  uint32
	PlatformID   uint32
	CSDVersion   [128]uint16
}

type psFirewallProfile struct {
	Name     string `json:"name"`
	Enabled  *bool  `json:"enabled"`
	Inbound  string `json:"inbound"`
	Outbound string `json:"outbound"`
}

type psFirewallRule struct {
	Component string `json:"component"`
	Direction string `json:"direction"`
	Action    string `json:"action"`
	Profile   string `json:"profile"`
	Enabled   *bool  `json:"enabled"`
}

type psSystem struct {
	PSOK             *bool               `json:"ps_ok"`
	AdaptersTotal    *int                `json:"adapters_total"`
	AdaptersUp       *int                `json:"adapters_up"`
	AdaptersIPv4     *int                `json:"adapters_ipv4"`
	Wireless         *int                `json:"wireless"`
	VPN              *int                `json:"vpn"`
	DefaultRoute     *bool               `json:"default_route"`
	ProxyEnabled     *bool               `json:"proxy_enabled"`
	ProxyPAC         *bool               `json:"proxy_pac"`
	ProxyServerSet   *bool               `json:"proxy_server_set"`
	FirewallProfiles []psFirewallProfile `json:"fw_profiles"`
	FirewallRules    []psFirewallRule    `json:"fw_rules"`
	FWRuleStatus     string              `json:"fw_rule_status"`
	FWRuleReason     string              `json:"fw_rule_reason"`
	FWRuleCount      *int                `json:"fw_rule_count"`
	FWAllowCount     *int                `json:"fw_allow_count"`
	FWBlockCount     *int                `json:"fw_block_count"`
	FWBlockEnabled   *int                `json:"fw_block_enabled_count"`
	AVProducts       []string            `json:"av_products"`
	DefenderRealtime *bool               `json:"defender_realtime"`
	DefenderStatus   string              `json:"defender_status"`
	PSVersion        string              `json:"ps_version"`
}

// CollectSystem gathers OS and security context. Failures degrade to unknown;
// they are never treated as "zero connections" or "no rules".
func CollectSystem(parent context.Context, rootPath string) SystemReport {
	report := SystemReport{
		Arch: archLabel(),
	}
	if version, build, ok := windowsVersion(); ok {
		report.OSVersion = version
		report.OSBuild = build
	}

	psJSON, psErr := runSystemScript(parent, rootPath)
	if psErr == nil {
		var parsed psSystem
		if err := json.Unmarshal(psJSON, &parsed); err == nil {
			applyPSSystem(&report, &parsed)
			report.Status = "ok"
		} else {
			report.StatusNote = "系统摘要输出无法解析，按未知处理。"
		}
	} else {
		report.StatusNote = "系统摘要未取得（PowerShell 不可用、超时或输出异常），相关项目按未知处理，不代表没有连接或规则。"
	}

	if report.Adapters == nil {
		if fallback := fallbackAdapters(); fallback != nil {
			report.Adapters = fallback
			report.Notes = append(report.Notes, "网卡数量来自本机系统接口；无线/ VPN 类别未知。")
		}
	}
	if report.Status == "" {
		if report.Adapters != nil || report.OSVersion != "" {
			report.Status = "partial"
		} else {
			report.Status = "unavailable"
		}
	}
	if report.OSVersion == "" {
		report.Notes = append(report.Notes, "未能读取 Windows 版本。")
	}
	return report
}

func applyPSSystem(report *SystemReport, parsed *psSystem) {
	if parsed.AdaptersTotal != nil {
		summary := &AdapterSummary{Total: *parsed.AdaptersTotal}
		if parsed.AdaptersUp != nil {
			summary.Up = *parsed.AdaptersUp
		}
		if parsed.AdaptersIPv4 != nil {
			summary.IPv4 = *parsed.AdaptersIPv4
		}
		if parsed.Wireless != nil {
			summary.Wireless = *parsed.Wireless
		}
		if parsed.VPN != nil {
			summary.VPN = *parsed.VPN
		}
		report.Adapters = summary
	}
	report.DefaultRoute = parsed.DefaultRoute
	report.ProxyEnabled = parsed.ProxyEnabled
	report.ProxyPAC = parsed.ProxyPAC
	report.ProxyServerSet = parsed.ProxyServerSet

	if len(parsed.FirewallProfiles) > 0 || parsed.FWRuleStatus != "" || parsed.FWRuleCount != nil {
		firewall := &FirewallSummary{}
		for _, profile := range parsed.FirewallProfiles {
			item := FirewallProfile{
				Name:            sanitizeToken(profile.Name, 32),
				DefaultInbound:  sanitizeToken(profile.Inbound, 32),
				DefaultOutbound: sanitizeToken(profile.Outbound, 32),
			}
			if profile.Enabled != nil {
				item.Enabled = *profile.Enabled
			}
			firewall.Profiles = append(firewall.Profiles, item)
		}
		for _, rule := range parsed.FirewallRules {
			item := FirewallRule{
				Component: sanitizeToken(rule.Component, 80),
				Direction: sanitizeToken(rule.Direction, 24),
				Action:    sanitizeToken(rule.Action, 24),
				Profile:   sanitizeToken(rule.Profile, 40),
			}
			if rule.Enabled != nil {
				item.Enabled = *rule.Enabled
			}
			firewall.MatchingRules = append(firewall.MatchingRules, item)
		}
		firewall.RuleQuery = sanitizeToken(parsed.FWRuleStatus, 16)
		if firewall.RuleQuery == "" {
			firewall.RuleQuery = "unavailable"
			firewall.RuleReason = "no_status"
		} else {
			firewall.RuleReason = sanitizeToken(parsed.FWRuleReason, 32)
		}
		if parsed.FWRuleCount != nil {
			firewall.RuleCount = *parsed.FWRuleCount
		}
		if parsed.FWAllowCount != nil {
			firewall.AllowRules = *parsed.FWAllowCount
		}
		if parsed.FWBlockCount != nil {
			firewall.BlockRules = *parsed.FWBlockCount
		}
		if parsed.FWBlockEnabled != nil {
			firewall.BlockRulesEnabled = *parsed.FWBlockEnabled
		}
		report.Firewall = firewall
	}

	av := &AVSummary{Status: sanitizeToken(parsed.DefenderStatus, 24)}
	if av.Status == "" {
		av.Status = "unavailable"
	}
	for _, product := range parsed.AVProducts {
		name := sanitizeToken(product, 64)
		if name == "" {
			continue
		}
		av.Products = append(av.Products, name)
		if len(av.Products) >= 4 {
			break
		}
	}
	av.DefenderRealtime = parsed.DefenderRealtime
	if len(av.Products) > 0 || parsed.DefenderRealtime != nil || parsed.DefenderStatus != "" {
		report.AV = av
	}
}

func sanitizeToken(value string, max int) string {
	value = strings.TrimSpace(value)
	var builder strings.Builder
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			continue
		}
		builder.WriteRune(r)
		if builder.Len() >= max {
			break
		}
	}
	return builder.String()
}

func archLabel() string {
	var info [64]byte
	kernel32.NewProc("GetNativeSystemInfo").Call(uintptr(unsafe.Pointer(&info[0])))
	switch binary.LittleEndian.Uint16(info[:2]) {
	case 9:
		return "x64（64 位系统）"
	case 12:
		return "ARM64（64 位系统）"
	case 0:
		return "x86（32 位系统）"
	}
	switch runtime.GOARCH {
	case "386":
		return "x86（32 位）"
	case "amd64":
		return "x64"
	default:
		return runtime.GOARCH
	}
}

func windowsVersion() (string, string, bool) {
	var info rtlOSVersionInfoW
	info.Size = uint32(unsafe.Sizeof(info))
	result, _, _ := procRtlGetVersion.Call(uintptr(unsafe.Pointer(&info)))
	if result != 0 {
		return "", "", false
	}
	build := strings.TrimSpace(strings.Join([]string{
		itoa(uint64(info.MajorVersion)), ".", itoa(uint64(info.MinorVersion)), ".", itoa(uint64(info.BuildNumber)),
	}, ""))
	name := "Windows NT " + itoa(uint64(info.MajorVersion)) + "." + itoa(uint64(info.MinorVersion))
	if info.MajorVersion == 10 {
		if info.BuildNumber >= 22000 {
			name = "Windows 11"
		} else {
			name = "Windows 10"
		}
	}
	return name, build, true
}

func itoa(value uint64) string {
	if value == 0 {
		return "0"
	}
	var digits [20]byte
	position := len(digits)
	for value > 0 {
		position--
		digits[position] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[position:])
}

func fallbackAdapters() *AdapterSummary {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	summary := &AdapterSummary{Total: len(interfaces), Wireless: -1, VPN: -1}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp != 0 {
			summary.Up++
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			ipnet, ok := address.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil || ipnet.IP.IsLoopback() {
				continue
			}
			summary.IPv4++
			break
		}
	}
	return summary
}

func runSystemScript(parent context.Context, rootPath string) ([]byte, error) {
	executable, err := exec.LookPath("powershell.exe")
	if err != nil {
		return nil, err
	}
	scriptFile, err := os.CreateTemp("", "qqt-netdiag-system-*.ps1")
	if err != nil {
		return nil, err
	}
	scriptPath := scriptFile.Name()
	defer os.Remove(scriptPath)
	if _, err := io.WriteString(scriptFile, systemScript); err != nil {
		_ = scriptFile.Close()
		return nil, err
	}
	if err := scriptFile.Close(); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(parent, systemScriptTimeout)
	defer cancel()
	output := &limitedBuffer{limit: systemOutputLimit}
	command := exec.CommandContext(ctx, executable,
		"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-WindowStyle", "Hidden", "-File", scriptPath,
	)
	command.Env = append(os.Environ(), "QQT_NETDIAG_ROOT="+rootPath)
	command.Stdout = output
	command.Stderr = io.Discard
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	command.WaitDelay = 2 * time.Second
	if err := command.Run(); err != nil {
		if output.overflow {
			return nil, errors.New("system script output limit exceeded")
		}
		return nil, err
	}
	if output.overflow {
		return nil, errors.New("system script output limit exceeded")
	}
	data := bytes.TrimSpace(output.buffer.Bytes())
	if len(data) == 0 {
		return nil, errors.New("empty system script output")
	}
	return data, nil
}

type limitedBuffer struct {
	buffer   bytes.Buffer
	limit    int
	overflow bool
}

func (writer *limitedBuffer) Write(data []byte) (int, error) {
	if writer.buffer.Len()+len(data) > writer.limit {
		writer.overflow = true
		return 0, errors.New("output limit exceeded")
	}
	return writer.buffer.Write(data)
}

// systemScript is a fixed PowerShell script. The install root is passed via an
// environment variable; no user input is interpolated into the script text.
// Output contains only aggregate values and exact firewall rule summaries.
const systemScript = `
$ErrorActionPreference = 'SilentlyContinue'
$ProgressPreference = 'SilentlyContinue'
$WarningPreference = 'SilentlyContinue'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$root = $env:QQT_NETDIAG_ROOT
$out = [ordered]@{ ps_ok = $true }
try {
  $adapters = @(Get-NetAdapter -ErrorAction Stop)
  $out.adapters_total = $adapters.Count
  $out.adapters_up = @($adapters | Where-Object { $_.Status -eq 'Up' }).Count
  $out.wireless = @($adapters | Where-Object { $_.PhysicalMediaType -eq 'Native 802.11' -or $_.InterfaceDescription -match 'Wi-Fi|Wireless|WLAN' }).Count
  $out.vpn = @($adapters | Where-Object { $_.InterfaceDescription -match 'VPN|TAP|WireGuard|Wintun|PPP' }).Count
} catch { }
try {
  $out.adapters_ipv4 = @(Get-NetIPAddress -AddressFamily IPv4 -ErrorAction Stop | Where-Object { $_.IPAddress -ne '127.0.0.1' }).Count
} catch { }
try {
  $out.default_route = (@(Get-NetRoute -DestinationPrefix '0.0.0.0/0' -ErrorAction Stop).Count -gt 0)
} catch { }
try {
  $settings = Get-ItemProperty -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings' -ErrorAction Stop
  $out.proxy_enabled = [bool]$settings.ProxyEnable
  $out.proxy_pac = -not [string]::IsNullOrWhiteSpace([string]$settings.AutoConfigURL)
  $out.proxy_server_set = -not [string]::IsNullOrWhiteSpace([string]$settings.ProxyServer)
} catch { }
$profiles = @()
$profilesOK = $false
try {
  foreach ($profile in @(Get-NetFirewallProfile -ErrorAction Stop)) {
    $profiles += [ordered]@{ name = [string]$profile.Name; enabled = [bool]$profile.Enabled; inbound = [string]$profile.DefaultInboundAction; outbound = [string]$profile.DefaultOutboundAction }
  }
  $profilesOK = $true
} catch { }
$out.fw_profiles = $profiles
$rules = @()
$ruleCount = 0
$allowCount = 0
$blockCount = 0
$blockEnabledCount = 0
$ruleStatus = 'ok'
$ruleReason = ''
$componentFound = $false
$queryFailed = $false
foreach ($relative in @('QQTang-Client.exe', 'Client.exe', 'runtime\client-patched\Client.exe')) {
  $full = Join-Path $root $relative
  if (-not (Test-Path -LiteralPath $full -PathType Leaf)) { continue }
  $componentFound = $true
  try {
    $filters = @(Get-NetFirewallApplicationFilter -Program $full -ErrorAction Stop)
  } catch {
    $queryFailed = $true
    continue
  }
  foreach ($filter in $filters) {
    try {
      $matched = @(Get-NetFirewallRule -AssociatedNetFirewallApplicationFilter $filter -ErrorAction Stop)
    } catch {
      $queryFailed = $true
      continue
    }
    foreach ($rule in $matched) {
      $ruleCount++
      $action = [string]$rule.Action
      $enabled = [bool]$rule.Enabled
      if ($action -eq 'Allow') { $allowCount++ }
      elseif ($action -eq 'Block') {
        $blockCount++
        if ($enabled) { $blockEnabledCount++ }
      }
      $rules += [ordered]@{ component = $relative; direction = [string]$rule.Direction; action = $action; profile = [string]$rule.Profile; enabled = $enabled }
    }
  }
}
if (-not $componentFound) {
  $ruleStatus = 'unavailable'
  $ruleReason = 'component_missing'
} elseif ($queryFailed) {
  $ruleStatus = 'partial'
  $ruleReason = 'query_failed'
} elseif ($ruleCount -gt $rules.Count) {
  $ruleStatus = 'partial'
  $ruleReason = 'truncated'
}
if (-not $profilesOK -and $ruleStatus -eq 'ok') {
  $ruleStatus = 'partial'
  $ruleReason = 'profiles_unavailable'
}
$rules = @($rules | Sort-Object -Property @{ Expression = { if ($_.action -eq 'Block') { 0 } elseif ($_.action -eq 'Allow') { 1 } else { 2 } } })
$rules = @($rules | Select-Object -First 12)
$out.fw_rules = $rules
$out.fw_rule_status = $ruleStatus
$out.fw_rule_reason = $ruleReason
$out.fw_rule_count = $ruleCount
$out.fw_allow_count = $allowCount
$out.fw_block_count = $blockCount
$out.fw_block_enabled_count = $blockEnabledCount
try {
  $products = @(Get-CimInstance -Namespace 'root/SecurityCenter2' -ClassName AntiVirusProduct -ErrorAction Stop | Select-Object -ExpandProperty displayName | Select-Object -First 4)
  $out.av_products = @($products | ForEach-Object { [string]$_ })
} catch { }
try {
  $status = Get-MpComputerStatus -ErrorAction Stop
  $out.defender_realtime = [bool]$status.RealTimeProtectionEnabled
  $out.defender_status = 'ok'
} catch { $out.defender_status = 'unavailable' }
$out.ps_version = [string]$PSVersionTable.PSVersion
$out | ConvertTo-Json -Compress -Depth 6
`
