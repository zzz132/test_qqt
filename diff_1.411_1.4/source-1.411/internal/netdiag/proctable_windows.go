package netdiag

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"
	"syscall"
	"unsafe"
)

const (
	tcpTableOwnerPIDAll = 5
	udpTableOwnerPID    = 1
	maxTableBytes       = 8 << 20
	processQueryLimited = 0x1000
	th32csSnapProcess   = 0x00000002
)

var (
	iphlpapi                       = syscall.NewLazyDLL("iphlpapi.dll")
	procGetExtendedTcpTable        = iphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTable        = iphlpapi.NewProc("GetExtendedUdpTable")
	procProcess32FirstW            = kernel32.NewProc("Process32FirstW")
	procProcess32NextW             = kernel32.NewProc("Process32NextW")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procGetProcessTimes            = kernel32.NewProc("GetProcessTimes")
)

// rawProcess is one OS process observation.
type rawProcess struct {
	PID           uint32
	Name          string
	ExePath       string
	CreationTicks uint64 // FILETIME 100ns; 0 when unavailable
	CreationKnown bool
}

type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

func listClientProcesses() ([]rawProcess, error) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(th32csSnapProcess, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(snapshot)

	var entry processEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	ok, _, callErr := procProcess32FirstW.Call(uintptr(snapshot), uintptr(unsafe.Pointer(&entry)))
	if ok == 0 {
		if callErr != syscall.Errno(0) {
			return nil, callErr
		}
		return nil, nil
	}
	var result []rawProcess
	for {
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, "Client.exe") || strings.EqualFold(name, "QQTang-Client.exe") {
			process := rawProcess{PID: entry.ProcessID, Name: name}
			if handle, openErr := syscall.OpenProcess(processQueryLimited, false, entry.ProcessID); openErr == nil {
				if path, pathOK := processImagePath(handle); pathOK {
					process.ExePath = path
				}
				if ticks, created := processCreationTicks(handle); created {
					process.CreationTicks = ticks
					process.CreationKnown = true
				}
				_ = syscall.CloseHandle(handle)
			}
			result = append(result, process)
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
		ok, _, callErr = procProcess32NextW.Call(uintptr(snapshot), uintptr(unsafe.Pointer(&entry)))
		if ok == 0 {
			_ = callErr
			break
		}
	}
	return result, nil
}

func processImagePath(handle syscall.Handle) (string, bool) {
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImageNameW.Call(
		uintptr(handle),
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ok == 0 || size == 0 {
		return "", false
	}
	if int(size) > len(buf) {
		size = uint32(len(buf))
	}
	path := syscall.UTF16ToString(buf[:size])
	return path, path != ""
}

func processCreationTicks(handle syscall.Handle) (uint64, bool) {
	var creation, exit, kernel, user syscall.Filetime
	ok, _, _ := procGetProcessTimes.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(&creation)),
		uintptr(unsafe.Pointer(&exit)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if ok == 0 {
		return 0, false
	}
	ticks := uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime)
	return ticks, true
}

// runningClientExecutablePaths returns paths of currently running game clients.
func runningClientExecutablePaths() []string {
	processes, err := listClientProcesses()
	if err != nil {
		return nil
	}
	var paths []string
	for _, process := range processes {
		if process.ExePath != "" {
			paths = append(paths, process.ExePath)
		}
	}
	return paths
}

type tcpRowInfo struct {
	State      uint32
	LocalAddr  netip.Addr
	LocalPort  uint16
	RemoteAddr netip.Addr
	RemotePort uint16
	PID        uint32
}

type udpRowInfo struct {
	LocalAddr netip.Addr
	LocalPort uint16
	PID       uint32
}

var errTableTooLarge = errors.New("connection table too large")

func readTCPTable() ([]tcpRowInfo, error) {
	data, err := readIPHelperTable(procGetExtendedTcpTable, tcpTableOwnerPIDAll)
	if err != nil {
		return nil, err
	}
	const rowSize = 24
	if len(data) < 4 {
		return nil, nil
	}
	count := int(binary.LittleEndian.Uint32(data[:4]))
	if count > (len(data)-4)/rowSize {
		count = (len(data) - 4) / rowSize
	}
	rows := make([]tcpRowInfo, 0, count)
	for i := 0; i < count; i++ {
		offset := 4 + i*rowSize
		state := binary.LittleEndian.Uint32(data[offset:])
		localAddr := binary.LittleEndian.Uint32(data[offset+4:])
		localPort := binary.LittleEndian.Uint32(data[offset+8:])
		remoteAddr := binary.LittleEndian.Uint32(data[offset+12:])
		remotePort := binary.LittleEndian.Uint32(data[offset+16:])
		pid := binary.LittleEndian.Uint32(data[offset+20:])
		rows = append(rows, tcpRowInfo{
			State:      state,
			LocalAddr:  addrFromLittleEndian(localAddr),
			LocalPort:  networkPort(localPort),
			RemoteAddr: addrFromLittleEndian(remoteAddr),
			RemotePort: networkPort(remotePort),
			PID:        pid,
		})
	}
	return rows, nil
}

