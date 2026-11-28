//go:build windows

package disconnectdiag

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"sort"
	"syscall"
	"unsafe"
)

const (
	tcpTableOwnerPIDAll = 5
	maxTCPTableBytes    = 8 << 20
)

var (
	iphlpapi                = syscall.NewLazyDLL("iphlpapi.dll")
	procGetExtendedTcpTable = iphlpapi.NewProc("GetExtendedTcpTable")
)

// readTargetTCP queries the OS TCP tables and keeps only rows owned by the
// exact tracked PIDs. A query error is an error, never an empty snapshot.
func readTargetTCP(pids []uint32) (map[uint32][]ConnInfo, error) {
	allowed := make(map[uint32]bool, len(pids))
	for _, pid := range pids {
		allowed[pid] = true
	}
	out := make(map[uint32][]ConnInfo, len(pids))
	for _, pid := range pids {
		out[pid] = nil
	}
	v4, err := readTCPTable(syscall.AF_INET)
	if err != nil {
		return nil, err
	}
	for _, conn := range parseTCPRows4(v4) {
		if allowed[conn.pid] {
			out[conn.pid] = append(out[conn.pid], conn.info)
		}
	}
	v6, err := readTCPTable(syscall.AF_INET6)
	if err != nil {
		return nil, err
	}
	for _, conn := range parseTCPRows6(v6) {
		if allowed[conn.pid] {
			out[conn.pid] = append(out[conn.pid], conn.info)
		}
	}
	for pid := range out {
		sort.Slice(out[pid], func(i, j int) bool {
			a, b := out[pid][i], out[pid][j]
			if a.Proto != b.Proto {
				return a.Proto < b.Proto
			}
			if a.RemoteIP != b.RemoteIP {
				return a.RemoteIP < b.RemoteIP
			}
			if a.RemotePort != b.RemotePort {
				return a.RemotePort < b.RemotePort
			}
			return a.State < b.State
		})
	}
	return out, nil
}

type tcpRow struct {
	pid  uint32
	info ConnInfo
}

func readTCPTable(family uint32) ([]byte, error) {
	var size uint32
	result, _, _ := procGetExtendedTcpTable.Call(
		0,
		uintptr(unsafe.Pointer(&size)),
		0,
		uintptr(family),
		uintptr(tcpTableOwnerPIDAll),
		0,
	)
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
		if size > maxTCPTableBytes {
			return nil, errors.New("TCP table exceeds read limit")
		}
		buffer := make([]byte, size)
		needed := size
		result, _, _ = procGetExtendedTcpTable.Call(
			uintptr(unsafe.Pointer(&buffer[0])),
			uintptr(unsafe.Pointer(&needed)),
			0,
			uintptr(family),
			uintptr(tcpTableOwnerPIDAll),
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
	return nil, errors.New("TCP table retry exhausted")
}

func parseTCPRows4(data []byte) []tcpRow {
	const rowSize = 24
	if len(data) < 4 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(data[:4]))
	if count > (len(data)-4)/rowSize {
		count = (len(data) - 4) / rowSize
	}
	rows := make([]tcpRow, 0, count)
	for i := 0; i < count; i++ {
		offset := 4 + i*rowSize
		state := binary.LittleEndian.Uint32(data[offset:])
		localPort := binary.LittleEndian.Uint32(data[offset+8:])
		remoteAddr := binary.LittleEndian.Uint32(data[offset+12:])
		remotePort := binary.LittleEndian.Uint32(data[offset+16:])
		pid := binary.LittleEndian.Uint32(data[offset+20:])
		rows = append(rows, tcpRow{pid: pid, info: ConnInfo{
			Proto:      "tcp4",
			LocalPort:  networkPort(localPort),
			RemoteIP:   ipv4String(remoteAddr),
			RemotePort: networkPort(remotePort),
			State:      tcpStateName(state),
		}})
	}
	return rows
}

func parseTCPRows6(data []byte) []tcpRow {
	const rowSize = 56
	if len(data) < 4 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(data[:4]))
	if count > (len(data)-4)/rowSize {
		count = (len(data) - 4) / rowSize
	}
	rows := make([]tcpRow, 0, count)
	for i := 0; i < count; i++ {
		offset := 4 + i*rowSize
		localPort := binary.LittleEndian.Uint32(data[offset+20:])
		remote := data[offset+24 : offset+40]
		remotePort := binary.LittleEndian.Uint32(data[offset+44:])
		state := binary.LittleEndian.Uint32(data[offset+48:])
		pid := binary.LittleEndian.Uint32(data[offset+52:])
		rows = append(rows, tcpRow{pid: pid, info: ConnInfo{
			Proto:      "tcp6",
			LocalPort:  networkPort(localPort),
			RemoteIP:   netipFrom16(remote),
			RemotePort: networkPort(remotePort),
			State:      tcpStateName(state),
		}})
	}
	return rows
}

func networkPort(value uint32) uint16 {
	port := uint16(value)
	return port>>8 | port<<8
}

func ipv4String(value uint32) string {
	raw := [4]byte{}
	binary.LittleEndian.PutUint32(raw[:], value)
	return addrString(raw[:])
}

func netipFrom4(raw [4]byte) string {
	return addrString(raw[:])
}

func netipFrom16(raw []byte) string {
	if len(raw) != 16 {
		return "::"
	}
	// IPv4-mapped IPv6 addresses are reported as their IPv4 form so matching
	// against configs/network.json stays simple.
	allZeroPrefix := true
	for _, b := range raw[:10] {
		if b != 0 {
			allZeroPrefix = false
			break
		}
	}
	if allZeroPrefix && raw[10] == 0xFF && raw[11] == 0xFF {
		return addrString(raw[12:16])
	}
	return addrString(raw)
}

func addrString(raw []byte) string {
	switch len(raw) {
	case 4:
		var a [4]byte
		copy(a[:], raw)
		return netip.AddrFrom4(a).String()
	case 16:
		var a [16]byte
		copy(a[:], raw)
		return netip.AddrFrom16(a).Unmap().String()
	default:
		return ""
	}
}

func tcpStateName(state uint32) string {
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
