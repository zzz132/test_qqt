//go:build windows

package disconnectdiag

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Formal 1.31 pins. The disk hash of Client.exe and qqtfeatures.pyd is checked
// before any VM_READ handle is opened. A different build is reported as unknown
// and is never read. The D42 constants below remain the defaults used by the
// original profile and its tests; the active layout always comes from the
// immutable nativeProfile selected for the exact hash+header pair.
const (
	formalClientSHA256 = "dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"
	formalPydSHA256    = "d42ae34ccff7ee3e57c29ad44b48e671fd2786c0886a90eaba8c1d707140700c"
	pairedPydSHA256    = "af40319beb94dfb4054fdfdbb47600612d32803da0a99f1238d2e8a1b6c0bb75"

	pydPreferredBase = uint32(0x10000000)
	pydSizeOfImage   = uint32(0x01336000)
	pydTimestamp     = uint32(1794486209)
	pydEntryRVA      = uint32(0x000012a0)
	pydHeadersSize   = uint32(0x00000400)
	pydImageBaseOff  = 172 // PE32 OptionalHeader.ImageBase offset in the 1024-byte header.

	clientRequiredBase       = uintptr(0x00400000)
	installedRVA             = uint32(0x0019d329)
	stateRVA                 = uint32(0x0019d330)
	stateReadSize            = 36
	trajectoryRVA            = uint32(0x001b937c)
	trajectorySize           = 32
	autonomyRVA              = uint32(0x001ad35c)
	autonomySize             = 32
	autonomyRecordsRVA       = autonomyRVA + autonomySize
	autonomyRecordSize       = 96
	autonomyRecordSlots      = 512
	autonomyRecordHeadSize   = 16
	autonomyRecordBodyOffset = 32
	autonomyRecordBodySize   = 64
	autonomyRecordsPerSample = 32
	autonomyQ                = 1024
	// Client constants are RVAs: the frozen source lists absolute VAs and the
	// client is pinned at base 0x400000. Do not add 0x400000 twice.
	hostFlagRVA     = uint32(0x00406a89)
	practiceFlagRVA = uint32(0x0045d97c)
	gamePointerRVA  = uint32(0x0040724c)

	// Peer-display candidate af40319b (paired-final). PE header:
	// timestamp 0x6af719a8, SizeOfImage 0x1337000, Entry 0x12a0,
	// headers 0x400, preferred base 0x10000000. llvm-nm:
	// localState 0x1019e330, autonomyDiagnostics 0x101ae35c,
	// trajectoryDiagnostics 0x101ba37c, realSecondaryRoutesInstalled
	// 0x1019e329, drawCharacter 0x1000ec20, realSecondary* wrappers
	// 0x1001dc90/dcb0/dcc0/dcd0.
	pairedPydSizeOfImage = uint32(0x01337000)
	pairedPydTimestamp   = uint32(0x6af719a8)
	pairedPydEntryRVA    = uint32(0x000012a0)
	pairedPydHeadersSize = uint32(0x00000400)
	pairedInstalledRVA   = uint32(0x0019e329)
	pairedStateRVA       = uint32(0x0019e330)
	pairedTrajectoryRVA  = uint32(0x001ba37c)
	pairedAutonomyRVA    = uint32(0x001ae35c)
)

type nativeCallHook struct {
	Name         string
	ClientRVA    uint32
	Opcode       byte
	PydTargetRVA uint32
	OriginalRVA  uint32
}

var movementHooks = []nativeCallHook{
	{Name: "receiveTurn", ClientRVA: 0x001d0a54, Opcode: 0xE8, PydTargetRVA: 0x0001cc60, OriginalRVA: 0x001d0b55},
	{Name: "tick", ClientRVA: 0x001abfb7, Opcode: 0xE8, PydTargetRVA: 0x0001cc80, OriginalRVA: 0x001d09d6},
	{Name: "plainAdvance", ClientRVA: 0x001d0a5b, Opcode: 0xE8, PydTargetRVA: 0x0001cc90, OriginalRVA: 0x001d13c2},
	{Name: "alignment", ClientRVA: 0x001d09ed, Opcode: 0xE8, PydTargetRVA: 0x0001cca0, OriginalRVA: 0x001d0f2b},
}

var drawHook = nativeCallHook{Name: "drawCharacter", ClientRVA: 0x000063a2, Opcode: 0xE9, PydTargetRVA: 0x0000df80, OriginalRVA: 0x00025220}

// nativeProfile is an immutable read contract for one exact qqtfeatures build.
// It binds every hash, PE pin, RVA and read size; callers must never mix fields
// from different profiles or reuse RVAs from one build for another process.
// AutonomyRecord stays an ABI-wide 96-byte ring record with four pointer slots
// at 16..31 that are never read.
type nativeProfile struct {
	Name             string
	ClientSHA256     string
	PydSHA256        string
	PydPreferredBase uint32
	PydSizeOfImage   uint32
	PydTimestamp     uint32
	PydEntryRVA      uint32
	PydHeadersSize   uint32

	HostFlagRVA     uint32
	PracticeFlagRVA uint32
	GamePointerRVA  uint32

	// Authoritative networked-role evidence inside the current game object.
	// local == arbitrator means this client owns native authority (host).
	GameLocalActorOffset uint32
	GameArbitratorOffset uint32
	GameHostIDOffset     uint32
	ActorHostIDOffset    uint32

	InstalledRVA  uint32
	StateRVA      uint32
	StateReadSize int

	TrajectoryRVA  uint32
	TrajectorySize int

	AutonomyRVA  uint32
	AutonomySize int

	AutonomyRecordSlots      uint32
	AutonomyRecordSize       uint32
	AutonomyRecordHeadSize   int
	AutonomyRecordBodyOffset int
	AutonomyRecordBodySize   int
	AutonomyRecordsPerSample int

	MovementHooks [4]nativeCallHook
	DrawHook      nativeCallHook
}

