//go:build windows

package playerdiagnostics

import (
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Observation struct {
	UTC              string               `json:"utc"`
	WindowsVersion   string               `json:"windows_version"`
	ToolArchitecture string               `json:"tool_architecture"`
	CPUs             int                  `json:"logical_cpus"`
	Processes        []ProcessObservation `json:"processes"`
	Warnings         []string             `json:"warnings,omitempty"`
}
type ProcessObservation struct {
	PID        uint32           `json:"pid"`
	StartedUTC string           `json:"started_utc,omitempty"`
	Modules    []map[string]any `json:"loaded_modules"`
	Scene      map[string]any   `json:"scene"`
	Warnings   []string         `json:"warnings,omitempty"`
}

func decodeUTF16Text(data []byte) string {
	words := make([]uint16, 0, len(data)/2)
	big := len(data) >= 2 && data[0] == 0xfe
	for i := 2; i+1 < len(data); i += 2 {
		if big {
			words = append(words, binary.BigEndian.Uint16(data[i:]))
		} else {
			words = append(words, binary.LittleEndian.Uint16(data[i:]))
		}
	}
	return string(utf16.Decode(words))
}
func processPath(handle windows.Handle) (string, error) {
	words := make([]uint16, 32768)
	n := uint32(len(words))
	if err := windows.QueryFullProcessImageName(handle, 0, &words[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(words[:n]), nil
}
func RunningRoots() []string {
	roots := []string{}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return roots
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	err = windows.Process32First(snapshot, &entry)
	for visits := 0; err == nil && visits < 65536; visits++ {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "Client.exe") {
			handle, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
			if e == nil {
				path, e := processPath(handle)
				windows.CloseHandle(handle)
				if e == nil {
					if root, e := ResolveRoot(path); e == nil {
						exists := false
						for _, old := range roots {
							if strings.EqualFold(old, root) {
								exists = true
							}
						}
						if !exists {
							roots = append(roots, root)
						}
					}
				}
			}
		}
		err = windows.Process32Next(snapshot, &entry)
	}
	return roots
}

type memoryReader struct {
	handle   windows.Handle
	bytes    uint32
	failures uint32
}

func (r *memoryReader) read(address uint32, size uint32) []byte {
	if size == 0 || size > 64<<10 || uint64(address)+uint64(size) > 1<<32 || r.bytes+size > 1<<20 {
		r.failures++
		return nil
	}
	r.bytes += size
	data := make([]byte, size)
	var got uintptr
	if err := windows.ReadProcessMemory(r.handle, uintptr(address), &data[0], uintptr(size), &got); err != nil || got != uintptr(size) {
		r.failures++
		return nil
	}
	return data
}
func (r *memoryReader) u32(address uint32) (uint32, bool) {
	data := r.read(address, 4)
	if data == nil {
		return 0, false
	}
	return binary.LittleEndian.Uint32(data), true
}
func finiteFloat(data []byte) any {
	f := float64(math.Float32frombits(binary.LittleEndian.Uint32(data)))
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return f
}
func (r *memoryReader) actors(game uint32) []map[string]any {
	result := []map[string]any{}
	limits := r.read(game+0x264c, 8)
	if limits == nil {
		return result
	}
	begin, end := binary.LittleEndian.Uint32(limits), binary.LittleEndian.Uint32(limits[4:])
	if begin == 0 || end < begin || (end-begin)%4 != 0 || end-begin > 256*4 {
		return result
	}
	pointers := r.read(begin, end-begin)
	if pointers == nil {
		return result
	}
	for offset := 0; offset < len(pointers); offset += 4 {
		address := binary.LittleEndian.Uint32(pointers[offset:])
		if address == 0 || address > 0xffffffff-0x404 {
			continue
		}
		body := r.read(address, 0x404)
		if body == nil {
			continue
		}
		result = append(result, map[string]any{
			"address":   fmt.Sprintf("0x%08X", address),
			"vtable":    fmt.Sprintf("0x%08X", binary.LittleEndian.Uint32(body)),
			"entity_id": binary.LittleEndian.Uint16(body[0x328:]),
			"x":         finiteFloat(body[0x338:]), "y": finiteFloat(body[0x33c:]),
			"owning_scene": fmt.Sprintf("0x%08X", binary.LittleEndian.Uint32(body[0x3fc:]))})
	}
	return result
}
func (r *memoryReader) bubbles(game uint32) ([]map[string]any, string) {
	result := []map[string]any{}
	header, ok := r.u32(game + 0x2250 + 0x18)
	if !ok || header == 0 {
		return result, "unavailable"
	}
	root, ok := r.u32(header + 4)
	if !ok {
		return result, "unavailable"
	}
	pending := []uint32{root}
	visited := map[uint32]bool{}
	for len(pending) > 0 && len(visited) < 512 {
		node := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if node == 0 || node == header || visited[node] {
			continue
		}
		visited[node] = true
		data := r.read(node, 16)
		if data == nil {
			continue
		}
		left, right := binary.LittleEndian.Uint32(data), binary.LittleEndian.Uint32(data[8:])
		pending = append(pending, left, right)
		object := binary.LittleEndian.Uint32(data[12:])
		body := r.read(object, 0x3c)
		if body == nil {
			continue
		}
		// The ordinary bubble constructor and Move slot are checked separately.
		if binary.LittleEndian.Uint32(body) != 0x7a35cc {
			continue
		}
		result = append(result, map[string]any{"address": fmt.Sprintf("0x%08X", object),
			"style":           fmt.Sprintf("0x%08X", binary.LittleEndian.Uint32(body[4:])),
			"owner_entity_id": binary.LittleEndian.Uint16(body[0x1c:]),
			"power":           binary.LittleEndian.Uint16(body[0x1e:]),
			"client_time":     binary.LittleEndian.Uint32(body[0x24:]),
			"row":             binary.LittleEndian.Uint16(body[0x28:]),
			"column":          binary.LittleEndian.Uint16(body[0x2a:])})
	}
	if len(pending) > 0 {
		return result, "limited"
	}
	return result, "read_only_tree_observation"
}
func (r *memoryReader) scene(base uint32) map[string]any {
	result := map[string]any{"taken_at_export": true, "exception_registers_captured": false}
	if base != 0x400000 {
		result["status"] = "unsupported_image_base"
		return result
	}
	expected := []byte{0x55, 0x8b, 0xec, 0x56, 0x8b, 0x75, 0x08}
	data := r.read(0x5d3c1d, uint32(len(expected)))
	if string(data) != string(expected) {
		result["status"] = "native_layout_signature_differs"
		return result
	}
	table, ok := r.u32(0x7a35cc + 0x1c)
	if !ok || table != 0x5df724 {
		result["status"] = "native_bubble_layout_differs"
		return result
	}
	game, ok := r.u32(0x80724c)
	if !ok || game == 0 {
		result["status"] = "lobby_or_scene_unavailable"
		return result
	}
	if game > 0xffffffff-0x5000 {
		result["status"] = "invalid_scene_pointer"
		return result
	}
	result["game_address"] = fmt.Sprintf("0x%08X", game)
	fields := map[string]uint32{"map_id": 0x806a8a, "state": game + 8,
		"scene_clock_ms": game + 0x4b48, "local_actor": game + 0x4b34, "host_actor": game + 0x4b40,
		"rule_pointer": game + 0x4ea4, "rows": game + 0x1310 + 0x3b7c, "columns": game + 0x1310 + 0x3b78}
	for name, at := range fields {
		if value, ok := r.u32(at); ok {
			result[name] = value
		}
	}
	if local, ok := result["local_actor"]; ok {
		result["is_host"] = local == result["host_actor"]
	}
	result["actors"] = r.actors(game)
	bubbles, status := r.bubbles(game)
	result["ordinary_bubbles"] = bubbles
	result["bubble_capture_status"] = status
	result["status"] = "export_time_snapshot"
	return result
}
func Observe(root string) Observation {
	return observeTarget(root, 0)
}

func observeTarget(root string, targetPID uint32) Observation {
	result := Observation{UTC: time.Now().UTC().Format(time.RFC3339), ToolArchitecture: runtime.GOARCH, CPUs: runtime.NumCPU(), Processes: []ProcessObservation{}}
	version := windows.RtlGetVersion()
	if version != nil {
		result.WindowsVersion = fmt.Sprintf("%d.%d.%d", version.MajorVersion, version.MinorVersion, version.BuildNumber)
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		result.Warnings = append(result.Warnings, "process_discovery_unavailable")
		return result
	}
	defer windows.CloseHandle(snapshot)
	expected := filepath.Join(root, "runtime", "client-patched", "Client.exe")
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	err = windows.Process32First(snapshot, &entry)
	for visits := 0; err == nil && visits < 65536; visits++ {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "Client.exe") &&
			(targetPID == 0 || targetPID == entry.ProcessID) {
			observation, matched := observeProcess(entry.ProcessID, expected, root)
			if matched {
				result.Processes = append(result.Processes, observation)
			}
		}
		if len(result.Processes) >= 8 {
			break
		}
		err = windows.Process32Next(snapshot, &entry)
	}
	return result
}
func observeProcess(pid uint32, expected, root string) (ProcessObservation, bool) {
	observation := ProcessObservation{PID: pid, Modules: []map[string]any{}}
	query, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return observation, false
	}
	path, err := processPath(query)
	if err != nil || !strings.EqualFold(filepath.Clean(path), expected) {
		windows.CloseHandle(query)
		return observation, false
	}
	var born, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(query, &born, &exit, &kernel, &user) == nil {
		observation.StartedUTC = time.Unix(0, born.Nanoseconds()).UTC().Format(time.RFC3339)
	}
	windows.CloseHandle(query)
	// VM_READ is requested only after matching the chosen installation.
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ, false, pid)
	if err != nil {
		observation.Warnings = append(observation.Warnings, "scene_read_permission_denied")
		return observation, true
	}
	defer windows.CloseHandle(handle)
	again, err := processPath(handle)
	var secondBorn windows.Filetime
	if err != nil || !strings.EqualFold(filepath.Clean(again), expected) ||
		windows.GetProcessTimes(handle, &secondBorn, &exit, &kernel, &user) != nil || secondBorn != born {
		observation.Warnings = append(observation.Warnings, "process_identity_changed")
		return observation, true
	}
	modules, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, pid)
	var clientBase uint32
	if err == nil {
		defer windows.CloseHandle(modules)
		module := windows.ModuleEntry32{Size: uint32(unsafe.Sizeof(windows.ModuleEntry32{}))}
		err = windows.Module32First(modules, &module)
		for n := 0; err == nil && n < 512; n++ {
			name := windows.UTF16ToString(module.Module[:])
			imagePath := windows.UTF16ToString(module.ExePath[:])
			relative, e := filepath.Rel(root, imagePath)
			app := e == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
			label := name
			if app {
				label = filepath.ToSlash(relative)
			}
			observation.Modules = append(observation.Modules, map[string]any{"module": label, "base": fmt.Sprintf("0x%08X", module.ModBaseAddr), "image_size": module.ModBaseSize, "game_directory": app})
			if strings.EqualFold(name, "Client.exe") && module.ModBaseAddr <= 0xffffffff {
				clientBase = uint32(module.ModBaseAddr)
			}
			err = windows.Module32Next(modules, &module)
		}
	} else {
		observation.Warnings = append(observation.Warnings, "module_list_unavailable")
	}
	reader := memoryReader{handle: handle}
	observation.Scene = reader.scene(clientBase)
	observation.Scene["read_bytes"] = reader.bytes
	observation.Scene["failed_reads"] = reader.failures
	return observation, true
}

