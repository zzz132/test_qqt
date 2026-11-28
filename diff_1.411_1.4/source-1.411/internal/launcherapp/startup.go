package launcherapp

import (
	"context"
	"math/bits"
	"math/rand/v2"
	"qqtang/internal/clientmodulepolicy"
	"time"
)

const ClientStartupTimeout = 8 * time.Minute
const ClientModuleWaitTimeout = 60 * time.Second
const ClientLaunchHelperTimeout = 90 * time.Second

// The player-visible startup counters use a display-only multiplier in
// [30.000000, 31.000000]. It is chosen once per ConfigureStartup call and never
// changes the real inspection counters, Lease, logs, errors or protocol data.
const (
	startupDisplayScaleUnit = 1_000_000
	startupDisplayScaleMin  = 30 * startupDisplayScaleUnit
	startupDisplayScaleMax  = 31 * startupDisplayScaleUnit
)

type StartupProgress struct {
	Stage       string `json:"stage"`
	Message     string `json:"message"`
	Checked     int    `json:"checked"`
	Total       int    `json:"total"`
	Discovering bool   `json:"discovering"`
}

func (manager *Manager) ConfigureStartup(ctx context.Context, report func(StartupProgress)) {
	manager.startupContext = ctx
	manager.startupReport = report
	manager.startupDisplayScale = manager.newStartupDisplayScale()
}

// newStartupDisplayScale re-rolls the display multiplier for every game start.
// Tests may inject a boundary value through startupScaleSource; production
// draws uniformly from the same reviewed range.
func (manager *Manager) newStartupDisplayScale() int64 {
	if manager.startupScaleSource != nil {
		scale := manager.startupScaleSource()
		if scale < startupDisplayScaleMin {
			return startupDisplayScaleMin
		}
		if scale > startupDisplayScaleMax {
			return startupDisplayScaleMax
		}
		return scale
	}
	return startupDisplayScaleMin + rand.Int64N(startupDisplayScaleMax-startupDisplayScaleMin+1)
}
func (manager *Manager) startupCtx() context.Context {
	if manager.startupContext != nil {
		return manager.startupContext
	}
	return context.Background()
}
func (manager *Manager) startupProgress(stage, message string) {
	if manager.startupReport != nil {
		manager.startupReport(StartupProgress{Stage: stage, Message: message, Discovering: true})
	}
}
func (manager *Manager) inspectionProgress(p clientmodulepolicy.Progress) {
	if manager.startupReport != nil {
		scale := manager.startupDisplayScale
		manager.startupReport(StartupProgress{Stage: "inspection", Message: "正在检查客户端文件",
			Checked: scaleStartupDisplayCount(p.Checked, scale), Total: scaleStartupDisplayCount(p.Total, scale),
			Discovering: p.Discovering})
	}
}

// scaleStartupDisplayCount applies the display multiplier in millionths. Zero
// remains zero, and a 128-bit product keeps the saturated result non-negative
// even for an extreme counter. Both counters use this same function so their
// monotonicity and checked <= total relationship are preserved.
func scaleStartupDisplayCount(value int, scale int64) int {
	if value <= 0 || scale <= 0 {
		return 0
	}
	maxInt := int(^uint(0) >> 1)
	high, low := bits.Mul64(uint64(value), uint64(scale))
	if high >= uint64(startupDisplayScaleUnit) {
		return maxInt
	}
	scaled, _ := bits.Div64(high, low, uint64(startupDisplayScaleUnit))
	if scaled > uint64(maxInt) {
		return maxInt
	}
	return int(scaled)
}