func readUDPTable() ([]udpRowInfo, error) {
	data, err := readIPHelperTable(procGetExtendedUdpTable, udpTableOwnerPID)
	if err != nil {
		return nil, err
	}
	const rowSize = 12
	if len(data) < 4 {
		return nil, nil
	}
	count := int(binary.LittleEndian.Uint32(data[:4]))
	if count > (len(data)-4)/rowSize {
		count = (len(data) - 4) / rowSize
	}
	rows := make([]udpRowInfo, 0, count)
	for i := 0; i < count; i++ {
		offset := 4 + i*rowSize
		localAddr := binary.LittleEndian.Uint32(data[offset:])
		localPort := binary.LittleEndian.Uint32(data[offset+4:])
		pid := binary.LittleEndian.Uint32(data[offset+8:])
		rows = append(rows, udpRowInfo{
			LocalAddr: addrFromLittleEndian(localAddr),
			LocalPort: networkPort(localPort),
			PID:       pid,
		})
	}
	return rows, nil
}

func readIPHelperTable(proc *syscall.LazyProc, class uint32) ([]byte, error) {
	var size uint32
	result, _, _ := proc.Call(0, uintptr(unsafe.Pointer(&size)), 0, syscall.AF_INET, uintptr(class), 0)
	if result == 0 && size == 0 {
		return nil, nil
	}
	if result != uintptr(syscall.ERROR_INSUFFICIENT_BUFFER) && result != 0 {
		return nil, syscall.Errno(result)
	}
	for attempt := 0; attempt < 4; attempt++ {
		if size == 0 {
			return nil, nil
		}
		if size > maxTableBytes {
			return nil, errTableTooLarge
		}
		buffer := make([]byte, size)
		needed := size
		result, _, _ = proc.Call(
			uintptr(unsafe.Pointer(&buffer[0])),
			uintptr(unsafe.Pointer(&needed)),
			0,
			syscall.AF_INET,
			uintptr(class),
			0,
		)
		if result == 0 {
			if int(needed) < len(buffer) {
				buffer = buffer[:needed]
			}
			return buffer, nil
		}
		if result != uintptr(syscall.ERROR_INSUFFICIENT_BUFFER) {
			return nil, syscall.Errno(result)
		}
		size = needed
	}
	return nil, errors.New("connection table retry exhausted")
}

func addrFromLittleEndian(value uint32) netip.Addr {
	var raw [4]byte
	binary.LittleEndian.PutUint32(raw[:], value)
	return netip.AddrFrom4(raw)
}

func networkPort(value uint32) uint16 {
	port := uint16(value)
	return port>>8 | port<<8
}

func tcpStateCode(state uint32) string {
	switch state {
	case 1:
		return "CLOSED"
	case 2:
		return "LISTEN"
	case 3:
		return "SYN_SENT"
	case 4:
		return "SYN_RCVD"
	case 5:
		return "ESTABLISHED"
	case 6:
		return "FIN_WAIT1"
	case 7:
		return "FIN_WAIT2"
	case 8:
		return "CLOSE_WAIT"
	case 9:
		return "CLOSING"
	case 10:
		return "LAST_ACK"
	case 11:
		return "TIME_WAIT"
	case 12:
		return "DELETE_TCB"
	default:
		return "UNKNOWN"
	}
}

func tcpStateLabel(state uint32) string {
	switch tcpStateCode(state) {
	case "CLOSED":
		return "已关闭"
	case "LISTEN":
		return "监听中"
	case "SYN_SENT":
		return "正在连接"
	case "SYN_RCVD":
		return "收到连接请求"
	case "ESTABLISHED":
		return "已建立"
	case "FIN_WAIT1":
		return "等待关闭（1）"
	case "FIN_WAIT2":
		return "等待关闭（2）"
	case "CLOSE_WAIT":
		return "被动关闭等待"
	case "CLOSING":
		return "关闭中"
	case "LAST_ACK":
		return "最后确认"
	case "TIME_WAIT":
		return "时间等待"
	case "DELETE_TCB":
		return "删除连接块"
	default:
		return "未知状态"
	}
}