var eventDLL = windows.NewLazySystemDLL("wevtapi.dll")
var eventQuery = eventDLL.NewProc("EvtQuery")
var eventNext = eventDLL.NewProc("EvtNext")
var eventRender = eventDLL.NewProc("EvtRender")
var eventClose = eventDLL.NewProc("EvtClose")

type eventXML struct {
	System struct {
		ID   string `xml:"EventID"`
		Time struct {
			UTC string `xml:"SystemTime,attr"`
		} `xml:"TimeCreated"`
	} `xml:"System"`
	Values []struct {
		Name string `xml:"Name,attr"`
		Text string `xml:",chardata"`
	} `xml:"EventData>Data"`
}

func WindowsErrors(root string) ([]string, string) {
	result := []string{}
	if err := eventQuery.Find(); err != nil {
		return result, "windows_event_api_unavailable"
	}
	channel, _ := windows.UTF16PtrFromString("Application")
	expression, _ := windows.UTF16PtrFromString("*[System[(EventID=1000 or EventID=1001) and TimeCreated[timediff(@SystemTime) <= 172800000]]]")
	query, _, _ := eventQuery.Call(0, uintptr(unsafe.Pointer(channel)), uintptr(unsafe.Pointer(expression)), 0x201)
	if query == 0 {
		return result, "windows_application_events_unavailable"
	}
	defer eventClose.Call(query)
	for n := 0; n < 128 && len(result) < 20; n++ {
		var handle uintptr
		var returned uint32
		ok, _, _ := eventNext.Call(query, 1, uintptr(unsafe.Pointer(&handle)), 100, 0, uintptr(unsafe.Pointer(&returned)))
		if ok == 0 || returned != 1 {
			break
		}
		var used, properties uint32
		eventRender.Call(0, handle, 1, 0, 0, uintptr(unsafe.Pointer(&used)), uintptr(unsafe.Pointer(&properties)))
		if used == 0 || used > 256<<10 {
			eventClose.Call(handle)
			continue
		}
		buffer := make([]uint16, (used+1)/2)
		ok, _, _ = eventRender.Call(0, handle, 1, uintptr(len(buffer)*2), uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&used)), uintptr(unsafe.Pointer(&properties)))
		eventClose.Call(handle)
		if ok == 0 {
			continue
		}
		var parsed eventXML
		if xml.Unmarshal([]byte(windows.UTF16ToString(buffer)), &parsed) != nil {
			continue
		}
		fields := map[string]string{"event_id": parsed.System.ID, "utc": parsed.System.Time.UTC}
		match := false
		allowed := map[string]bool{"AppName": true, "AppVersion": true, "ModuleName": true, "ModuleVersion": true, "ExceptionCode": true, "FaultingOffset": true, "AppPath": true, "ModulePath": true, "ProcessId": true, "AppTimeStamp": true, "ModuleTimeStamp": true, "P1": true, "P2": true, "P3": true, "P4": true, "P5": true, "P6": true, "P7": true, "P8": true, "EventName": true}
		for _, item := range parsed.Values {
			if (item.Name == "AppName" || item.Name == "P1") && strings.EqualFold(strings.TrimSpace(item.Text), "Client.exe") {
				match = true
			}
			if allowed[item.Name] {
				fields[item.Name] = item.Text
			}
		}
		if !match {
			continue
		}
		data, _ := json.MarshalIndent(fields, "", "  ")
		result = append(result, SanitizeText(string(data), root))
	}
	return result, ""
}