var formalD42Profile = &nativeProfile{
	Name:             "formal-1.31-d42",
	ClientSHA256:     formalClientSHA256,
	PydSHA256:        formalPydSHA256,
	PydPreferredBase: pydPreferredBase,
	PydSizeOfImage:   pydSizeOfImage,
	PydTimestamp:     pydTimestamp,
	PydEntryRVA:      pydEntryRVA,
	PydHeadersSize:   pydHeadersSize,

	HostFlagRVA:          hostFlagRVA,
	PracticeFlagRVA:      practiceFlagRVA,
	GamePointerRVA:       gamePointerRVA,
	GameLocalActorOffset: 0x4b34,
	GameArbitratorOffset: 0x4b40,
	GameHostIDOffset:     0x4b3c,
	ActorHostIDOffset:    0x328,

	InstalledRVA:  installedRVA,
	StateRVA:      stateRVA,
	StateReadSize: stateReadSize,

	TrajectoryRVA:  trajectoryRVA,
	TrajectorySize: trajectorySize,

	AutonomyRVA:  autonomyRVA,
	AutonomySize: autonomySize,

	AutonomyRecordSlots:      autonomyRecordSlots,
	AutonomyRecordSize:       autonomyRecordSize,
	AutonomyRecordHeadSize:   autonomyRecordHeadSize,
	AutonomyRecordBodyOffset: autonomyRecordBodyOffset,
	AutonomyRecordBodySize:   autonomyRecordBodySize,
	AutonomyRecordsPerSample: autonomyRecordsPerSample,

	MovementHooks: [4]nativeCallHook{movementHooks[0], movementHooks[1], movementHooks[2], movementHooks[3]},
	DrawHook:      drawHook,
}

var pairedDisplayProfile = &nativeProfile{
	Name:             "peer-display-af40319b",
	ClientSHA256:     formalClientSHA256,
	PydSHA256:        pairedPydSHA256,
	PydPreferredBase: pydPreferredBase,
	PydSizeOfImage:   pairedPydSizeOfImage,
	PydTimestamp:     pairedPydTimestamp,
	PydEntryRVA:      pairedPydEntryRVA,
	PydHeadersSize:   pairedPydHeadersSize,

	HostFlagRVA:          hostFlagRVA,
	PracticeFlagRVA:      practiceFlagRVA,
	GamePointerRVA:       gamePointerRVA,
	GameLocalActorOffset: 0x4b34,
	GameArbitratorOffset: 0x4b40,
	GameHostIDOffset:     0x4b3c,
	ActorHostIDOffset:    0x328,

	InstalledRVA:  pairedInstalledRVA,
	StateRVA:      pairedStateRVA,
	StateReadSize: stateReadSize,

	TrajectoryRVA:  pairedTrajectoryRVA,
	TrajectorySize: trajectorySize,

	AutonomyRVA:  pairedAutonomyRVA,
	AutonomySize: autonomySize,

	AutonomyRecordSlots:      autonomyRecordSlots,
	AutonomyRecordSize:       autonomyRecordSize,
	AutonomyRecordHeadSize:   autonomyRecordHeadSize,
	AutonomyRecordBodyOffset: autonomyRecordBodyOffset,
	AutonomyRecordBodySize:   autonomyRecordBodySize,
	AutonomyRecordsPerSample: autonomyRecordsPerSample,

	// Client call sites are unchanged (same Client.exe hash); only the pyd
	// entry points move. llvm-nm 0x1001dc90/dcb0/dcc0/dcd0.
	MovementHooks: [4]nativeCallHook{
		{Name: "receiveTurn", ClientRVA: 0x001d0a54, Opcode: 0xE8, PydTargetRVA: 0x0001dc90, OriginalRVA: 0x001d0b55},
		{Name: "tick", ClientRVA: 0x001abfb7, Opcode: 0xE8, PydTargetRVA: 0x0001dcb0, OriginalRVA: 0x001d09d6},
		{Name: "plainAdvance", ClientRVA: 0x001d0a5b, Opcode: 0xE8, PydTargetRVA: 0x0001dcc0, OriginalRVA: 0x001d13c2},
		{Name: "alignment", ClientRVA: 0x001d09ed, Opcode: 0xE8, PydTargetRVA: 0x0001dcd0, OriginalRVA: 0x001d0f2b},
	},
	// llvm-nm @_ZL13drawCharacterPvS_@8 at 0x1000ec20.
	DrawHook: nativeCallHook{Name: "drawCharacter", ClientRVA: 0x000063a2, Opcode: 0xE9, PydTargetRVA: 0x0000ec20, OriginalRVA: 0x00025220},
}

