package netdiag

import "time"

// SourceRevision is injected by the package build so reports identify their code.
var SourceRevision = "unversioned"

const (
	// SchemaVersion is the report schema version.
	SchemaVersion = 1
	// ToolVersion is the diagnostic tool version.
	ToolVersion = "0.1.0"
	// MaxProbeAttempts is the total number of TCP attempts per endpoint.
	MaxProbeAttempts = 3
	// MaxProbeConcurrency bounds simultaneous outgoing TCP probes.
	MaxProbeConcurrency = 4
	// DefaultDuration is the default reproduction sampling window.
	DefaultDuration = 60 * time.Second
	// MinDuration and MaxDuration bound the accepted sampling window.
	MinDuration = 5 * time.Second
	MaxDuration = 10 * time.Minute
)

// Role identifies which side of a failed session the report comes from.
type Role string

const (
	RoleJoiner      Role = "joiner"
	RoleHost        Role = "host"
	RoleUnspecified Role = "unspecified"
)

// Stage identifies where the session failed.
type Stage string

const (
	StageEnter   Stage = "enter"
	StageStart   Stage = "start"
	StageMatch   Stage = "match"
	StageReceive Stage = "receive"
	StageNone    Stage = "none"
	StageUnknown Stage = "unknown"
)

// RoleLabel returns the Chinese display label for a role.
func RoleLabel(role Role) string {
	switch role {
	case RoleJoiner:
		return "加入方"
	case RoleHost:
		return "房主"
	default:
		return "未选择"
	}
}

// StageLabel returns the Chinese display label for a stage.
func StageLabel(stage Stage) string {
	switch stage {
	case StageEnter:
		return "进房失败"
	case StageStart:
		return "开局失败"
	case StageMatch:
		return "对局中失败"
	case StageReceive:
		return "对局中收不到别人的数据"
	case StageNone:
		return "尚未进入游戏"
	default:
		return "未选择"
	}
}

// ParseRole validates a role selector from the command line.
func ParseRole(value string) (Role, bool) {
	switch Role(value) {
	case RoleJoiner, RoleHost, RoleUnspecified:
		return Role(value), true
	default:
		return RoleUnspecified, false
	}
}

// ParseStage validates a stage selector from the command line.
func ParseStage(value string) (Stage, bool) {
	switch Stage(value) {
	case StageEnter, StageStart, StageMatch, StageReceive, StageNone, StageUnknown:
		return Stage(value), true
	default:
		return StageUnknown, false
	}
}

// RootEvidence records how the install root was recognized without exposing the
// local path.
type RootEvidence struct {
	Found           bool   `json:"found"`
	Source          string `json:"source"`
	LauncherPresent bool   `json:"launcher_present"`
	ConfigsPresent  bool   `json:"configs_present"`
}

// Config note severities.
const (
	SeverityInfo   = "info"
	SeverityNotice = "notice"
	SeverityWarn   = "warn"
)

// ConfigNote is a short, value-free observation about configuration layout.
type ConfigNote struct {
	Severity string `json:"severity"`
	Text     string `json:"text"`
}

// Config file read statuses.
const (
	FileOK       = "ok"
	FileMissing  = "missing"
	FileDenied   = "denied"
	FileInvalid  = "invalid"
	FileTooLarge = "too_large"
)

