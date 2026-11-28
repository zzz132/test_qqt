//go:build windows

package disconnectdiag

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	pydRel         = "runtime/client-patched/qqtfeatures.pyd"
	maxInstallHash = int64(64 << 20)
	vmReadAccess   = windows.PROCESS_QUERY_INFORMATION | windows.PROCESS_VM_READ
)

var (
	errUnlistedRead = errors.New("read is not in the fixed native whitelist")
	errReadRange    = errors.New("read exceeds the module image")
	errRoleUnstable = errors.New("role fields changed while reading")
)

type winNativeMemory struct {
	handle  windows.Handle
	profile *nativeProfile
	client  nativeModule
	pyd     nativeModule
	modules bool
}

func openNativeMemory(cfg *Config, id Identity, profile *nativeProfile) (*winNativeMemory, error) {
	handle, err := windows.OpenProcess(vmReadAccess, false, id.PID)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = windows.CloseHandle(handle)
		}
	}()
	path, err := processImagePath(handle)
	if err != nil {
		return nil, err
	}
	if !samePath(path, cfg.ClientPath) {
		return nil, errPathMismatch
	}
	var creation, exit, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return nil, err
	}
	if filetimeValue(creation) != id.Created {
		return nil, errPathMismatch
	}
	ok = true
	return &winNativeMemory{handle: handle, profile: profile}, nil
}

func (m *winNativeMemory) Modules() (nativeModules, error) {
	if m.modules {
		return nativeModules{Client: m.client, Pyd: m.pyd}, nil
	}
	handles := make([]windows.Handle, 1024)
	var needed uint32
	if err := windows.EnumProcessModulesEx(m.handle, &handles[0], uint32(len(handles))*uint32(unsafe.Sizeof(handles[0])), &needed, windows.LIST_MODULES_ALL); err != nil {
		return nativeModules{}, err
	}
	count := int(needed) / int(unsafe.Sizeof(handles[0]))
	if count > len(handles) {
		return nativeModules{}, errors.New("module table exceeds read limit")
	}
	var client, pyd nativeModule
	clientFound, pydFound := false, false
	for _, module := range handles[:count] {
		name, err := moduleFileName(m.handle, module)
		if err != nil {
			continue
		}
		base := filepath.Base(name)
		isClient := strings.EqualFold(base, "Client.exe")
		isPyd := strings.EqualFold(base, "qqtfeatures.pyd")
		if !isClient && !isPyd {
			continue
		}
		var info windows.ModuleInfo
		if err := windows.GetModuleInformation(m.handle, module, &info, uint32(unsafe.Sizeof(info))); err != nil {
			return nativeModules{}, err
		}
		item := nativeModule{Base: info.BaseOfDll, Size: info.SizeOfImage, Path: name}
		if isClient {
			if clientFound {
				return nativeModules{}, errors.New("multiple Client.exe modules")
			}
			client, clientFound = item, true
		} else {
			if pydFound {
				return nativeModules{}, errors.New("multiple qqtfeatures.pyd modules")
			}
			pyd, pydFound = item, true
		}
	}
	if !clientFound || !pydFound {
		return nativeModules{}, errors.New("required module is not loaded")
	}
	m.client, m.pyd, m.modules = client, pyd, true
	return nativeModules{Client: client, Pyd: pyd}, nil
}

func moduleFileName(handle windows.Handle, module windows.Handle) (string, error) {
	buf := make([]uint16, 32768)
	if err := windows.GetModuleFileNameEx(handle, module, &buf[0], uint32(len(buf))); err != nil {
		return "", err
	}
	return stripLongPathPrefix(windows.UTF16ToString(buf)), nil
}

func (m *winNativeMemory) ReadPyd(rva uint32, size int) ([]byte, error) {
	if !allowedPydRead(m.profile, rva, size) {
		return nil, errUnlistedRead
	}
	if _, err := m.Modules(); err != nil {
		return nil, err
	}
	if uint64(rva)+uint64(size) > uint64(m.pyd.Size) {
		return nil, errReadRange
	}
	return readProcess(m.handle, m.pyd.Base+uintptr(rva), size)
}