var nativeProfiles = []*nativeProfile{formalD42Profile, pairedDisplayProfile}

func nativeProfileFor(clientHash, pydHash string) *nativeProfile {
	for _, profile := range nativeProfiles {
		if strings.EqualFold(profile.ClientSHA256, clientHash) && strings.EqualFold(profile.PydSHA256, pydHash) {
			return profile
		}
	}
	return nil
}

func (p *nativeProfile) autonomyRecordsRVA() uint32 {
	return p.AutonomyRVA + uint32(p.AutonomySize)
}

// headerMatches checks the disk PE header against this profile's exact pins.
// Runtime header comparison separately normalizes only ImageBase for ASLR.
func (p *nativeProfile) headerMatches(header []byte) bool {
	if p == nil || len(header) != int(p.PydHeadersSize) {
		return false
	}
	timestamp, sizeOfImage, entry, headers, imageBase, machine, magic, err := parsePEHeader(header)
	return err == nil && machine == 0x14c && magic == 0x10b && imageBase == p.PydPreferredBase &&
		sizeOfImage == p.PydSizeOfImage && timestamp == p.PydTimestamp && entry == p.PydEntryRVA &&
		headers == p.PydHeadersSize
}

// nativeRoleEvidence is scalar-only. It never carries a game/actor pointer and
// never exposes an account identity; HostID is the in-scene short actor ID.
type nativeRoleEvidence struct {
	Known             bool
	HasLocal          bool
	HasArbitrator     bool
	LocalIsArbitrator bool
	HostID            uint16
	HostIDMatches     bool
}

// readNativeRole is the only place that interprets game+4b34/4b40/4b3c and
// actor+328. Empty fields or any change between the repeated reads are
// reported as unknown (Known=false), never guessed as a role. read is expected
// to enforce the exact address/size whitelist for the selected profile.
func readNativeRole(read func(address uintptr, size int) ([]byte, error), p *nativeProfile, clientBase uintptr, gamePointer uint32) (nativeRoleEvidence, error) {
	var ev nativeRoleEvidence
	game := uintptr(gamePointer)
	if p == nil || gamePointer == 0 || game < 0x10000 || game >= 0x80000000 || game&3 != 0 {
		return ev, nil
	}
	readU32 := func(address uintptr) (uint32, error) {
		data, err := read(address, 4)
		if err != nil || len(data) != 4 {
			return 0, errRoleUnstable
		}
		return binary.LittleEndian.Uint32(data), nil
	}
	readU16 := func(address uintptr) (uint16, error) {
		data, err := read(address, 2)
		if err != nil || len(data) != 2 {
			return 0, errRoleUnstable
		}
		return binary.LittleEndian.Uint16(data), nil
	}
	currentGame := func() (uint32, error) {
		return readU32(clientBase + uintptr(p.GamePointerRVA))
	}
	fields := func() (local, arbitrator uint32, hostID uint16, err error) {
		if local, err = readU32(game + uintptr(p.GameLocalActorOffset)); err != nil {
			return
		}
		if arbitrator, err = readU32(game + uintptr(p.GameArbitratorOffset)); err != nil {
			return
		}
		hostID, err = readU16(game + uintptr(p.GameHostIDOffset))
		return
	}

	local1, arbitrator1, hostID1, err := fields()
	if err != nil {
		return ev, err
	}
	if got, err := currentGame(); err != nil || got != gamePointer {
		return ev, nil
	}
	local2, arbitrator2, hostID2, err := fields()
	if err != nil {
		return ev, err
	}
	if got, err := currentGame(); err != nil || got != gamePointer {
		return ev, nil
	}
	if local1 != local2 || arbitrator1 != arbitrator2 || hostID1 != hostID2 {
		return ev, nil
	}

	ev.HasLocal = local1 != 0
	ev.HasArbitrator = arbitrator1 != 0
	ev.HostID = hostID1
	if !ev.HasLocal || !ev.HasArbitrator {
		return ev, nil
	}
	if local1 != arbitrator1 {
		ev.Known = true
		return ev, nil
	}

	ev.LocalIsArbitrator = true
	localHostID, err := readU16(uintptr(local1) + uintptr(p.ActorHostIDOffset))
	if err != nil {
		return ev, err
	}
	local3, arbitrator3, hostID3, err := fields()
	if err != nil {
		return ev, err
	}
	if got, err := currentGame(); err != nil || got != gamePointer {
		return ev, nil
	}
	if local3 != local1 || arbitrator3 != arbitrator1 || hostID3 != hostID1 {
		return ev, nil
	}
	ev.HostIDMatches = localHostID == hostID1
	ev.Known = ev.HostIDMatches
	return ev, nil
}

type nativeModule struct {
	Base uintptr
	Size uint32
	Path string
}

type nativeModules struct {
	Client nativeModule
	Pyd    nativeModule
}

