package netdiag

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ErrRootNotFound is returned when no install root can be located.
var ErrRootNotFound = errors.New("未找到 QQ堂客户端安装目录")

// ErrRootInvalid is returned when a supplied path is not a QQ堂客户端安装目录.
var ErrRootInvalid = errors.New("所提供的路径不是 QQ堂客户端安装目录")

// launcherTargetPort is the port used by the launcher compatibility check
// (internal/launcherapp/client_windows.go: checkRemoteCompatibility 18000).
const launcherTargetPort = 18000

// maxProbeEndpoints bounds how many distinct TCP endpoints are dialed.
const maxProbeEndpoints = 6

// maxEndpointRecords bounds how many configured endpoints are kept in a report.
const maxEndpointRecords = 32

type whitelistEntry struct {
	Label string
	Rels  []string
	Limit int64
}

var configWhitelist = []whitelistEntry{
	{Label: "configs/network.json", Rels: []string{"configs/network.json"}, Limit: 64 << 10},
	{Label: "runtime/client-patched/DirCfg.ini", Rels: []string{"runtime/client-patched/DirCfg.ini", "DirCfg.ini"}, Limit: 256 << 10},
	{Label: "runtime/client-patched/p2psvrInfo.ini", Rels: []string{"runtime/client-patched/p2psvrInfo.ini", "p2psvrInfo.ini"}, Limit: 64 << 10},
	{Label: "runtime/client-patched/caserver.ini", Rels: []string{"runtime/client-patched/caserver.ini", "caserver.ini"}, Limit: 64 << 10},
	{Label: "runtime/client-patched/webserver.ini", Rels: []string{"runtime/client-patched/webserver.ini", "webserver.ini"}, Limit: 64 << 10},
}

// EndpointSpec is an internal configured endpoint.
type EndpointSpec struct {
	Label      string
	ConfigFile string
	Host       string
	IP         netip.Addr
	Port       int
	Proto      string
	Tier       string
	Probed     bool
	ProbeNote  string
	Resolved   []netip.Addr
}

func (e EndpointSpec) key() string {
	return e.Proto + "|" + strings.ToLower(e.Host) + "|" + strconv.Itoa(e.Port)
}

// LoadedConfig is the parsed, whitelisted configuration of one install root.
type LoadedConfig struct {
	Files     []FileStatus
	Notes     []ConfigNote
	Endpoints []EndpointSpec

	truncatedEndpoints bool
}

// OpenInstallRoot opens the install root with os.Root semantics.
func OpenInstallRoot(rootPath string) (*os.Root, string, error) {
	canonical, err := canonicalLocalPath(rootPath)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, "", err
	}
	if dir, openErr := os.Open(canonical); openErr == nil {
		if final, ok := finalPathOfFile(dir); ok {
			canonical = final
		}
		_ = dir.Close()
	}
	return root, canonical, nil
}

func rootLooksValid(dir string) bool {
	launcher, err := os.Stat(filepath.Join(dir, "QQTang-Client.exe"))
	if err != nil || !launcher.Mode().IsRegular() {
		return false
	}
	if info, err := os.Stat(filepath.Join(dir, "configs", "network.json")); err == nil && info.Mode().IsRegular() {
		return true
	}
	if info, err := os.Stat(filepath.Join(dir, "configs")); err == nil && info.IsDir() {
		return true
	}
	return false
}

// ResolveRoot accepts a directory or an executable path and walks a bounded
// number of parent directories looking for a QQ堂客户端 install root.
func ResolveRoot(input string) (string, error) {
	input = strings.Trim(strings.TrimSpace(input), `"'`)
	if input == "" {
		return "", ErrRootNotFound
	}
	info, err := os.Stat(input)
	if err != nil {
		return "", fmt.Errorf("%w: 路径不存在或不可访问", ErrRootInvalid)
	}
	start := input
	if !info.IsDir() {
		if !strings.EqualFold(filepath.Ext(input), ".exe") {
			return "", fmt.Errorf("%w: 请提供安装目录或 QQTang-Client.exe", ErrRootInvalid)
		}
		start = filepath.Dir(input)
	}
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", fmt.Errorf("%w: 路径无法解析", ErrRootInvalid)
	}
	for i := 0; i < 4; i++ {
		if rootLooksValid(abs) {
			return abs, nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			break
		}
		abs = parent
	}
	return "", ErrRootInvalid
}

