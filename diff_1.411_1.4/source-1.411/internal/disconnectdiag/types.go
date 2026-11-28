package disconnectdiag

import (
	"fmt"
	"time"
)

// SchemaVersion is the event/summary schema written by this tool.
const SchemaVersion = 1

// GUI-visible observation states. "ended" is only reported after the session
// has been closed and its summary written.
const (
	StateMonitoring  = "monitoring"
	StateWaiting     = "waiting"
	StateQueryFailed = "query_failed"
	StateEnded       = "ended"
)

// Identity is a process identity, not just a PID. The creation FILETIME
// prevents a reused PID from being treated as the same client instance.
type Identity struct {
	PID     uint32 `json:"pid"`
	Created uint64 `json:"created_filetime"`
}

func (i Identity) Key() string { return fmt.Sprintf("%d-%d", i.PID, i.Created) }

func (i Identity) CreatedHex() string { return fmt.Sprintf("0x%016X", i.Created) }

// Candidate is one process whose executable name is Client.exe. It is only a
// discovery hint; Attach still verifies the exact path and creation time.
type Candidate struct {
	PID uint32
}

// Target is a query-only process handle. Implementations must never write to,
// inject into, suspend, or terminate the observed process.
type Target interface {
	Identity() Identity
	// Poll reports whether the process has exited and, if so, its raw Windows
	// exit code. A non-nil error means the exit state could not be queried.
	Poll() (exited bool, code uint32, err error)
	Close()
}

// ConnInfo is one TCP table row owned by an observed game process. It contains
// no payload, no local address and no other process data.
type ConnInfo struct {
	Proto      string `json:"proto"`
	LocalPort  uint16 `json:"local_port"`
	RemoteIP   string `json:"remote_ip"`
	RemotePort uint16 `json:"remote_port"`
	State      string `json:"state"`
	Configured bool   `json:"configured_server"`
}

// IfaceSnapshot is a summary of local interface up/down state. It deliberately
// omits addresses and other identifying details.
type IfaceSnapshot struct {
	Total  int
	Up     int
	State  map[uint32]bool
	Names  map[uint32]string
	Errors int
}

// IfaceChange is a single up/down observation. New = "up", removed = "down".
type IfaceChange struct {
	Name   string `json:"name"`
	Change string `json:"change"`
}

// Status is pushed to the GUI. It never contains account, chat or payload data.
type Status struct {
	State      string
	Detail     string
	Aux        AuxObservation
	Alive      int
	SessionDir string
	Reason     string
}

// Deps groups platform and test-injectable observations.
type Deps struct {
	Now        func() time.Time
	Discover   func() ([]Candidate, error)
	Attach     func(Candidate) (Target, error)
	ReadTCP    func(pids []uint32) (map[uint32][]ConnInfo, error)
	ReadIfaces func() (IfaceSnapshot, error)
	Aux        AuxSource
	Mark       <-chan struct{}
}

// Record is one JSONL event line.
type Record struct {
	Schema    int       `json:"schema"`
	Seq       int64     `json:"seq"`
	UTC       string    `json:"utc"`
	ElapsedMS int64     `json:"elapsed_ms"`
	Event     string    `json:"event"`
	Process   *Identity `json:"process,omitempty"`
	Info      any       `json:"info,omitempty"`
}

// TimelineEntry is the bounded pre-mark window embedded in a mark event.
type TimelineEntry struct {
	UTC       string `json:"utc"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Event     string `json:"event"`
	Detail    string `json:"detail,omitempty"`
}

// InstanceSummary is the final state of one observed client lifecycle.
type InstanceSummary struct {
	Identity        Identity `json:"process"`
	StartedUTC      string   `json:"started_utc"`
	EndedUTC        string   `json:"ended_utc,omitempty"`
	Exited          bool     `json:"exit_observed"`
	ExitCodeRaw     uint32   `json:"exit_code_raw,omitempty"`
	ExitCodeHex     string   `json:"exit_code_hex,omitempty"`
	ExitCodeKnown   bool     `json:"exit_code_known"`
	ExitError       string   `json:"exit_error,omitempty"`
	ConnectionSeen  int      `json:"connections_observed"`
	LastConnections int      `json:"last_connection_count"`
}

// TCPStats aggregates local TCP table observations.
type TCPStats struct {
	Added                     int    `json:"added"`
	Removed                   int    `json:"removed"`
	StateChanged              int    `json:"state_changed"`
	ConfiguredAdded           int    `json:"configured_added"`
	ConfiguredRemoved         int    `json:"configured_removed"`
	ConfiguredZeroTransitions int    `json:"configured_zero_transitions"`
	UnknownPeriods            int    `json:"unknown_periods"`
	UnknownSeconds            int64  `json:"unknown_seconds"`
	LastState                 string `json:"last_state"`
}

// IfaceStats aggregates interface up/down observations.
type IfaceStats struct {
	Changes        int    `json:"changes"`
	UnknownPeriods int    `json:"unknown_periods"`
	UnknownSeconds int64  `json:"unknown_seconds"`
	LastUp         int    `json:"last_up"`
	LastDown       int    `json:"last_down"`
	LastObserved   string `json:"last_observed_utc,omitempty"`
}

// MarkSummary records one explicit user mark.
type MarkSummary struct {
	UTC         string `json:"utc"`
	ElapsedMS   int64  `json:"elapsed_ms"`
	Alive       int    `json:"alive_clients"`
	Configured  int    `json:"configured_server_connections"`
	TCPUnknown  bool   `json:"tcp_unknown"`
	TimelineLen int    `json:"timeline_entries"`
}

// Summary is both summary.json and the source for the Chinese text summary.
type Summary struct {
	Schema           int               `json:"schema"`
	Reason           string            `json:"reason"`
	StartedUTC       string            `json:"started_utc"`
	EndedUTC         string            `json:"ended_utc"`
	ElapsedMS        int64             `json:"elapsed_ms"`
	DurationLimitMS  int64             `json:"duration_limit_ms"`
	IntervalMS       int64             `json:"interval_ms"`
	MaxInstances     int               `json:"max_instances"`
	BudgetBytes      int64             `json:"budget_bytes"`
	WrittenBytes     int64             `json:"written_bytes"`
	ConfiguredServer string            `json:"configured_server"`
	Instances        []InstanceSummary `json:"instances"`
	TCP              TCPStats          `json:"tcp"`
	Interfaces       IfaceStats        `json:"interfaces"`
	Marks            []MarkSummary     `json:"marks"`
	MarkTotal        int               `json:"mark_total"`
	Aux              AuxObservation    `json:"auxiliary_optimization"`
	AuxSamples       int               `json:"auxiliary_valid_samples"`
	AuxNoSample      int               `json:"auxiliary_no_sample_periods"`
	Limitations      []string          `json:"limitations"`
}