// nativeMemory is a read-only view of one process. Implementations must reject
// every read that is not in the fixed whitelist below.
type nativeMemory interface {
	Modules() (nativeModules, error)
	ReadPyd(rva uint32, size int) ([]byte, error)
	ReadClient(rva uint32, size int) ([]byte, error)
	// ReadAutonomyRecord reads one ring slot as a 16-byte head, the 64-byte
	// body (tick..modeChanges), and the head again. It never reads the four
	// pointers at offsets 16..31 or the full 96-byte record.
	ReadAutonomyRecord(slot uint32) (autonomyRecordSlices, error)
	// ReadRole reads only game+4b34/4b40/4b3c and actor+328 with repeated
	// guards. It returns scalar role evidence, never pointers.
	ReadRole(gamePointer uint32) (nativeRoleEvidence, error)
	Close() error
}

type nativePins struct {
	Profile      *nativeProfile // immutable; bound to the exact hashes and header below.
	ClientSHA256 string
	PydSHA256    string
	PydHeader    []byte // exactly profile.PydHeadersSize bytes from the disk file.
	Err          string
}

type nativeGeneration struct {
	Generation        uint32
	Have              bool
	LastProfile       string
	LastPydBase       uintptr
	LastInstalled     bool
	LastMovement      int
	LastDraw          int
	LastHost          bool
	LastPractice      bool
	LastScene         uint32
	LastGame          uint32
	LastRouteRevision uint32
	LastCounters      NativeCounters
	LastTrajectory    TrajectoryDiagnostics
	LastAutonomy      AutonomyDiagnostics
	WindowStart       time.Time
	WindowCounters    NativeCounters
	WindowTrajectory  TrajectoryDiagnostics
	WindowAutonomy    AutonomyDiagnostics
	RecordGeneration  uint32
	RecordPublished   uint32
	RecordFloor       uint32
	RecordStartTick   uint32
	Growth            string
	CounterGrowthSeen bool
}