func (m *winNativeMemory) ReadClient(rva uint32, size int) ([]byte, error) {
	if !allowedClientRead(m.profile, rva, size) {
		return nil, errUnlistedRead
	}
	if _, err := m.Modules(); err != nil {
		return nil, err
	}
	if uint64(rva)+uint64(size) > uint64(m.client.Size) {
		return nil, errReadRange
	}
	return readProcess(m.handle, m.client.Base+uintptr(rva), size)
}

// ReadRole performs the only reads of the networked-role fields. Every read is
// an exact profile offset and at most four bytes; the actor read is allowed
// only for the local pointer returned by game+4b34 in this same guarded pass.
func (m *winNativeMemory) ReadRole(gamePointer uint32) (nativeRoleEvidence, error) {
	if m.profile == nil {
		return nativeRoleEvidence{}, errUnlistedRead
	}
	if _, err := m.Modules(); err != nil {
		return nativeRoleEvidence{}, err
	}
	if gamePointer == 0 {
		return nativeRoleEvidence{}, nil
	}
	p := m.profile
	game := uintptr(gamePointer)
	var local uint32
	read := func(address uintptr, size int) ([]byte, error) {
		allowed := false
		switch {
		case address == m.client.Base+uintptr(p.GamePointerRVA) && size == 4:
			allowed = true
		case address == game+uintptr(p.GameLocalActorOffset) && size == 4:
			allowed = true
		case address == game+uintptr(p.GameArbitratorOffset) && size == 4:
			allowed = true
		case address == game+uintptr(p.GameHostIDOffset) && size == 2:
			allowed = true
		case local != 0 && address == uintptr(local)+uintptr(p.ActorHostIDOffset) && size == 2:
			allowed = true
		}
		if !allowed || size <= 0 || size > 4 {
			return nil, errUnlistedRead
		}
		data, err := readProcess(m.handle, address, size)
		if err != nil {
			return nil, err
		}
		if address == game+uintptr(p.GameLocalActorOffset) && size == 4 {
			local = binary.LittleEndian.Uint32(data)
		}
		return data, nil
	}
	return readNativeRole(read, p, m.client.Base, gamePointer)
}

func (m *winNativeMemory) ReadAutonomyRecord(slot uint32) (autonomyRecordSlices, error) {
	p := m.profile
	if p == nil {
		return autonomyRecordSlices{}, errUnlistedRead
	}
	if slot >= p.AutonomyRecordSlots {
		return autonomyRecordSlices{}, errors.New("autonomy record slot out of range")
	}
	if _, err := m.Modules(); err != nil {
		return autonomyRecordSlices{}, err
	}
	offset := uint64(p.autonomyRecordsRVA()) + uint64(slot)*uint64(p.AutonomyRecordSize)
	if offset+uint64(p.AutonomyRecordSize) > uint64(m.pyd.Size) {
		return autonomyRecordSlices{}, errReadRange
	}
	base := m.pyd.Base + uintptr(offset)
	headBefore, err := readAutonomyRecordSlice(m.handle, m.profile, base, 0, p.AutonomyRecordHeadSize)
	if err != nil {
		return autonomyRecordSlices{}, err
	}
	body, err := readAutonomyRecordSlice(m.handle, m.profile, base, p.AutonomyRecordBodyOffset, p.AutonomyRecordBodySize)
	if err != nil {
		return autonomyRecordSlices{}, err
	}
	headAfter, err := readAutonomyRecordSlice(m.handle, m.profile, base, 0, p.AutonomyRecordHeadSize)
	if err != nil {
		return autonomyRecordSlices{}, err
	}
	return autonomyRecordSlices{Slot: slot, HeadBefore: headBefore, Body: body, HeadAfter: headAfter}, nil
}