// DetectRoot tries the tool directory, its parents, and running client paths.
func DetectRoot(exePath string) (root string, source string, found bool) {
	var candidates []struct {
		path   string
		source string
	}
	if exePath != "" {
		candidates = append(candidates, struct {
			path   string
			source string
		}{filepath.Dir(exePath), "工具所在目录"})
	}
	for _, exe := range runningClientExecutablePaths() {
		candidates = append(candidates, struct {
			path   string
			source string
		}{filepath.Dir(exe), "运行中的客户端"})
	}
	for _, candidate := range candidates {
		abs, err := filepath.Abs(candidate.path)
		if err != nil {
			continue
		}
		for i := 0; i < 4; i++ {
			if rootLooksValid(abs) {
				return abs, candidate.source, true
			}
			parent := filepath.Dir(abs)
			if parent == abs {
				break
			}
			abs = parent
		}
	}
	return "", "", false
}

// InspectRoot reports which root markers exist, without exposing the path.
func InspectRoot(rootPath string) RootEvidence {
	evidence := RootEvidence{Found: true, Source: "已识别"}
	if info, err := os.Stat(filepath.Join(rootPath, "QQTang-Client.exe")); err == nil && info.Mode().IsRegular() {
		evidence.LauncherPresent = true
	}
	if info, err := os.Stat(filepath.Join(rootPath, "configs", "network.json")); err == nil && info.Mode().IsRegular() {
		evidence.ConfigsPresent = true
	}
	return evidence
}

// LoadConfig reads the fixed whitelist. It never enumerates directories and
// never returns raw file content to the report layer.
func LoadConfig(root *os.Root, rootFinal string) *LoadedConfig {
	loaded := &LoadedConfig{}
	contents := make(map[string]string)
	dataByLabel := make(map[string][]byte)
	indexByLabel := make(map[string]int)

	for _, entry := range configWhitelist {
		data, rel, status := readWhitelistEntry(root, rootFinal, entry)
		index := len(loaded.Files)
		loaded.Files = append(loaded.Files, FileStatus{File: rel, Status: status})
		indexByLabel[entry.Label] = index
		if status == FileOK {
			dataByLabel[entry.Label] = data
			contents[entry.Label] = rel
		}
	}

	markInvalid := func(label, note string) {
		if index, ok := indexByLabel[label]; ok {
			loaded.Files[index].Status = FileInvalid
			loaded.Files[index].Note = note
		}
	}

	if data, ok := dataByLabel["configs/network.json"]; ok {
		rel := contents["configs/network.json"]
		if note := loaded.parseNetwork(rel, data); note != "" {
			markInvalid("configs/network.json", note)
		}
	}
	if data, ok := dataByLabel["runtime/client-patched/DirCfg.ini"]; ok {
		loaded.parseDirCfg(contents["runtime/client-patched/DirCfg.ini"], data)
	}
	if data, ok := dataByLabel["runtime/client-patched/p2psvrInfo.ini"]; ok {
		loaded.parseP2P(contents["runtime/client-patched/p2psvrInfo.ini"], data)
	}
	if data, ok := dataByLabel["runtime/client-patched/caserver.ini"]; ok {
		loaded.parseAux(contents["runtime/client-patched/caserver.ini"], data, "认证服务")
	}
	if data, ok := dataByLabel["runtime/client-patched/webserver.ini"]; ok {
		loaded.parseAux(contents["runtime/client-patched/webserver.ini"], data, "网页服务")
	}

	loaded.Endpoints = dedupeEndpoints(loaded.Endpoints)
	loaded.buildConsistencyNotes()
	return loaded
}