func evalNative(mem nativeMemory, pins nativePins, cfg *Config, gen *nativeGeneration, now time.Time) AuxObservation {
	p := pins.Profile
	if pins.Err != "" || p == nil {
		return AuxObservation{State: AuxUnknownVersion, Detail: "版本/hash/模块头未知，未读内存（不判失效）"}
	}
	modules, err := mem.Modules()
	if err != nil {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（模块快照 unknown），不判失效"}
	}
	expectedPyd := filepath.Join(cfg.RootFinal, "runtime", "client-patched", "qqtfeatures.pyd")
	if !samePath(modules.Client.Path, cfg.ClientPath) || !samePath(modules.Pyd.Path, expectedPyd) {
		return AuxObservation{State: AuxUnknownVersion, Detail: "模块路径与确切安装不一致，未读计数器（不判失效）"}
	}
	if modules.Client.Base != clientRequiredBase {
		return AuxObservation{State: AuxUnknownVersion, Detail: "Client 基址不是 0x400000，未读计数器（不判失效）"}
	}
	if !clientReaderLayoutFits(p, modules.Client.Size) || modules.Pyd.Base == 0 || modules.Pyd.Size != p.PydSizeOfImage || !pydLayoutFits(p, modules.Pyd.Size) {
		return AuxObservation{State: AuxUnknownVersion, Detail: "模块尺寸/base 与选中 pin 不一致，未读计数器（不判失效）"}
	}

	runtimeHeader, err := mem.ReadPyd(0, int(p.PydHeadersSize))
	if err != nil || len(runtimeHeader) != int(p.PydHeadersSize) || len(pins.PydHeader) != int(p.PydHeadersSize) {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（模块头 unknown），不判失效"}
	}
	normalized := append([]byte(nil), runtimeHeader...)
	// Root-verified ABI: the only runtime header difference is the PE32
	// OptionalHeader.ImageBase field, which the loader relocates under ASLR.
	copy(normalized[pydImageBaseOff:pydImageBaseOff+4], pins.PydHeader[pydImageBaseOff:pydImageBaseOff+4])
	if !bytes.Equal(normalized, pins.PydHeader) {
		return AuxObservation{State: AuxUnknownVersion, Detail: "运行模块头与磁盘 pin 不一致（仅允许 ImageBase 因 ASLR 不同），未读计数器（不判失效）"}
	}

	installedBytes, err := mem.ReadPyd(p.InstalledRVA, 1)
	if err != nil || len(installedBytes) != 1 {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（installed unknown），不判失效"}
	}
	installed := installedBytes[0] != 0
	movementOK := 0
	for _, hook := range p.MovementHooks {
		ok, err := checkHook(mem, hook, modules)
		if err != nil {
			return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（移动钩子 unknown），不判失效"}
		}
		if ok {
			movementOK++
		}
	}
	drawOK, err := checkHook(mem, p.DrawHook, modules)
	if err != nil {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（绘制钩子 unknown），不判失效"}
	}
	drawCount := 0
	if drawOK {
		drawCount = 1
	}
	hookComplete := installed && movementOK == len(p.MovementHooks) && drawCount == 1

	hostBytes, err := mem.ReadClient(p.HostFlagRVA, 1)
	if err != nil || len(hostBytes) != 1 {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（host 标志 unknown），不判失效"}
	}
	practiceBytes, err := mem.ReadClient(p.PracticeFlagRVA, 1)
	if err != nil || len(practiceBytes) != 1 {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（practice 标志 unknown），不判失效"}
	}
	gameBytes, err := mem.ReadClient(p.GamePointerRVA, 4)
	if err != nil || len(gameBytes) != 4 {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（game 指针 unknown），不判失效"}
	}
	host := hostBytes[0] != 0
	practice := practiceBytes[0] != 0
	gamePointer := binary.LittleEndian.Uint32(gameBytes)
	// 0x806a89 is only a raw mode bit; a networked host can have it 0. The
	// authoritative role comes from game+4b34 == game+4b40 with the hostID
	// guard. Empty or unstable role fields stay unknown and are never guessed.
	role := nativeRoleEvidence{}
	var roleErr error
	if gamePointer != 0 {
		role, roleErr = mem.ReadRole(gamePointer)
	}
	hostRole := role.Known && role.LocalIsArbitrator

	first, err := mem.ReadPyd(p.StateRVA, p.StateReadSize)
	if err != nil || len(first) != p.StateReadSize {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（第一份前缀 unknown），不判失效"}
	}
	second, err := mem.ReadPyd(p.StateRVA, p.StateReadSize)
	if err != nil || len(second) != p.StateReadSize {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（第二份前缀 unknown），不判失效"}
	}
	c1, scene1, tick1, err := parseNativeState(first)
	if err != nil {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数前缀无法解析（unknown），不判失效"}
	}
	c2, scene2, _, err := parseNativeState(second)
	if err != nil {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数前缀无法解析（unknown），不判失效"}
	}
	_ = tick1
	trajBytes1, err := mem.ReadPyd(p.TrajectoryRVA, p.TrajectorySize)
	if err != nil || len(trajBytes1) != p.TrajectorySize {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（统一轨迹诊断第一份 unknown），不判失效"}
	}
	trajBytes2, err := mem.ReadPyd(p.TrajectoryRVA, p.TrajectorySize)
	if err != nil || len(trajBytes2) != p.TrajectorySize {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（统一轨迹诊断第二份 unknown），不判失效"}
	}
	traj1, err := parseTrajectory(p, trajBytes1)
	if err != nil {
		return AuxObservation{State: AuxReadUnknown, Detail: "统一轨迹诊断无法解析（unknown），不判失效"}
	}
	traj2, err := parseTrajectory(p, trajBytes2)
	if err != nil {
		return AuxObservation{State: AuxReadUnknown, Detail: "统一轨迹诊断无法解析（unknown），不判失效"}
	}
	autBytes1, err := mem.ReadPyd(p.AutonomyRVA, p.AutonomySize)
	if err != nil || len(autBytes1) != p.AutonomySize {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（autonomy 诊断第一份 unknown），不判失效"}
	}
	autBytes2, err := mem.ReadPyd(p.AutonomyRVA, p.AutonomySize)
	if err != nil || len(autBytes2) != p.AutonomySize {
		return AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（autonomy 诊断第二份 unknown），不判失效"}
	}
	aut1, err := parseAutonomy(p, autBytes1)
	if err != nil {
		return AuxObservation{State: AuxReadUnknown, Detail: "autonomy 诊断无法解析（unknown），不判失效"}
	}
	aut2, err := parseAutonomy(p, autBytes2)
	if err != nil {
		return AuxObservation{State: AuxReadUnknown, Detail: "autonomy 诊断无法解析（unknown），不判失效"}
	}
	stable := !counterRegressed(c1, c2) && scene1 == scene2 && c2.RouteRevision >= c1.RouteRevision && !trajectoryRegressed(traj1, traj2) && !autonomyRegressed(aut1, aut2)
	sceneBound := gamePointer != 0 && scene2 == gamePointer

	if !gen.Have {
		gen.Generation = 1
		gen.Have = true
		gen.WindowStart = now
		gen.WindowCounters = c2
		gen.WindowTrajectory = traj2
		gen.WindowAutonomy = aut2
		gen.RecordGeneration = 1
		gen.RecordStartTick = c2.SceneTick
		gen.RecordPublished = 0
		gen.RecordFloor = aut2.Published
		gen.Growth = "new_generation"
	} else {
		changed := gen.LastProfile != p.Name || gen.LastPydBase != modules.Pyd.Base || gen.LastInstalled != installed ||
			gen.LastMovement != movementOK || gen.LastDraw != drawCount ||
			gen.LastHost != host || gen.LastPractice != practice ||
			gen.LastScene != scene2 || gen.LastGame != gamePointer || c2.RouteRevision < gen.LastRouteRevision ||
			counterRegressed(gen.LastCounters, c2) || trajectoryRegressed(gen.LastTrajectory, traj2) || autonomyRegressed(gen.LastAutonomy, aut2) || !stable
		if changed {
			gen.Generation++
			gen.WindowStart = now
			gen.WindowCounters = c2
			gen.WindowTrajectory = traj2
			gen.WindowAutonomy = aut2
			gen.RecordGeneration++
			gen.RecordStartTick = c2.SceneTick
			gen.RecordPublished = 0
			gen.RecordFloor = aut2.Published
			gen.Growth = "new_generation"
			gen.CounterGrowthSeen = false
		}
	}
	if gen.WindowStart.IsZero() {
		gen.WindowStart = now
		gen.WindowCounters = c2
		gen.WindowTrajectory = traj2
		gen.WindowAutonomy = aut2
	}
	windowSeconds := int(now.Sub(gen.WindowStart) / time.Second)
	acceptedDelta := deltaCounter(gen.WindowCounters.Accepted, c2.Accepted)
	predictedDelta := deltaCounter(gen.WindowCounters.Predicted, c2.Predicted)
	drawsDelta := deltaCounter(gen.WindowCounters.Draws, c2.Draws)
	trajTicksDelta := deltaCounter(gen.WindowTrajectory.Ticks, traj2.Ticks)
	trajDrawsDelta := deltaCounter(gen.WindowTrajectory.Draws, traj2.Draws)
	autTicksDelta := deltaCounter(gen.WindowAutonomy.Ticks, aut2.Ticks)
	autDrawsDelta := deltaCounter(gen.WindowAutonomy.Draws, aut2.Draws)
	if now.Sub(gen.WindowStart) >= 5*time.Second {
		hasGrowth := acceptedDelta > 0 || trajTicksDelta > 0 || trajDrawsDelta > 0 || autTicksDelta > 0 || autDrawsDelta > 0
		gen.CounterGrowthSeen = hasGrowth
		if hasGrowth {
			gen.Growth = "counter_growth"
		} else {
			gen.Growth = "no_growth_window"
		}
		gen.WindowStart = now
		gen.WindowCounters = c2
		gen.WindowTrajectory = traj2
		gen.WindowAutonomy = aut2
		windowSeconds = 5
	}
	gen.LastPydBase = modules.Pyd.Base
	gen.LastProfile = p.Name
	gen.LastInstalled = installed
	gen.LastMovement = movementOK
	gen.LastDraw = drawCount
	gen.LastHost = host
	gen.LastPractice = practice
	gen.LastScene = scene2
	gen.LastGame = gamePointer
	gen.LastRouteRevision = c2.RouteRevision
	gen.LastCounters = c2
	gen.LastTrajectory = traj2
	gen.LastAutonomy = aut2

	records := AutonomyRecordSample{Status: "not_current_scene", Generation: gen.RecordGeneration, CurrentSceneTick: c2.SceneTick}
	if hookComplete && !hostRole && !practice && gamePointer != 0 && sceneBound {
		records = sampleAutonomyRecords(mem, p, gen, aut2, c2)
	}
	native := &NativeSample{
		Installed: installed, MovementHooks: movementOK, DrawHooks: drawCount, HookComplete: hookComplete,
		HostMode: hostRole, PracticeMode: practice, GamePresent: gamePointer != 0, SceneBound: sceneBound,
		Counters: c2, Trajectory: traj2, Autonomy: aut2, Records: records, Generation: gen.Generation, Growth: gen.Growth,
		WindowSeconds: windowSeconds, AcceptedDelta: acceptedDelta, PredictedDelta: predictedDelta, DrawsDelta: drawsDelta,
		TrajectoryTicksDelta: trajTicksDelta, TrajectoryDrawsDelta: trajDrawsDelta, LegacyDrawsDelta: drawsDelta,
		AutonomyTicksDelta: autTicksDelta, AutonomyDrawsDelta: autDrawsDelta,
		TwoReadsStable: stable, CounterGrowthSeen: gen.CounterGrowthSeen,
	}
	obs := AuxObservation{Native: native, ObservedUTC: now.UTC().Format(time.RFC3339Nano)}
	counters := counterLine(c2)
	switch {
	case practice:
		obs.State = AuxNonValidSample
		obs.Detail = "练习模式：当前非有效辅机样本（不判失效）。" + counters
	case gamePointer == 0:
		obs.State = AuxNonValidSample
		obs.Detail = "没有 game：当前非有效辅机样本（不判失效）。" + counters
	case roleErr != nil:
		obs.State = AuxReadUnknown
		obs.Detail = "主辅角色读取失败（unknown，未输出地址），不判失效。" + counters
	case !role.Known:
		obs.State = AuxReadUnknown
		obs.Detail = fmt.Sprintf("主辅角色未知（game 角色字段为空或读取期间变化；全局模式位 %t 不能单独判定），不判失效。%s", host, counters)
	case hostRole:
		obs.State = AuxHostMode
		obs.Detail = fmt.Sprintf("联网房主：game 本地 actor 与仲裁者相等，hostID %d 二次校验通过（全局模式位 %t 仅原始位）。当前非有效辅机样本（不判失效）。%s", role.HostID, host, counters)
	case !hookComplete:
		obs.State = AuxHookIncomplete
		obs.Detail = fmt.Sprintf("辅机钩子未安装/已变化（移动钩子 %d/%d，绘制钩子 %d/1，installed=%t）；仅报告挂钩事实，不判失效。%s", movementOK, len(p.MovementHooks), drawCount, installed, counters)
	case !sceneBound:
		obs.State = AuxNonValidSample
		obs.Detail = "scene 未绑定当前 game：当前非有效辅机样本（不判失效）。" + counters
	case gen.CounterGrowthSeen:
		obs.State = AuxCountersMoving
		switch {
		case autTicksDelta > 0 && autDrawsDelta > 0:
			obs.Detail = fmt.Sprintf("推进/绘制计数增长，接收单独观察：accepted +%d / autonomyTicks +%d / autonomyDraws +%d；trajectory +%d/+%d，legacy State.draws +%d 仅原始诊断。%s 计数增长不能替代画面手感验收。", acceptedDelta, autTicksDelta, autDrawsDelta, trajTicksDelta, trajDrawsDelta, drawsDelta, counters)
		case autTicksDelta > 0:
			obs.Detail = fmt.Sprintf("autonomy推进在更新，绘制应用尚无有效证据：accepted +%d / autonomyTicks +%d / autonomyDraws +0；trajectory +%d/+%d，legacy State.draws +%d。%s 不判失效。", acceptedDelta, autTicksDelta, trajTicksDelta, trajDrawsDelta, drawsDelta, counters)
		default:
			obs.Detail = fmt.Sprintf("最近完整窗口有计数增长；本次增量：accepted +%d / autonomyTicks +%d / autonomyDraws +%d；trajectory +%d/+%d，legacy State.draws +%d。%s 各环节独立观察，不判失效。", acceptedDelta, autTicksDelta, autDrawsDelta, trajTicksDelta, trajDrawsDelta, drawsDelta, counters)
		}
	default:
		obs.State = AuxCountersNoMove
		if gen.Growth == "new_generation" {
			obs.Detail = fmt.Sprintf("新观测代，窗口未满 5 秒；尚无增长结论，不能据此判失效。%s %s", counters, trajectoryLine(traj2))
		} else {
			obs.Detail = fmt.Sprintf("计数已取得，窗口内未见增长（NPC 静止/离图也会无增长，不能据此判失效）。%s %s", counters, trajectoryLine(traj2))
		}
	}
	if records.Status == "sampled" || records.Unknown > 0 || records.Filtered > 0 {
		obs.Detail += " " + autonomyRecordLine(records)
	}
	obs.SamplePID = 0
	return obs
}