func readAutonomyRecordSlice(handle windows.Handle, p *nativeProfile, base uintptr, offset, size int) ([]byte, error) {
	allowed := p != nil && ((offset == 0 && size == p.AutonomyRecordHeadSize) ||
		(offset == p.AutonomyRecordBodyOffset && size == p.AutonomyRecordBodySize))
	if !allowed || !autonomyRecordSliceAllowed(offset, size) {
		return nil, errUnlistedRead
	}
	return readProcess(handle, base+uintptr(offset), size)
}

func readProcess(handle windows.Handle, address uintptr, size int) ([]byte, error) {
	if size <= 0 || size > int(pydHeadersSize) {
		return nil, errUnlistedRead
	}
	buffer := make([]byte, size)
	var got uintptr
	if err := windows.ReadProcessMemory(handle, address, &buffer[0], uintptr(size), &got); err != nil {
		return nil, err
	}
	if got != uintptr(size) {
		return nil, io.ErrUnexpectedEOF
	}
	return buffer, nil
}

func (m *winNativeMemory) Close() error {
	if m == nil || m.handle == 0 {
		return nil
	}
	err := windows.CloseHandle(m.handle)
	m.handle = 0
	return err
}

type nativeObserver struct {
	cfg *Config

	mu        sync.Mutex
	states    map[Identity]*nativeGeneration
	pinsReady bool
	clientSig string
	pydSig    string
	pins      nativePins
}

func newNativeObserver(cfg *Config) *nativeObserver {
	return &nativeObserver{cfg: cfg, states: make(map[Identity]*nativeGeneration)}
}

// Observe evaluates the exact live client(s). Hash and module-header pins are
// checked before any VM_READ handle is opened.
func (o *nativeObserver) Observe(alive []Identity, now time.Time) AuxObservation {
	if o == nil || o.cfg == nil {
		return AuxObservation{State: AuxNoSample, Detail: "尚无有效辅机样本（未配置只读计数来源；不判失效）"}
	}
	if len(alive) == 0 {
		return AuxObservation{State: AuxNoSample, Detail: "尚无有效辅机样本（无确切 Client.exe；不判失效）"}
	}
	pins := o.loadPins()
	if pins.Err != "" {
		return AuxObservation{State: AuxUnknownVersion, Detail: "版本/hash/模块头未知，未读内存（不判失效）"}
	}
	best := AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（无法打开确切 Client.exe 只读句柄，unknown），不判失效"}
	bestRank := 99
	for _, id := range alive {
		memory, err := openNativeMemory(o.cfg, id, pins.Profile)
		if err != nil {
			continue
		}
		gen := o.stateFor(id)
		obs := evalNative(memory, pins, o.cfg, gen, now)
		_ = memory.Close()
		obs.SamplePID = id.PID
		if obs.Native != nil {
			obs.Native.SamplePID = id.PID
		}
		if rank := auxRank(obs.State); rank < bestRank {
			best, bestRank = obs, rank
		}
		if bestRank == 0 {
			break
		}
	}
	if len(alive) > 1 {
		best.Detail += fmt.Sprintf("（共 %d 个客户端，展示 PID %d）", len(alive), best.SamplePID)
	}
	return best
}

func auxRank(state AuxState) int {
	switch state {
	case AuxCountersMoving:
		return 0
	case AuxCountersNoMove:
		return 1
	case AuxHookIncomplete:
		return 2
	case AuxNonValidSample:
		return 3
	case AuxHostMode:
		return 3
	case AuxUnknownVersion:
		return 4
	case AuxReadUnknown:
		return 5
	default:
		return 6
	}
}

func (o *nativeObserver) stateFor(id Identity) *nativeGeneration {
	o.mu.Lock()
	defer o.mu.Unlock()
	if gen := o.states[id]; gen != nil {
		return gen
	}
	if len(o.states) >= 64 {
		keys := make([]Identity, 0, len(o.states))
		for key := range o.states {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i].Key() < keys[j].Key() })
		delete(o.states, keys[0])
	}
	gen := &nativeGeneration{}
	o.states[id] = gen
	return gen
}

