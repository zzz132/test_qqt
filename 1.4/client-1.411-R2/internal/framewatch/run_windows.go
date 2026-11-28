//go:build windows

package framewatch

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type Status struct {
	State        string
	Detail       string
	Second       float64
	Samples      int
	Rates        *Rates
	Sample       Sample
	Report       string
	LastMark     float64
	Presentation string
}
type Result struct {
	Directory string  `json:"directory"`
	Zip       string  `json:"zip"`
	Summary   Summary `json:"summary"`
}

func ReportParent() (string, error) {
	exe, e := os.Executable()
	if e != nil {
		return "", e
	}
	path := filepath.Join(filepath.Dir(exe), "诊断报告")
	if e = os.MkdirAll(path, 0700); e == nil {
		f, x := os.CreateTemp(path, ".write-check-")
		if x == nil {
			name := f.Name()
			f.Close()
			os.Remove(name)
			return path, nil
		}
	}
	local, e := os.UserCacheDir()
	if e != nil {
		return "", e
	}
	path = filepath.Join(local, "QQTangFrameWatch", "诊断报告")
	return path, os.MkdirAll(path, 0700)
}

func systemInfo() map[string]any {
	v := windows.RtlGetVersion()
	m := map[string]any{"os": "Windows", "major": v.MajorVersion, "minor": v.MinorVersion, "build": v.BuildNumber, "tool_arch": runtime.GOARCH, "logical_cpus": runtime.NumCPU()}
	if k, e := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); e == nil {
		defer k.Close()
		if name, _, e := k.GetStringValue("ProcessorNameString"); e == nil {
			m["cpu_model"] = name
		}
	}
	return m
}