func parseTrajectory(p *nativeProfile, data []byte) (TrajectoryDiagnostics, error) {
	if p == nil || len(data) != p.TrajectorySize {
		return TrajectoryDiagnostics{}, fmt.Errorf("trajectory header is %d bytes", len(data))
	}
	u := func(off int) uint32 { return binary.LittleEndian.Uint32(data[off : off+4]) }
	return TrajectoryDiagnostics{Published: u(0), Ticks: u(4), Draws: u(8), Cuts: u(12), UnknownCommits: u(16), CornerCuts: u(20), Extrapolations: u(24), Limited: u(28)}, nil
}

func trajectoryRegressed(a, b TrajectoryDiagnostics) bool {
	return b.Published < a.Published || b.Ticks < a.Ticks || b.Draws < a.Draws || b.Cuts < a.Cuts ||
		b.UnknownCommits < a.UnknownCommits || b.CornerCuts < a.CornerCuts || b.Extrapolations < a.Extrapolations || b.Limited < a.Limited
}

func trajectoryLine(t TrajectoryDiagnostics) string {
	return fmt.Sprintf("轨迹：published %d / ticks %d / draws %d / cuts %d / unknownCommits %d / cornerCuts %d / extrapolations %d / limited %d。", t.Published, t.Ticks, t.Draws, t.Cuts, t.UnknownCommits, t.CornerCuts, t.Extrapolations, t.Limited)
}

