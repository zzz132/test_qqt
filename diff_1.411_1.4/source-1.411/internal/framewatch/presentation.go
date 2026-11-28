package framewatch

// PresentMon's v1 CSV is read from a pipe, never copied verbatim into a report.
// Only the selected PID is accepted. Addresses become capture-local ordinals;
// paths, process IDs, input events and arbitrary strings are not exported.
import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

const presentMonSHA = "364e5d98d4d134bd54dd25c22ed2ca2f4883f8bc3ed6502bee0c151e3436d30c"
const maxPresentationBytes = 32 << 20
const maxPresentationRows = 180000

type PresentationFrame struct {
	Second            float64  `json:"second"`
	Chain             int      `json:"chain"`
	Runtime           string   `json:"runtime"`
	Mode              string   `json:"mode"`
	NotDisplayed      bool     `json:"not_reported_displayed"`
	BetweenPresentsMS float64  `json:"between_presents_ms"`
	InPresentMS       *float64 `json:"in_present_ms,omitempty"`
	RenderCompleteMS  float64  `json:"until_render_complete_ms"`
	GPUActiveMS       float64  `json:"gpu_active_ms"`
	UntilDisplayedMS  *float64 `json:"until_displayed_ms,omitempty"`
	BetweenDisplaysMS *float64 `json:"between_display_changes_ms,omitempty"`
}

type PresentationSummary struct {
	Status           string   `json:"status"`
	Detail           string   `json:"detail"`
	ToolVersion      string   `json:"collector_version"`
	ToolSHA          string   `json:"collector_sha256"`
	Frames           int      `json:"present_events"`
	DisplayRows      int      `json:"display_interval_events"`
	ForeignRows      int      `json:"rejected_other_process_rows"`
	Chains           int      `json:"swap_chains"`
	LimitReached     bool     `json:"limit_reached"`
	ReadError        bool     `json:"stream_error"`
	ExitError        bool     `json:"collector_exit_error"`
	CleanupError     bool     `json:"session_cleanup_error"`
	CollectorWarning bool     `json:"collector_warning_output"`
	Notes            []string `json:"notes"`
}

func newPresentationSummary() PresentationSummary {
	return PresentationSummary{Status: "未取得", ToolVersion: "PresentMon 2.3.1", ToolSHA: presentMonSHA,
		Notes: []string{
			"记录选定游戏进程的ETW提交/显示事件；不是游戏FPS计数，也不是物理屏幕录像。",
			"没有显示间隔事件表示该路径未取得显示证据，不能解释成0帧；GDI和旧API可能缺少部分指标。",
			"各交换链分别分析；未呈现事件不包含有效显示间隔。相同画面重复提交仍需录像区分。",
			"Runtime=Other（常见于D3D8）使用内核时间，未记录API内耗时，不能把原始0解释成API没有阻塞。",
			"关闭了输入事件跟踪；不安装服务、不修改游戏、不更改系统图形设置。",
		}}
}

func numericCell(v string) (float64, error) {
	n, e := strconv.ParseFloat(v, 64)
	if e != nil || math.IsInf(n, 0) || math.IsNaN(n) || n < 0 || n > 3600000 {
		return 0, errors.New("invalid frame metric")
	}
	return n, nil
}

