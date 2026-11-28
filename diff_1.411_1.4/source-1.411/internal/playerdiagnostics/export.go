// Package playerdiagnostics exports a bounded, local player support archive.
package playerdiagnostics

import (
	"archive/zip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const Build = "player-log-export-20261122"
const maxTextBytes = 512 << 10
const maxArchiveText = 16 << 20

type Result struct {
	Archive      string
	Files        int
	Processes    int
	CrashReports int
	Warnings     []string
}
type exporter struct {
	root         string
	zip          *zip.Writer
	bytes        int
	files        int
	crashReports int
	warnings     []string
}

func ResolveRoot(candidate string) (string, error) {
	current, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(current); err == nil && !info.IsDir() {
		current = filepath.Dir(current)
	}
	for n := 0; n < 5; n++ {
		exe := filepath.Join(current, "runtime", "client-patched", "Client.exe")
		if info, err := os.Stat(exe); err == nil && info.Mode().IsRegular() {
			canonical, err := filepath.EvalSymlinks(current)
			if err != nil {
				return "", err
			}
			return canonical, nil
		}
		next := filepath.Dir(current)
		if next == current {
			break
		}
		current = next
	}
	return "", errors.New("未找到所选 QQ堂的 runtime/client-patched/Client.exe")
}
func (e *exporter) add(name string, data []byte) error {
	if len(data) > 2<<20 || e.bytes+len(data) > maxArchiveText {
		e.warnings = append(e.warnings, "archive_limit:"+name)
		return nil
	}
	header := &zip.FileHeader{Name: name, Method: zip.Deflate}
	header.SetModTime(time.Now().UTC())
	entry, err := e.zip.CreateHeader(header)
	if err != nil {
		return err
	}
	if _, err := entry.Write(data); err != nil {
		return err
	}
	e.bytes += len(data)
	e.files++
	return nil
}
func (e *exporter) json(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return e.add(name, append(data, '\n'))
}
func (e *exporter) regular(relative string) (string, bool) {
	path := filepath.Join(e.root, filepath.FromSlash(relative))
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(e.root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	info, err := os.Stat(real)
	return real, err == nil && info.Mode().IsRegular()
}
func decodeText(data []byte) string {
	if len(data) >= 2 && ((data[0] == 0xff && data[1] == 0xfe) || (data[0] == 0xfe && data[1] == 0xff)) {
		return decodeUTF16Text(data)
	}
	data = []byte(strings.TrimPrefix(string(data), "\xef\xbb\xbf"))
	if utf8.Valid(data) {
		return string(data)
	}
	decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(data)
	if err == nil {
		return string(decoded)
	}
	return strings.ToValidUTF8(string(data), "\ufffd")
}
func readTail(path string) ([]byte, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, false, err
	}
	truncated := info.Size() > maxTextBytes
	if truncated {
		if _, err := file.Seek(-maxTextBytes, io.SeekEnd); err != nil {
			return nil, false, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(file, maxTextBytes))
	return data, truncated, err
}
func (e *exporter) log(relative string, requireCrash bool) error {
	path, ok := e.regular(relative)
	if !ok {
		return nil
	}
	data, trimmed, err := readTail(path)
	if err != nil {
		e.warnings = append(e.warnings, "log_unreadable:"+relative)
		return nil
	}
	text := decodeText(data)
	crash := strings.Contains(text, "EXCEPTION_") || strings.Contains(text, "出错地址") ||
		strings.Contains(strings.ToLower(text), "unhandled exception")
	if requireCrash && !crash {
		return nil
	}
	if crash {
		e.crashReports++
	}
	if trimmed {
		text = "[Earlier contents omitted; recent 512 KiB retained]\n" + text
	}
	return e.add("logs/"+relative, []byte(SanitizeText(text, e.root)))
}
func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func (e *exporter) modules() error {
	rows := []map[string]any{}
	relative := "runtime/client-patched"
	directory := filepath.Join(e.root, filepath.FromSlash(relative))
	files, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	names := []string{}
	for _, file := range files {
		ext := strings.ToLower(filepath.Ext(file.Name()))
		if !file.IsDir() && (ext == ".exe" || ext == ".dll" || ext == ".pyd") {
			names = append(names, relative+"/"+file.Name())
		}
	}
	for _, name := range []string{"QQTang-Client.exe", "runtime/bin/qqt-launcher-core.exe", "runtime/bin/qqt-login-immediate.exe", "runtime/bin/qqt-module-check.exe"} {
		if _, ok := e.regular(name); ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) > 128 {
		names = names[:128]
		e.warnings = append(e.warnings, "module_inventory_limited")
	}
	for _, name := range names {
		path, ok := e.regular(name)
		if !ok {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if info.Size() > 128<<20 {
			continue
		}
		row := map[string]any{"file": name, "bytes": info.Size(), "modified_utc": info.ModTime().UTC().Format(time.RFC3339)}
		h, err := hashFile(path)
		if err != nil {
			row["read_error"] = true
		} else {
			row["sha256"] = h
		}
		rows = append(rows, row)
	}
	return e.json("module-files.json", rows)
}
func (e *exporter) configurations() error {
	rows := map[string]map[string]string{}
	allowed := map[string]map[string]bool{
		"options":  {"limitfps": true},
		"timing":   {"localoperationmode": true, "localoperationpolicy": true, "highresolutionclock": true, "localoperationhz": true, "local1024enabled": true},
		"render":   {"hd": true, "enabled": true, "sharpness": true, "filter": true, "mode": true},
		"graphics": {"hduienabled": true, "sharpness": true, "stretchfilter": true},
	}
	for _, relative := range []string{"runtime/client-patched/config/GameCFG.ini", "runtime/client-patched/config/HDUI.ini", "runtime/client-patched/qqt-features.ini"} {
		path, ok := e.regular(relative)
		if !ok {
			continue
		}
		data, _, err := readTail(path)
		if err != nil {
			continue
		}
		section := ""
		values := map[string]string{}
		for _, line := range strings.Split(decodeText(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = strings.ToLower(strings.Trim(line, "[]"))
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key = strings.ToLower(strings.TrimSpace(key))
			if allowed[section][key] && len(value) < 120 {
				values[section+"."+key] = SanitizeText(strings.TrimSpace(value), e.root)
			}
		}
		rows[relative] = values
	}
	return e.json("frame-and-display-settings.json", rows)
}
func (e *exporter) logs() error {
	// The allowlist excludes login state, account files, databases and full memory dumps.
	dirs := []string{"runtime/logs", "runtime/client-patched", "runtime/client-patched/TenioLog", "runtime/client-patched/error", "runtime/client-patched/log"}
	total := 0
	for _, dir := range dirs {
		directory := filepath.Join(e.root, filepath.FromSlash(dir))
		entries, err := os.ReadDir(directory)
		if err != nil {
			continue
		}
		type choice struct {
			name     string
			modified time.Time
		}
		candidates := []choice{}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			lower := strings.ToLower(entry.Name())
			ext := strings.ToLower(filepath.Ext(lower))
			if ext != ".log" && ext != ".txt" && ext != ".jsonl" && ext != ".err" {
				continue
			}
			if strings.Contains(lower, "login") || strings.Contains(lower, "account") || strings.Contains(lower, "auth") || strings.Contains(lower, "token") || strings.Contains(lower, "credential") {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if time.Since(info.ModTime()) > 7*24*time.Hour {
				continue
			}
			candidates = append(candidates, choice{entry.Name(), info.ModTime()})
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].modified.After(candidates[j].modified) })
		for _, file := range candidates {
			if total >= 48 {
				e.warnings = append(e.warnings, "log_file_limit")
				return nil
			}
			relative := dir + "/" + file.name
			lower := strings.ToLower(file.name)
			known := dir == "runtime/logs" && (lower == "launcher-ui.log" ||
				strings.HasPrefix(lower, "local-launcher.") || strings.HasPrefix(lower, "client-monitor") ||
				strings.HasPrefix(lower, "scene-") || strings.HasPrefix(lower, "boss-bubble-guard") ||
				strings.Contains(lower, "crash"))
			if dir == "runtime/client-patched" {
				known = lower == "gfx.log" || lower == "qqt-scale.log" || lower == "log.txt" ||
					lower == "qqtliveupdatelogfile.log"
			}
			before := e.files
			if err := e.log(relative, !known); err != nil {
				return err
			}
			if e.files > before {
				total++
			}
		}
	}
	return nil
}
func (e *exporter) release() error {
	path, ok := e.regular("release-manifest.json")
	if !ok {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var source map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(f, 64<<20)).Decode(&source); err != nil {
		e.warnings = append(e.warnings, "release_manifest_unreadable")
		return nil
	}
	result := map[string]json.RawMessage{}
	for _, key := range []string{"schema_version", "product_version", "client_build", "source_revision", "package_name", "deployment_scope", "generated_utc"} {
		if data, ok := source[key]; ok && len(data) < 512 {
			result[key] = data
		}
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	return e.add("release-version.json", []byte(SanitizeText(string(data), e.root)))
}
func Export(root, outputDirectory string) (Result, error) {
	return exportTriggered(root, outputDirectory, nil, nil)
}

// Preserve event-time dialog text before hashing files. Players may dismiss the
// original exception while the archive is being written.
func exportTriggered(root, outputDirectory string, trigger map[string]any, capturedDialogs []string) (Result, error) {
	root, err := ResolveRoot(root)
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(outputDirectory, 0700); err != nil {
		return Result{}, err
	}
	id := make([]byte, 4)
	if _, err := rand.Read(id); err != nil {
		return Result{}, err
	}
	name := "QQ堂玩家日志_" + time.Now().Format("20060102_150405") + "_" + hex.EncodeToString(id) + ".zip"
	destination := filepath.Join(outputDirectory, name)
	partial := destination + ".partial"
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Result{}, err
	}
	zipWriter := zip.NewWriter(file)
	complete := false
	defer func() {
		zipWriter.Close()
		file.Close()
		if !complete {
			os.Remove(partial)
		}
	}()
	e := &exporter{root: root, zip: zipWriter}
	var targetPID uint32
	if trigger != nil {
		targetPID, _ = trigger["pid"].(uint32)
	}
	observation := observeTarget(root, targetPID)
	dialogs := capturedDialogs
	if len(dialogs) == 0 {
		dialogs = CrashDialogs(observation.Processes)
	}
	if trigger != nil {
		if err := e.json("automatic-trigger.json", trigger); err != nil {
			return Result{}, err
		}
	}
	tasks := []func() error{e.modules, e.configurations, e.release, e.logs}
	for _, task := range tasks {
		if err := task(); err != nil {
			return Result{}, err
		}
	}
	if err := e.json("process-scene-snapshot.json", observation); err != nil {
		return Result{}, err
	}
	for i, text := range dialogs {
		if err := e.add(fmt.Sprintf("current-crash-dialog-%02d.txt", i+1), []byte(SanitizeText(text, root))); err != nil {
			return Result{}, err
		}
		e.crashReports++
	}
	windowsEvents, eventErr := WindowsErrors(root)
	if eventErr != "" {
		e.warnings = append(e.warnings, eventErr)
	}
	for i, text := range windowsEvents {
		if err := e.add(fmt.Sprintf("windows/application-error-%02d.json", i+1), []byte(SanitizeText(text, root))); err != nil {
			return Result{}, err
		}
	}
	readme := "QQ堂玩家诊断日志\n" +
		"请将本压缩包发给 924162422-海豚。\n" +
		"模块哈希用于确认实际安装文件。日志只保留近期内容并经过自动脱敏。\n" +
		"process-scene-snapshot.json 是点击导出时的只读快照。它不等于崩溃瞬间的异常上下文。\n" +
		"Windows 错误事件和游戏现存崩溃报告用于定位异常代码、出错模块和偏移。\n" +
		"如果导出时游戏已关闭，无法补采当时的场景状态、寄存器和已消失的对局消息。\n" +
		"本包不含登录资料、玩家数据库或原始内存转储。\n"
	if err := e.add("分析说明.txt", []byte(readme)); err != nil {
		return Result{}, err
	}
	summary := map[string]any{"schema": 1, "tool_build": Build, "exported_utc": time.Now().UTC().Format(time.RFC3339),
		"recipient": "924162422-海豚", "included_files_before_summary": e.files,
		"running_game_processes": len(observation.Processes), "crash_reports": e.crashReports,
		"windows_error_events": len(windowsEvents), "warnings": e.warnings,
		"collection":                 "existing logs and export-time read-only observation",
		"original_exception_context": "included only if an existing crash report provides it",
		"raw_memory_dump_included":   false, "credentials_files_included": false}
	if err := e.json("导出摘要.json", summary); err != nil {
		return Result{}, err
	}
	if err := zipWriter.Close(); err != nil {
		return Result{}, err
	}
	if err := file.Sync(); err != nil {
		return Result{}, err
	}
	if err := file.Close(); err != nil {
		return Result{}, err
	}
	if err := os.Rename(partial, destination); err != nil {
		return Result{}, err
	}
	complete = true
	return Result{Archive: destination, Files: e.files, Processes: len(observation.Processes),
		CrashReports: e.crashReports, Warnings: e.warnings}, nil
}