func parseAutonomy(p *nativeProfile, data []byte) (AutonomyDiagnostics, error) {
	if p == nil || len(data) != p.AutonomySize {
		return AutonomyDiagnostics{}, fmt.Errorf("autonomy header is %d bytes", len(data))
	}
	u := func(off int) uint32 { return binary.LittleEndian.Uint32(data[off : off+4]) }
	return AutonomyDiagnostics{Published: u(0), Ticks: u(4), Draws: u(8), Entered: u(12), Released: u(16), Blocked: u(20), Unsupported: u(24), Resets: u(28)}, nil
}

func autonomyRegressed(a, b AutonomyDiagnostics) bool {
	return b.Published < a.Published || b.Ticks < a.Ticks || b.Draws < a.Draws || b.Entered < a.Entered ||
		b.Released < a.Released || b.Blocked < a.Blocked || b.Unsupported < a.Unsupported || b.Resets < a.Resets
}

func autonomyLine(a AutonomyDiagnostics) string {
	return fmt.Sprintf("autonomy：published %d / ticks %d / draws %d / entered %d / released %d / blocked %d / unsupported %d / resets %d。", a.Published, a.Ticks, a.Draws, a.Entered, a.Released, a.Blocked, a.Unsupported, a.Resets)
}

func checkHook(mem nativeMemory, hook nativeCallHook, modules nativeModules) (bool, error) {
	code, err := mem.ReadClient(hook.ClientRVA, 5)
	if err != nil || len(code) != 5 {
		return false, err
	}
	if code[0] != hook.Opcode {
		return false, nil
	}
	rel := int32(binary.LittleEndian.Uint32(code[1:]))
	target := uint64(modules.Client.Base) + uint64(hook.ClientRVA) + 5 + uint64(int64(rel))
	expected := uint64(modules.Pyd.Base) + uint64(hook.PydTargetRVA)
	return target == expected, nil
}

