package clientlongsession

import "fmt"

type Identity struct {
	PID     uint32 `json:"pid"`
	Created uint64 `json:"created_filetime"`
}

func (i Identity) Key() string { return fmt.Sprintf("%d-%d", i.PID, i.Created) }

// Nullable pointers distinguish a failed measurement from a genuine zero.
type Metrics struct {
	PrivateBytes      *uint64           `json:"private_bytes"`
	WorkingSetBytes   *uint64           `json:"working_set_bytes"`
	Handles           *uint32           `json:"handles"`
	Threads           *uint32           `json:"threads"`
	CPUSeconds        *float64          `json:"cpu_seconds_cumulative"`
	CPUOneCorePercent *float64          `json:"cpu_percent_of_one_core"`
	PageFaults        *uint32           `json:"page_faults_cumulative"`
	PageFaultDelta    *uint64           `json:"page_faults_delta"`
	GDI               *uint32           `json:"gdi_objects"`
	USER              *uint32           `json:"user_objects"`
	IOReadOps         *uint64           `json:"io_read_ops_cumulative"`
	IOWriteOps        *uint64           `json:"io_write_ops_cumulative"`
	IOOtherOps        *uint64           `json:"io_other_ops_cumulative"`
	IOReadBytes       *uint64           `json:"io_read_bytes_cumulative"`
	IOWriteBytes      *uint64           `json:"io_write_bytes_cumulative"`
	IOOtherBytes      *uint64           `json:"io_other_bytes_cumulative"`
	Windows           *uint32           `json:"top_level_windows"`
	HungWindows       *uint32           `json:"unresponsive_windows"`
	VisibleWindows    *uint32           `json:"visible_windows"`
	MinimizedWindows  *uint32           `json:"minimized_windows"`
	Foreground        *bool             `json:"has_foreground_window"`
	Errors            map[string]string `json:"errors,omitempty"`
}

type Record struct {
	Schema     int             `json:"schema"`
	Event      string          `json:"event"`
	UTC        string          `json:"utc"`
	ElapsedMS  int64           `json:"elapsed_ms"`
	Identity   *Identity       `json:"process,omitempty"`
	Metrics    *Metrics        `json:"metrics,omitempty"`
	Native     *NativeSample   `json:"native,omitempty"`
	Internal   *InternalSample `json:"internal,omitempty"`
	ObserverMS *float64        `json:"observer_ms,omitempty"`
	Info       any             `json:"info,omitempty"`
}

func ptr[T any](v T) *T { return &v }

func addDeltas(m *Metrics, previous Metrics, seconds float64) {
	if seconds <= 0 {
		return
	}
	if m.CPUSeconds != nil && previous.CPUSeconds != nil && *m.CPUSeconds >= *previous.CPUSeconds {
		m.CPUOneCorePercent = ptr((*m.CPUSeconds - *previous.CPUSeconds) * 100 / seconds)
	}
	if m.PageFaults != nil && previous.PageFaults != nil && *m.PageFaults >= *previous.PageFaults {
		m.PageFaultDelta = ptr(uint64(*m.PageFaults - *previous.PageFaults))
	}
}

const Limitations = "Trends are observations, not proof of a leak or GC cause. Page faults include soft faults. Working set may change with caching. IO includes files/devices/network and is not network bandwidth. IsHungAppWindow is only a window responsiveness hint. Native pending_send_records are instantaneous send records, not receive backlog, packet loss, RTT or application delivery. No keys, chat, account IDs, packets, dumps or general memory are logged."