func Run(ctx context.Context, c Candidate, parent string, duration time.Duration, marks <-chan struct{}, update func(Status)) (result Result, err error) {
	if duration <= 0 || duration > MaxDuration {
		return result, errors.New("采集时长必须在10分钟以内")
	}
	if parent == "" {
		return result, errors.New("没有报告目录")
	}
	if update == nil {
		update = func(Status) {}
	}
	update(Status{State: "正在核对版本", Detail: "仅打开只读句柄，核对引擎及功能模块"})
	r, e := Attach(c)
	if e != nil {
		return result, e
	}
	defer r.Close()
	if e = os.MkdirAll(parent, 0700); e != nil {
		return result, e
	}
	dir, e := os.MkdirTemp(parent, "QQ堂掉帧-"+time.Now().Format("20060102-150405")+"-")
	if e != nil {
		return result, e
	}
	result.Directory = dir
	// A file exists even when ETW cannot start; its explicit status is in the
	// companion JSON, rather than an invented 0 FPS value.
	if e = os.WriteFile(filepath.Join(dir, "画面提交.jsonl"), nil, 0600); e != nil {
		return result, e
	}
	meta := map[string]any{"tool_version": Version, "started": time.Now().Format(time.RFC3339), "identity": r.Identity(), "system": systemInfo(), "interval_ms": Interval.Milliseconds(), "duration_limit_seconds": duration.Seconds(), "read_only": true, "has_accounts_or_packets": false, "metric_meanings": []string{
		"main_loop_hz is frameStart counter delta within one stable native 3-second statistics epoch; it is NOT Present, GPU or display FPS",
		"HUD draw calls are an independent monotonic proxy, NOT proof of a presented frame",
		"own updates count positive native elapsed only; absent competitive hooks in V5 can report zero despite a running game",
		"scheduler rates aggregate all actors/callsites, NOT a per-Boss AI frequency",
		"CPU 100 percent means one logical CPU; position changes are observed, keyboard input is never recorded",
		"first interval statistics epoch can contain measurements from before this capture; minimized/foreground state is included",
	}}
	meta["render_config"] = renderConfig(filepath.Dir(c.Path))
	meta["render_config_meaning"] = "仅磁盘白名单开关；-1表示未设置/未知，不能作为运行中实际渲染状态"
	meta["presentation_collection"] = "separate pinned PresentMon ETW process; no input tracking; no game injection; per-frame results in 画面提交.jsonl"
	if e = writeJSON(filepath.Join(dir, "版本与环境.json"), meta); e != nil {
		return result, e
	}
	file, e := os.OpenFile(filepath.Join(dir, "时序样本.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return result, e
	}
	writer := bufio.NewWriterSize(file, 64<<10)
	start := time.Now()
	qpcStart, qpcFrequency := presentationOrigin()
	presentation := startPresentation(c.PID, dir, duration, qpcStart, qpcFrequency)
	defer presentation.finish()
	deadline := time.NewTimer(duration)
	defer deadline.Stop()
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	summary := Summary{Version: Version, Reason: "达到采集时限", Notes: []string{
		"主循环不是显示器呈现帧率；HUD绘制频率不是Present计数。计数桶重置、场景重建、回档和读取失败不跨界计算。",
		"Boss位置是每100ms抽样；该工具不测网络包、不测真实逐帧渲染耗时，也不能单凭此报告确认所有卡顿原因。",
		"走动与静止按采样坐标是否变化区分；请结合最小化/前台状态、手动标记和原始时序分析。",
	}}
	var anchor *Sample
	var latest Sample
	var lastRates *Rates
	var lastUpdate, lastSample, bytes float64
	consecutive := 0
	lastMark := -1.0
	loop := true
	for loop {
		select {
		case <-ctx.Done():
			summary.Reason = "玩家结束采集"
			loop = false
			continue
		case <-deadline.C:
			loop = false
			continue
		case <-marks:
			// The UI debounces markers. Keep a second bound here so a flooded
			// channel cannot grow memory or the report without limit.
			x := time.Since(start).Seconds()
			if len(summary.Marks) < 200 && x-lastMark >= 1 {
				summary.Marks = append(summary.Marks, x)
				lastMark = x
			}
			continue
		case <-ticker.C:
		}
		s, readErr := r.Read()
		if readErr != nil {
			summary.ReadErrors++
			consecutive++
			anchor = nil
			if time.Since(start).Seconds()-lastUpdate >= 1 {
				lastUpdate = time.Since(start).Seconds()
				update(Status{State: "等待有效样本", Detail: readErr.Error(), Second: lastUpdate, Samples: summary.Samples, Report: dir, LastMark: lastMark})
			}
			if consecutive >= 30 {
				summary.Reason = "连续3秒未取得有效样本：" + readErr.Error()
				loop = false
			}
			continue
		}
		consecutive = 0
		s.Second = time.Since(start).Seconds()
		s.GapMS = (s.Second - lastSample) * 1000
		lastSample = s.Second
		var rates *Rates
		if anchor == nil {
			v := s
			anchor = &v
		} else if s.Second-anchor.Second >= .95 {
			x := Measure(*anchor, s)
			rates = &x
			lastRates = &x
			v := s
			anchor = &v
		}
		data, x := EncodeSample(s, rates)
		if x != nil {
			err = x
			summary.Reason = "样本编码失败"
			break
		}
		if bytes+float64(len(data)+1) > 16<<20 {
			summary.Reason = "达到16MB样本上限"
			break
		}
		if _, x = writer.Write(append(data, '\n')); x != nil {
			err = x
			summary.Reason = "样本写入失败"
			break
		}
		bytes += float64(len(data) + 1)
		summary.Add(s, rates, r.profile.CompetitiveCounterMissing)
		latest = s
		if s.Second-lastUpdate >= 1 {
			lastUpdate = s.Second
			if x = writer.Flush(); x != nil {
				err = x
				summary.Reason = "报告写入失败"
				break
			}
			state := "正在采集"
			detail := r.Name() + " · 房间外"
			if s.Game {
				role := "辅机"
				if s.Host {
					role = "主机"
				}
				detail = fmt.Sprintf("%s · 地图%d · %s · Boss样本%d", r.Name(), s.Map, role, summary.BossSamples)
			}
			update(Status{State: state, Detail: detail, Second: s.Second, Samples: summary.Samples, Rates: lastRates, Sample: latest, Report: dir, LastMark: lastMark, Presentation: presentation.snapshot().Status})
		}
	}
	if e = writer.Flush(); e != nil && err == nil {
		err = e
	}
	if e = file.Close(); e != nil && err == nil {
		err = e
	}
	if summary.Samples == 0 {
		summary.Notes = append(summary.Notes, "没有有效游戏样本，不能用于判定游戏流畅度。")
	}
	update(Status{State: "正在整理逐帧记录", Detail: "关闭本次采集会话并生成报告", Second: time.Since(start).Seconds(), Samples: summary.Samples})
	ps := presentation.finish()
	if e = writeJSON(filepath.Join(dir, "画面提交摘要.json"), ps); e != nil {
		return result, e
	}
	summary.Notes = append(summary.Notes, "画面提交："+ps.Status+"。"+ps.Detail,
		"逐帧提交最多32MiB/18万条；ETW可能缺少显示证据，不能用主循环或无数据替代显示帧率。工具CPU计数仅含本GUI，配套采集进程另有开销。")
	result.Summary = summary
	if e = writeJSON(filepath.Join(dir, "摘要.json"), summary); e != nil {
		return result, e
	}
	if e = os.WriteFile(filepath.Join(dir, "诊断摘要.txt"), append([]byte{0xef, 0xbb, 0xbf}, []byte(summary.Text())...), 0600); e != nil {
		return result, e
	}
	if err != nil {
		return result, err
	}
	result.Zip = dir + ".zip"
	if e = zipReport(dir, result.Zip); e != nil {
		result.Zip = ""
		return result, e
	}
	return result, nil
}

func writeJSON(path string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	return os.WriteFile(path, append(b, '\n'), 0600)
}
func zipReport(dir, dest string) error {
	f, e := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	z := zip.NewWriter(f)
	for _, name := range []string{"版本与环境.json", "时序样本.jsonl", "摘要.json", "诊断摘要.txt", "画面提交.jsonl", "画面提交摘要.json"} {
		in, x := os.Open(filepath.Join(dir, name))
		if x != nil {
			z.Close()
			f.Close()
			return x
		}
		out, x := z.Create(name)
		if x == nil {
			limit := int64(17 << 20)
			if name == "画面提交.jsonl" {
				limit = maxPresentationBytes
			}
			var copied int64
			copied, x = io.Copy(out, io.LimitReader(in, limit+1))
			if x == nil && copied > limit {
				x = errors.New("报告文件超出大小上限")
			}
		}
		in.Close()
		if x != nil {
			z.Close()
			f.Close()
			return x
		}
	}
	if e = z.Close(); e != nil {
		f.Close()
		return e
	}
	return f.Close()
}
