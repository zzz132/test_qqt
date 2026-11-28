//go:build windows

package disconnectdiag

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	adapterSkipFlags = 0x1 | 0x2 | 0x4 | 0x8 // unicast, anycast, multicast, dns
	ifTypeLoopback   = 24
	ifOperStatusUp   = 1
	maxAdapters      = 4096
)

// readInterfaces reads only adapter up/down status and friendly names. It does
// not collect addresses or gateway information.
func readInterfaces() (IfaceSnapshot, error) {
	size := uint32(15 << 10)
	var buffer []byte
	var first *windows.IpAdapterAddresses
	ready := false
	for attempt := 0; attempt < 6; attempt++ {
		buffer = make([]byte, size)
		first = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
		err := windows.GetAdaptersAddresses(0, adapterSkipFlags, 0, first, &size)
		if err == nil {
			ready = true
			break
		}
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			if size > 4<<20 {
				return IfaceSnapshot{}, errors.New("adapter table exceeds read limit")
			}
			continue
		}
		return IfaceSnapshot{}, err
	}
	if !ready || first == nil {
		return IfaceSnapshot{}, errors.New("adapter table unavailable")
	}
	snapshot := IfaceSnapshot{State: make(map[uint32]bool), Names: make(map[uint32]string)}
	count := 0
	for adapter := first; adapter != nil; adapter = adapter.Next {
		count++
		if count > maxAdapters {
			return IfaceSnapshot{}, errors.New("adapter list iteration limit")
		}
		if adapter.IfType == ifTypeLoopback {
			continue
		}
		snapshot.Total++
		up := adapter.OperStatus == ifOperStatusUp
		snapshot.State[adapter.IfIndex] = up
		if up {
			snapshot.Up++
		}
		name := ""
		if adapter.FriendlyName != nil {
			name = windows.UTF16PtrToString(adapter.FriendlyName)
		}
		snapshot.Names[adapter.IfIndex] = name
	}
	return snapshot, nil
}