// qpcStart is sampled at the memory capture's time origin, so manual markers,
// scene observations and presentation events share one relative timeline.
func parsePresentation(in io.Reader, out io.Writer, pid uint32, qpcStart, frequency int64) (s PresentationSummary, err error) {
	s = newPresentationSummary()
	if pid == 0 || qpcStart <= 0 || frequency <= 0 {
		return s, errors.New("invalid capture origin")
	}
	scan := bufio.NewScanner(io.LimitReader(in, 64<<20))
	scan.Buffer(make([]byte, 4096), 8192)
	var columns map[string]int
	chains := make(map[uint64]int)
	bytesWritten := 0
	for scan.Scan() {
		line := strings.TrimPrefix(scan.Text(), "\ufeff")
		csvReader := csv.NewReader(strings.NewReader(line))
		record, e := csvReader.Read()
		if e != nil {
			return s, errors.New("invalid presentation CSV")
		}
		if columns == nil {
			if len(record) > 32 || len(record) < 17 || record[0] != "Application" {
				return s, errors.New("unexpected presentation header")
			}
			columns = make(map[string]int)
			for i, name := range record {
				if _, exists := columns[name]; exists {
					return s, errors.New("duplicate presentation column")
				}
				columns[name] = i
			}
			for _, name := range []string{"Application", "ProcessID", "SwapChainAddress", "Runtime", "Dropped", "QPCTime", "msBetweenPresents", "msInPresentAPI", "msUntilRenderComplete", "msUntilDisplayed", "msBetweenDisplayChange", "msGPUActive", "PresentMode"} {
				if _, ok := columns[name]; !ok {
					return s, errors.New("missing presentation metric")
				}
			}
			continue
		}
		if len(record) != len(columns) {
			return s, errors.New("incomplete presentation row")
		}
		cell := func(name string) string { return record[columns[name]] }
		n, e := strconv.ParseUint(cell("ProcessID"), 10, 32)
		if e != nil {
			return s, errors.New("invalid process field")
		}
		if uint32(n) != pid {
			s.ForeignRows++
			continue
		}
		if !strings.EqualFold(cell("Application"), "Client.exe") {
			return s, errors.New("unexpected target executable")
		}
		qpc, e := strconv.ParseInt(cell("QPCTime"), 10, 64)
		if e != nil || qpc < qpcStart {
			continue
		} // no events from before this capture
		second := float64(qpc-qpcStart) / float64(frequency)
		if second > MaxDuration.Seconds()+10 {
			return s, errors.New("out of range frame timestamp")
		}
		address, e := strconv.ParseUint(strings.TrimPrefix(cell("SwapChainAddress"), "0x"), 16, 64)
		if e != nil {
			return s, errors.New("invalid chain field")
		}
		chain, exists := chains[address]
		if !exists {
			if len(chains) >= 64 {
				return s, errors.New("too many swap chains")
			}
			chain = len(chains) + 1
			chains[address] = chain
		}
		f := PresentationFrame{Second: second, Chain: chain, Runtime: cell("Runtime"), Mode: cell("PresentMode")}
		if f.Runtime != "DXGI" && f.Runtime != "D3D9" && f.Runtime != "Other" {
			return s, errors.New("unexpected graphics runtime")
		}
		switch f.Mode {
		case "Hardware: Legacy Flip", "Hardware: Legacy Copy to front buffer", "Hardware: Independent Flip", "Composed: Flip", "Hardware Composed: Independent Flip", "Composed: Copy with GPU GDI", "Composed: Copy with CPU GDI", "Unknown", "Other":
		default:
			return s, errors.New("unexpected presentation mode")
		}
		if cell("Dropped") != "0" && cell("Dropped") != "1" {
			return s, errors.New("invalid display state")
		}
		f.NotDisplayed = cell("Dropped") != "0"
		for name, dst := range map[string]*float64{"msBetweenPresents": &f.BetweenPresentsMS, "msUntilRenderComplete": &f.RenderCompleteMS, "msGPUActive": &f.GPUActiveMS} {
			v, e := numericCell(cell(name))
			if e != nil {
				return s, e
			}
			*dst = v
		}
		apiMS, e := numericCell(cell("msInPresentAPI"))
		if e != nil {
			return s, e
		}
		if f.Runtime != "Other" {
			f.InPresentMS = &apiMS
		}
		if !f.NotDisplayed {
			v, e := numericCell(cell("msUntilDisplayed"))
			if e != nil {
				return s, e
			}
			if v > 0 {
				f.UntilDisplayedMS = &v
			}
			v, e = numericCell(cell("msBetweenDisplayChange"))
			if e != nil {
				return s, e
			}
			if v > 0 {
				f.BetweenDisplaysMS = &v
			}
		}
		b, e := json.Marshal(f)
		if e != nil {
			return s, e
		}
		if s.Frames >= maxPresentationRows || bytesWritten+len(b)+1 > maxPresentationBytes {
			s.LimitReached = true
			break
		}
		if _, e = out.Write(append(b, '\n')); e != nil {
			return s, fmt.Errorf("write presentation data: %w", e)
		}
		bytesWritten += len(b) + 1
		s.Frames++
		s.Chains = len(chains)
		if f.BetweenDisplaysMS != nil {
			s.DisplayRows++
		}
	}
	if e := scan.Err(); e != nil {
		return s, e
	}
	if columns == nil {
		s.Detail = "采集器未返回帧事件；可能缺少ETW权限或当前图形路径不受支持。"
		return s, nil
	}
	if s.DisplayRows > 0 {
		s.Status = "已取得提交和显示间隔"
	} else if s.Frames > 0 {
		s.Status = "仅取得提交事件"
	}
	if s.Frames == 0 {
		s.Detail = "没有选定进程的帧事件，不能判定实际显示帧率。"
	}
	return s, nil
}