func readWhitelistEntry(root *os.Root, rootFinal string, entry whitelistEntry) ([]byte, string, string) {
	for _, rel := range entry.Rels {
		data, status := readRootFile(root, rootFinal, rel, entry.Limit)
		if status == FileMissing {
			continue
		}
		return data, rel, status
	}
	return nil, entry.Rels[0], FileMissing
}

func readRootFile(root *os.Root, rootFinal, rel string, limit int64) ([]byte, string) {
	if root == nil {
		return nil, FileDenied
	}
	info, err := root.Lstat(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, FileMissing
		}
		return nil, FileDenied
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, FileDenied
	}
	if info.Size() > limit {
		return nil, FileTooLarge
	}
	file, err := root.Open(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, FileMissing
		}
		return nil, FileDenied
	}
	defer file.Close()
	final, ok := finalPathOfFile(file)
	if !ok || !pathWithinRoot(rootFinal, final) {
		return nil, FileDenied
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, FileInvalid
	}
	if int64(len(data)) > limit {
		return nil, FileTooLarge
	}
	return data, FileOK
}

type networkConfigFile struct {
	SchemaVersion  int    `json:"schema_version"`
	Mode           string `json:"mode"`
	ServerIP       string `json:"server_ip"`
	ClientServerIP string `json:"client_server_ip"`
}

func (loaded *LoadedConfig) parseNetwork(rel string, data []byte) string {
	var network networkConfigFile
	if err := json.Unmarshal(data, &network); err != nil {
		return "JSON 无法解析"
	}
	clientHost := strings.TrimSpace(network.ClientServerIP)
	if clientHost == "" {
		return "缺少 client_server_ip"
	}
	if !validHost(clientHost) {
		return "client_server_ip 不是合法的 IPv4 或域名"
	}
	loaded.addEndpoint("启动器检查目标", rel, clientHost, launcherTargetPort, "tcp", TierCore)
	serverHost := strings.TrimSpace(network.ServerIP)
	if serverHost != "" && !strings.EqualFold(serverHost, clientHost) {
		loaded.Notes = append(loaded.Notes, ConfigNote{
			Severity: SeverityInfo,
			Text:     "configs/network.json 的 server_ip 与 client_server_ip 不同；本工具只按 client_server_ip 检查启动器目标。",
		})
	}
	return ""
}

type iniSection struct {
	name   string
	values map[string]string
}

func parseINI(data []byte) []iniSection {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	lines := strings.Split(string(data), "\n")
	sections := []iniSection{{name: "", values: make(map[string]string)}}
	current := 0
	for _, raw := range lines {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sections = append(sections, iniSection{name: strings.ToLower(strings.TrimSpace(line[1 : len(line)-1])), values: make(map[string]string)})
			current = len(sections) - 1
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" {
			continue
		}
		sections[current].values[key] = strings.TrimSpace(value)
	}
	return sections
}

func lookupAny(sections []iniSection, key string) (string, bool) {
	for _, section := range sections {
		if value, ok := section.values[key]; ok {
			return value, true
		}
	}
	return "", false
}

func parsePortValue(raw string) (int, bool) {
	port, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || port < 1 || port > 65535 {
		return 0, false
	}
	return port, true
}

var domainLabelPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
var numericHostPattern = regexp.MustCompile(`^[0-9.]+$`)
var broadcastIPv4 = netip.AddrFrom4([4]byte{255, 255, 255, 255})

