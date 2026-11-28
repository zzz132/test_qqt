package clientadmission

type Verdict string

const (
	Clear      Verdict = "no_supported_runtime_found"
	Denied     Verdict = "runtime_not_allowed"
	Incomplete Verdict = "inspection_incomplete"
)

// Local reports list only bounded failed-process basenames/PIDs; never paths, SIDs or the complete process table.
type Report struct {
	Verdict             Verdict        `json:"verdict"`
	Reason              string         `json:"reason,omitempty"`
	Processes           int            `json:"processes"`
	Images              int            `json:"images"`
	CacheHits           int            `json:"cache_hits"`
	Failures            map[string]int `json:"failures,omitempty"`
	ProcessIssues       []ProcessIssue `json:"process_issues,omitempty"`
	AdditionalProcesses int            `json:"additional_processes,omitempty"`
}

func (r Report) Allowed() bool { return r.Verdict == Clear }

func (r Report) Message() string {
	if r.Verdict == Denied {
		return "QQ堂自身或其已加载模块中检测到受限模块或运行库；请使用完整客户端并重新启动游戏。" + r.processIssueMessage()
	}
	if !r.Allowed() {
		return "运行环境检查未完成，尚不能启动游戏。这不代表检测到受限程序；请重新检查并启动，若仍失败请提供诊断日志。" + r.processIssueMessage()
	}
	return ""
}