// FileStatus records one whitelisted configuration file.
type FileStatus struct {
	File   string `json:"file"`
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

// FileStatusLabel renders a Chinese status label.
func FileStatusLabel(status string) string {
	switch status {
	case FileOK:
		return "已读取"
	case FileMissing:
		return "缺失"
	case FileDenied:
		return "被拒绝（路径或链接超出安装目录）"
	case FileInvalid:
		return "内容无效"
	case FileTooLarge:
		return "超过大小限制"
	default:
		return "未知"
	}
}

// Endpoint report tiers.
const (
	TierCore     = "core"
	TierOptional = "optional"
	TierUDP      = "udp"
)

// TierLabel renders a Chinese tier label.
func TierLabel(tier string) string {
	switch tier {
	case TierCore:
		return "主通道"
	case TierOptional:
		return "辅助端口"
	default:
		return "UDP（不主动探测）"
	}
}

// EndpointReport is a configured endpoint rendered without leaking non-server
// addresses.
type EndpointReport struct {
	Label       string `json:"label"`
	ConfigFile  string `json:"config_file"`
	Proto       string `json:"proto"`
	Tier        string `json:"tier"`
	Target      string `json:"target"`
	AddressType string `json:"address_type"`
	Port        int    `json:"port"`
	Probed      bool   `json:"probed"`
	ProbeNote   string `json:"probe_note,omitempty"`
}

// DNSStatus values.
const (
	DNSLiteral = "literal"
	DNSOK      = "ok"
	DNSFailed  = "failed"
	DNSSkipped = "not_queried"
)

// DNSReport records name resolution for a configured host.
type DNSReport struct {
	Host      string   `json:"host"`
	Status    string   `json:"status"`
	Addresses []string `json:"addresses,omitempty"`
	Category  string   `json:"category,omitempty"`
}

// TCP error categories. Reports never contain raw OS error text.
const (
	ProbeOK          = "ok"
	ProbeRefused     = "refused"
	ProbeTimeout     = "timeout"
	ProbeUnreachable = "unreachable"
	ProbeReset       = "reset"
	ProbeDNS         = "dns_failure"
	ProbeOther       = "other"
)

// ProbeCategoryLabel renders a Chinese category label.
func ProbeCategoryLabel(category string) string {
	switch category {
	case ProbeOK:
		return "连接成功"
	case ProbeRefused:
		return "被拒绝（RST）"
	case ProbeTimeout:
		return "超时（无回应）"
	case ProbeUnreachable:
		return "网络不可达"
	case ProbeReset:
		return "连接被重置"
	case ProbeDNS:
		return "域名解析失败"
	default:
		return "其他错误"
	}
}

// ProbeAttempt is one completed TCP connection attempt.
type ProbeAttempt struct {
	Number        int    `json:"number"`
	Milliseconds  int64  `json:"milliseconds"`
	Category      string `json:"category"`
	CategoryLabel string `json:"category_label"`
}

// ProbeObservation groups the attempts for one endpoint in one round.
type ProbeObservation struct {
	Round         int            `json:"round"`
	OffsetSeconds int            `json:"offset_seconds"`
	Endpoint      string         `json:"endpoint"`
	Target        string         `json:"target"`
	Port          int            `json:"port"`
	Attempts      []ProbeAttempt `json:"attempts"`
}

// Process statuses.
const (
	ProcessObserved    = "observed"
	ProcessNotObserved = "not_observed"
	ProcessUnavailable = "unavailable"
)

// ProcessInstance is one observed Client.exe instance. Identity is the PID plus
// the process creation time; a reused PID becomes a separate instance.
type ProcessInstance struct {
	Instance        string `json:"instance"`
	PID             uint32 `json:"pid"`
	Component       string `json:"component"`
	CreationTracked bool   `json:"creation_tracked"`
	CreatedTicks    uint64 `json:"created_ticks,omitempty"`
	FirstRound      int    `json:"first_round"`
	LastRound       int    `json:"last_round"`
	Samples         int    `json:"samples"`
}

// ProcessTCPObservation is a de-duplicated TCP table row for the game process.
type ProcessTCPObservation struct {
	FirstRound    int    `json:"first_round"`
	LastRound     int    `json:"last_round"`
	Samples       int    `json:"samples"`
	Instance      string `json:"instance"`
	PID           uint32 `json:"pid"`
	LocalAddress  string `json:"local_address"`
	LocalPort     int    `json:"local_port"`
	RemoteAddress string `json:"remote_address"`
	RemotePort    int    `json:"remote_port"`
	State         string `json:"state"`
	StateLabel    string `json:"state_label"`
}

// ProcessUDPObservation is a de-duplicated UDP table row for the game process.
type ProcessUDPObservation struct {
	FirstRound   int    `json:"first_round"`
	LastRound    int    `json:"last_round"`
	Samples      int    `json:"samples"`
	Instance     string `json:"instance"`
	PID          uint32 `json:"pid"`
	LocalAddress string `json:"local_address"`
	LocalPort    int    `json:"local_port"`
}

// ProcessReport summarizes passive OS observation of the game process.
type ProcessReport struct {
	Status      string                  `json:"status"`
	Note        string                  `json:"note,omitempty"`
	RootMatched bool                    `json:"root_matched"`
	Instances   []ProcessInstance       `json:"instances,omitempty"`
	TCP         []ProcessTCPObservation `json:"tcp,omitempty"`
	UDP         []ProcessUDPObservation `json:"udp,omitempty"`
	Restarted   bool                    `json:"pid_set_changed,omitempty"`
}

// UDPReport records the intentionally limited UDP evidence.
type UDPReport struct {
	RemoteStatus   string `json:"remote_status"`
	RemoteNote     string `json:"remote_note"`
	LoopbackStatus string `json:"loopback_status"`
	LoopbackMS     int64  `json:"loopback_ms,omitempty"`
	LoopbackNote   string `json:"loopback_note"`
}

// AdapterSummary contains aggregated adapter facts, never addresses.
type AdapterSummary struct {
	Total    int `json:"total"`
	Up       int `json:"up"`
	IPv4     int `json:"ipv4"`
	Wireless int `json:"wireless"`
	VPN      int `json:"vpn"`
}

// FirewallProfile is one Windows firewall profile summary.
type FirewallProfile struct {
	Name            string `json:"name"`
	Enabled         bool   `json:"enabled"`
	DefaultInbound  string `json:"default_inbound"`
	DefaultOutbound string `json:"default_outbound"`
}

// FirewallRule is a rule that exactly matches a client component program path.
type FirewallRule struct {
	Component string `json:"component"`
	Direction string `json:"direction"`
	Action    string `json:"action"`
	Profile   string `json:"profile"`
	Enabled   bool   `json:"enabled"`
}

// FirewallSummary is the firewall section of the system report.
type FirewallSummary struct {
	Profiles          []FirewallProfile `json:"profiles,omitempty"`
	MatchingRules     []FirewallRule    `json:"matching_rules,omitempty"`
	RuleQuery         string            `json:"rule_query"`
	RuleReason        string            `json:"rule_reason,omitempty"`
	RuleCount         int               `json:"rule_count"`
	AllowRules        int               `json:"allow_rule_count"`
	BlockRules        int               `json:"block_rule_count"`
	BlockRulesEnabled int               `json:"block_rule_enabled_count"`
}

// AVSummary records registered antivirus products and Defender state.
type AVSummary struct {
	Products         []string `json:"products,omitempty"`
	DefenderRealtime *bool    `json:"defender_realtime"`
	Status           string   `json:"status"`
}

// SystemReport summarizes OS-level context. Unknown fields stay nil.
type SystemReport struct {
	Status         string           `json:"status"`
	StatusNote     string           `json:"status_note,omitempty"`
	OSVersion      string           `json:"os_version,omitempty"`
	OSBuild        string           `json:"os_build,omitempty"`
	Arch           string           `json:"arch,omitempty"`
	Adapters       *AdapterSummary  `json:"adapters"`
	DefaultRoute   *bool            `json:"default_route"`
	ProxyEnabled   *bool            `json:"proxy_enabled"`
	ProxyPAC       *bool            `json:"proxy_pac"`
	ProxyServerSet *bool            `json:"proxy_server_set"`
	Firewall       *FirewallSummary `json:"firewall"`
	AV             *AVSummary       `json:"av"`
	Notes          []string         `json:"notes,omitempty"`
}

// Module statuses.
const (
	ModuleOK       = "ok"
	ModuleMissing  = "missing"
	ModuleDenied   = "denied"
	ModuleTooLarge = "too_large"
	ModuleTimeout  = "timeout"
)

// ModuleFingerprint records a whitelisted product module hash.
type ModuleFingerprint struct {
	Component    string `json:"component"`
	RelativePath string `json:"relative_path"`
	Status       string `json:"status"`
	Size         int64  `json:"size,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
}

// ModuleStatusLabel renders a Chinese module status.
func ModuleStatusLabel(status string) string {
	switch status {
	case ModuleOK:
		return "已计算"
	case ModuleMissing:
		return "未找到"
	case ModuleDenied:
		return "读取被拒绝"
	case ModuleTooLarge:
		return "超过大小限制"
	case ModuleTimeout:
		return "计算超时"
	default:
		return "未知"
	}
}

// Conclusion is an evidence-backed, non-final interpretation.
type Conclusion struct {
	Title    string   `json:"title"`
	Observed []string `json:"observed,omitempty"`
	Possible string   `json:"possible"`
	Next     []string `json:"next,omitempty"`
}

// ManualMark is a player-pressed marker recording when the symptom happened.
type ManualMark struct {
	OffsetSeconds int    `json:"offset_seconds"`
	Clock         string `json:"clock"`
}

// LaunchEvidence records whether the optional diagnostic launch was used.
type LaunchEvidence struct {
	Mode        string `json:"mode"`
	Started     bool   `json:"started"`
	LauncherPID int    `json:"launcher_pid,omitempty"`
	Note        string `json:"note,omitempty"`
}

// Report is the complete, sanitized report model.
type Report struct {
	SchemaVersion  int                   `json:"schema_version"`
	ToolVersion    string                `json:"tool_version"`
	SourceRevision string                `json:"source_revision"`
	GeneratedAt    time.Time             `json:"generated_at"`
	RunID          string                `json:"run_id"`
	Role           string                `json:"role"`
	RoleLabel      string                `json:"role_label"`
	Stage          string                `json:"stage"`
	StageLabel     string                `json:"stage_label"`
	CommonCode     string                `json:"common_code,omitempty"`
	PlannedSeconds int                   `json:"planned_seconds"`
	ActualSeconds  int                   `json:"actual_seconds"`
	Interrupted    bool                  `json:"interrupted"`
	ManualMarks    []ManualMark          `json:"manual_marks,omitempty"`
	Launch         LaunchEvidence        `json:"launch"`
	Root           RootEvidence          `json:"root"`
	ConfigFiles    []FileStatus          `json:"config_files"`
	ConfigNotes    []ConfigNote          `json:"config_notes"`
	Endpoints      []EndpointReport      `json:"endpoints"`
	DNS            []DNSReport           `json:"dns"`
	Probes         []ProbeObservation    `json:"tcp_probes"`
	Process        ProcessReport         `json:"game_process"`
	NativeReceive  []NativeReceiveReport `json:"native_receive"`
	UDP            UDPReport             `json:"udp"`
	System         SystemReport          `json:"system"`
	Modules        []ModuleFingerprint   `json:"modules"`
	Conclusions    []Conclusion          `json:"conclusions"`
	Unverified     []string              `json:"unverified"`
	Privacy        string                `json:"privacy"`
}

// PrivacyStatement is embedded in every report.
const PrivacyStatement = "本报告由诊断工具按白名单生成：不包含账号、密码、令牌、聊天或日志原文、命令行、玩家库、用户名、计算机名、MAC、SSID、完整本机路径；非服务器地址只以本次随机别名和地址类型出现。报告只用于排查，不会自动上传。"