func validHost(raw string) bool {
	host := strings.TrimSpace(raw)
	if host == "" || len(host) > 253 {
		return false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !addr.Is4() {
			return false
		}
		if addr.IsUnspecified() || addr.IsMulticast() || addr == broadcastIPv4 {
			return false
		}
		return true
	}
	// Four numeric-looking parts that failed IPv4 parsing are typo'd addresses,
	// not domain names.
	if numericHostPattern.MatchString(host) {
		return false
	}
	if strings.ContainsAny(host, " \t/\\:@[]") {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !domainLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

func (loaded *LoadedConfig) addEndpoint(label, rel, hostRaw string, port int, proto, tier string) {
	if len(loaded.Endpoints) >= maxEndpointRecords {
		if !loaded.truncatedEndpoints {
			loaded.truncatedEndpoints = true
			loaded.Notes = append(loaded.Notes, ConfigNote{Severity: SeverityInfo, Text: fmt.Sprintf("配置中的端点超过 %d 个，报告只保留前 %d 个。", maxEndpointRecords, maxEndpointRecords)})
		}
		return
	}
	hostRaw = strings.TrimSpace(hostRaw)
	if !validHost(hostRaw) {
		loaded.Notes = append(loaded.Notes, ConfigNote{Severity: SeverityNotice, Text: fmt.Sprintf("%s 中的 %s 地址格式无效，已跳过。", rel, label)})
		return
	}
	host := hostRaw
	var ip netip.Addr
	if parsed, err := netip.ParseAddr(hostRaw); err == nil {
		ip = parsed.Unmap()
		host = ip.String()
	}
	if port < 1 || port > 65535 {
		loaded.Notes = append(loaded.Notes, ConfigNote{Severity: SeverityNotice, Text: fmt.Sprintf("%s 中的 %s 端口无效，已跳过。", rel, label)})
		return
	}
	spec := EndpointSpec{
		Label:      label,
		ConfigFile: rel,
		Host:       host,
		IP:         ip,
		Port:       port,
		Proto:      proto,
		Tier:       tier,
	}
	if proto == "udp" {
		spec.Probed = false
		spec.ProbeNote = "本版不主动探测远程 UDP"
	}
	loaded.Endpoints = append(loaded.Endpoints, spec)
}

func (loaded *LoadedConfig) addEndpointValue(label, rel, hostRaw, portRaw, proto, tier string) {
	port, ok := parsePortValue(portRaw)
	if !ok {
		loaded.Notes = append(loaded.Notes, ConfigNote{Severity: SeverityNotice, Text: fmt.Sprintf("%s 中的 %s 端口缺失或无效。", rel, label)})
		return
	}
	loaded.addEndpoint(label, rel, hostRaw, port, proto, tier)
}

func (loaded *LoadedConfig) parseP2P(rel string, data []byte) {
	sections := parseINI(data)
	if host, ok := lookupAny(sections, "tcpip"); ok {
		if port, ok := lookupAny(sections, "tcpport"); ok {
			loaded.addEndpointValue("P2P TCP", rel, host, port, "tcp", TierCore)
		} else {
			loaded.Notes = append(loaded.Notes, ConfigNote{Severity: SeverityNotice, Text: rel + " 缺少 tcpport。"})
		}
	}
	if host, ok := lookupAny(sections, "udpip"); ok {
		if port, ok := lookupAny(sections, "udpport"); ok {
			loaded.addEndpointValue("P2P UDP", rel, host, port, "udp", TierUDP)
		}
	}
	if host, ok := lookupAny(sections, "stunip"); ok {
		if port, ok := lookupAny(sections, "stunport"); ok {
			loaded.addEndpointValue("STUN UDP", rel, host, port, "udp", TierUDP)
		}
	}
}

func (loaded *LoadedConfig) parseDirCfg(rel string, data []byte) {
	for _, section := range parseINI(data) {
		ipRaw, hasIP := section.values["dirip"]
		portRaw, hasPort := section.values["dirport"]
		if !hasIP && !hasPort {
			continue
		}
		if !hasIP || !hasPort {
			loaded.Notes = append(loaded.Notes, ConfigNote{Severity: SeverityNotice, Text: rel + " 中存在不完整的目录地址/端口条目。"})
			continue
		}
		loaded.addEndpointValue("目录 TCP", rel, ipRaw, portRaw, "tcp", TierCore)
	}
}

func (loaded *LoadedConfig) parseAux(rel string, data []byte, label string) {
	sections := parseINI(data)
	if host, ok := lookupAny(sections, "ip"); ok {
		if port, ok := lookupAny(sections, "port"); ok {
			loaded.addEndpointValue(label, rel, host, port, "tcp", TierOptional)
		}
	}
	if host, ok := lookupAny(sections, "ip2"); ok {
		if port, ok := lookupAny(sections, "port2"); ok {
			loaded.addEndpointValue(label+"（备用）", rel, host, port, "tcp", TierOptional)
		}
	}
}

func dedupeEndpoints(endpoints []EndpointSpec) []EndpointSpec {
	var result []EndpointSpec
	index := make(map[string]int)
	for _, endpoint := range endpoints {
		key := endpoint.key()
		if at, ok := index[key]; ok {
			existing := &result[at]
			if !strings.Contains(existing.Label, endpoint.Label) {
				existing.Label += "、" + endpoint.Label
			}
			if !strings.Contains(existing.ConfigFile, endpoint.ConfigFile) {
				existing.ConfigFile += "、" + endpoint.ConfigFile
			}
			if endpoint.Tier == TierCore {
				existing.Tier = TierCore
			}
			continue
		}
		index[key] = len(result)
		result = append(result, endpoint)
	}
	return result
}

func (loaded *LoadedConfig) endpointsWithLabel(prefix string) []EndpointSpec {
	var result []EndpointSpec
	for _, endpoint := range loaded.Endpoints {
		for _, label := range strings.Split(endpoint.Label, "、") {
			if strings.HasPrefix(label, prefix) {
				result = append(result, endpoint)
				break
			}
		}
	}
	return result
}

func (loaded *LoadedConfig) buildConsistencyNotes() {
	dirs := loaded.endpointsWithLabel("目录 TCP")
	aux := append(loaded.endpointsWithLabel("认证服务"), loaded.endpointsWithLabel("网页服务")...)

	dirHosts := make(map[string]bool)
	for _, endpoint := range dirs {
		dirHosts[strings.ToLower(endpoint.Host)] = true
	}
	if len(dirHosts) > 1 {
		loaded.Notes = append(loaded.Notes, ConfigNote{
			Severity: SeverityInfo,
			Text:     fmt.Sprintf("DirCfg.ini 中包含 %d 个不同的地址条目（不同域名也可能解析到同一服务器），可能对应多个区组。", len(dirHosts)),
		})
	}
	coreHosts := make(map[string]bool)
	for _, label := range []string{"启动器检查目标", "P2P TCP", "P2P UDP", "STUN UDP", "目录 TCP"} {
		for _, endpoint := range loaded.endpointsWithLabel(label) {
			coreHosts[strings.ToLower(endpoint.Host)] = true
		}
	}
	for _, endpoint := range aux {
		if len(coreHosts) > 0 && !coreHosts[strings.ToLower(endpoint.Host)] {
			loaded.Notes = append(loaded.Notes, ConfigNote{
				Severity: SeverityInfo,
				Text:     "认证/网页服务使用独立地址配置；辅助服务可以独立部署，不代表游戏通道异常。",
			})
			break
		}
	}
	tcpCount := 0
	for _, endpoint := range loaded.Endpoints {
		if endpoint.Proto == "tcp" {
			tcpCount++
		}
	}
	if tcpCount == 0 {
		loaded.Notes = append(loaded.Notes, ConfigNote{
			Severity: SeverityWarn,
			Text:     "未从白名单配置中识别到可测试的 TCP 服务器地址。",
		})
	} else if tcpCount > maxProbeEndpoints {
		loaded.Notes = append(loaded.Notes, ConfigNote{
			Severity: SeverityInfo,
			Text:     fmt.Sprintf("配置包含 %d 个不同 TCP 端点，为控制影响仅测试前 %d 个。", tcpCount, maxProbeEndpoints),
		})
	}
}