func parseNativeState(prefix []byte) (NativeCounters, uint32, uint32, error) {
	if len(prefix) < stateReadSize {
		return NativeCounters{}, 0, 0, fmt.Errorf("state prefix is %d bytes", len(prefix))
	}
	u := func(off int) uint32 { return binary.LittleEndian.Uint32(prefix[off : off+4]) }
	c := NativeCounters{
		Accepted: u(0), Bypassed: u(4), Draws: u(8), Predicted: u(12), Corrected: u(16), PathFailures: u(20),
		RouteRevision: u(24),
	}
	scene := u(28)
	tick := u(32)
	c.SceneTick = tick
	return c, scene, tick, nil
}

func counterRegressed(a, b NativeCounters) bool {
	return b.Accepted < a.Accepted || b.Bypassed < a.Bypassed || b.Draws < a.Draws ||
		b.Predicted < a.Predicted || b.Corrected < a.Corrected || b.PathFailures < a.PathFailures ||
		b.RouteRevision < a.RouteRevision
}

func deltaCounter(before, now uint32) uint32 {
	if now < before {
		return 0
	}
	return now - before
}

func counterLine(c NativeCounters) string {
	return fmt.Sprintf("accepted %d / bypassed %d / draws %d / predicted %d / corrected %d / pathFailures %d；routeRevision %d，sceneTick %d。", c.Accepted, c.Bypassed, c.Draws, c.Predicted, c.Corrected, c.PathFailures, c.RouteRevision, c.SceneTick)
}

// clientReaderLayoutFits bounds every client read by the active profile and
// the live module size; no implicit global RVA is used.
func clientReaderLayoutFits(p *nativeProfile, size uint32) bool {
	if p == nil {
		return false
	}
	fits := func(rva, n uint32) bool { return uint64(rva)+uint64(n) <= uint64(size) }
	if !fits(p.HostFlagRVA, 1) || !fits(p.PracticeFlagRVA, 1) || !fits(p.GamePointerRVA, 4) || !fits(p.DrawHook.ClientRVA, 5) {
		return false
	}
	for _, hook := range p.MovementHooks {
		if !fits(hook.ClientRVA, 5) {
			return false
		}
	}
	return true
}

// pydLayoutFits bounds the counters, headers, installed byte and the whole
// 512x96 record ring inside the live pyd image before any read is attempted.
func pydLayoutFits(p *nativeProfile, size uint32) bool {
	if p == nil {
		return false
	}
	fits := func(rva uint32, n uint64) bool { return uint64(rva)+n <= uint64(size) }
	return fits(p.InstalledRVA, 1) && fits(p.StateRVA, uint64(p.StateReadSize)) &&
		fits(p.TrajectoryRVA, uint64(p.TrajectorySize)) && fits(p.AutonomyRVA, uint64(p.AutonomySize)) &&
		fits(p.autonomyRecordsRVA(), uint64(p.AutonomyRecordSlots)*uint64(p.AutonomyRecordSize))
}

func allowedPydRead(p *nativeProfile, rva uint32, size int) bool {
	if p == nil || size <= 0 {
		return false
	}
	switch {
	case rva == 0 && size == int(p.PydHeadersSize):
		return true
	case rva == p.InstalledRVA && size == 1:
		return true
	case rva == p.StateRVA && size == p.StateReadSize:
		return true
	case rva == p.TrajectoryRVA && size == p.TrajectorySize:
		return true
	case rva == p.AutonomyRVA && size == p.AutonomySize:
		return true
	default:
		return false
	}
}

func allowedClientRead(p *nativeProfile, rva uint32, size int) bool {
	if p == nil {
		return false
	}
	if rva == p.HostFlagRVA && size == 1 {
		return true
	}
	if rva == p.PracticeFlagRVA && size == 1 {
		return true
	}
	if rva == p.GamePointerRVA && size == 4 {
		return true
	}
	for _, hook := range p.MovementHooks {
		if rva == hook.ClientRVA && size == 5 {
			return true
		}
	}
	return rva == p.DrawHook.ClientRVA && size == 5
}

func parsePEHeader(data []byte) (timestamp, sizeOfImage, entry, headers, imageBase uint32, machine uint16, magic uint16, err error) {
	if len(data) < 0x40 {
		err = fmt.Errorf("PE header too short")
		return
	}
	pe := int(binary.LittleEndian.Uint32(data[0x3c:]))
	if pe < 0 || pe+24 > len(data) || string(data[pe:pe+4]) != "PE\x00\x00" {
		err = fmt.Errorf("invalid PE signature")
		return
	}
	machine = binary.LittleEndian.Uint16(data[pe+4:])
	timestamp = binary.LittleEndian.Uint32(data[pe+8:])
	opt := pe + 24
	if opt+64 > len(data) {
		err = fmt.Errorf("PE optional header truncated")
		return
	}
	magic = binary.LittleEndian.Uint16(data[opt:])
	entry = binary.LittleEndian.Uint32(data[opt+16:])
	imageBase = binary.LittleEndian.Uint32(data[opt+28:])
	sizeOfImage = binary.LittleEndian.Uint32(data[opt+56:])
	headers = binary.LittleEndian.Uint32(data[opt+60:])
	return
}

func trimModulePath(path string) string {
	return strings.TrimSpace(stripLongPathPrefix(path))
}