func (o *nativeObserver) loadPins() nativePins {
	o.mu.Lock()
	defer o.mu.Unlock()
	clientInfo, err := o.cfg.root.Lstat("runtime/client-patched/Client.exe")
	if err != nil {
		return nativePins{Err: "Client.exe stat failed"}
	}
	pydInfo, err := o.cfg.root.Lstat(pydRel)
	if err != nil {
		return nativePins{Err: "qqtfeatures.pyd stat failed"}
	}
	clientSig := signature(clientInfo)
	pydSig := signature(pydInfo)
	if o.pinsReady && clientSig == o.clientSig && pydSig == o.pydSig {
		return o.pins
	}
	clientHash, _, err := hashRootFile(o.cfg, "runtime/client-patched/Client.exe", maxInstallHash)
	if err != nil {
		return nativePins{Err: "Client.exe hash unavailable"}
	}
	pydHash, header, err := hashRootFileWithHeader(o.cfg, pydRel, maxInstallHash, int(pydHeadersSize))
	if err != nil {
		return nativePins{Err: "qqtfeatures.pyd hash unavailable"}
	}
	if !strings.EqualFold(clientHash, formalClientSHA256) {
		return o.cacheNegative(clientSig, pydSig, "Client.exe hash mismatch")
	}
	profile := nativeProfileFor(clientHash, pydHash)
	if profile == nil {
		return o.cacheNegative(clientSig, pydSig, "qqtfeatures.pyd hash mismatch")
	}
	if len(header) != int(profile.PydHeadersSize) {
		return o.cacheNegative(clientSig, pydSig, "qqtfeatures.pyd header unavailable")
	}
	if !profile.headerMatches(header) {
		return o.cacheNegative(clientSig, pydSig, "qqtfeatures.pyd header pin mismatch")
	}
	o.pins = nativePins{Profile: profile, ClientSHA256: clientHash, PydSHA256: pydHash, PydHeader: header}
	o.clientSig, o.pydSig, o.pinsReady = clientSig, pydSig, true
	return o.pins
}

func (o *nativeObserver) cacheNegative(clientSig, pydSig, reason string) nativePins {
	o.pins = nativePins{Err: reason}
	o.clientSig, o.pydSig, o.pinsReady = clientSig, pydSig, true
	return o.pins
}

func signature(info os.FileInfo) string {
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

func hashRootFile(cfg *Config, rel string, limit int64) (string, int64, error) {
	hash, _, n, err := hashRootFileInternal(cfg, rel, limit, 0)
	return hash, n, err
}

func hashRootFileWithHeader(cfg *Config, rel string, limit int64, headerSize int) (string, []byte, error) {
	hash, header, _, err := hashRootFileInternal(cfg, rel, limit, headerSize)
	return hash, header, err
}

func hashRootFileInternal(cfg *Config, rel string, limit int64, headerSize int) (string, []byte, int64, error) {
	info, err := cfg.root.Lstat(rel)
	if err != nil {
		return "", nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return "", nil, 0, errors.New("install file is not a bounded regular file")
	}
	if reparse, err := reparsePoint(filepath.Join(cfg.RootFinal, filepath.FromSlash(rel))); err != nil || reparse {
		return "", nil, 0, errors.New("install file is a reparse point")
	}
	f, err := cfg.root.Open(rel)
	if err != nil {
		return "", nil, 0, err
	}
	defer f.Close()
	final, ok := finalPathOfFile(f)
	if !ok || !within(cfg.RootFinal, final) {
		return "", nil, 0, errors.New("install file escaped the root")
	}
	hasher := sha256.New()
	n, err := io.Copy(hasher, io.LimitReader(f, limit+1))
	if err != nil {
		return "", nil, 0, err
	}
	if n > limit {
		return "", nil, 0, errors.New("install file exceeds hash limit")
	}
	header := []byte(nil)
	if headerSize > 0 {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return "", nil, 0, err
		}
		header = make([]byte, headerSize)
		if _, err := io.ReadFull(f, header); err != nil {
			return "", nil, 0, err
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), header, n, nil
}
