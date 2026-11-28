//go:build windows

package disconnectdiag

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

// buildPairedFixture wires a fake process to the peer-display profile only.
// Client call sites stay at the frozen Client.exe RVAs; only the pyd targets
// and data RVAs come from pairedDisplayProfile.
func buildPairedFixture(t *testing.T) (*fakeNativeMemory, nativePins, *Config) {
	t.Helper()
	clientPath := `C:\install\runtime\client-patched\Client.exe`
	pydPath := `C:\install\runtime\client-patched\qqtfeatures.pyd`
	cfg := &Config{RootFinal: `C:\install`, ClientPath: clientPath}
	modules := nativeModules{
		Client: nativeModule{Base: clientRequiredBase, Size: 0xd64000, Path: clientPath},
		Pyd:    nativeModule{Base: 0x30000000, Size: pairedDisplayProfile.PydSizeOfImage, Path: pydPath},
	}
	client := make(map[uint32][]byte)
	for _, hook := range pairedDisplayProfile.MovementHooks {
		client[hook.ClientRVA] = testCall(hook.ClientRVA, hook.Opcode, uint64(modules.Pyd.Base)+uint64(hook.PydTargetRVA))
	}
	client[pairedDisplayProfile.DrawHook.ClientRVA] = testCall(pairedDisplayProfile.DrawHook.ClientRVA, pairedDisplayProfile.DrawHook.Opcode, uint64(modules.Pyd.Base)+uint64(pairedDisplayProfile.DrawHook.PydTargetRVA))
	client[pairedDisplayProfile.HostFlagRVA] = []byte{0}
	client[pairedDisplayProfile.PracticeFlagRVA] = []byte{0}
	game := uint32(0x55667788)
	gameBytes := make([]byte, 4)
	binary.LittleEndian.PutUint32(gameBytes, game)
	client[pairedDisplayProfile.GamePointerRVA] = gameBytes

	c := NativeCounters{Accepted: 512, Bypassed: 7, Draws: 3, Predicted: 9001, Corrected: 2, PathFailures: 1, RouteRevision: 44, SceneTick: 777}
	state := testState(c, game, c.SceneTick)
	mem := &fakeNativeMemory{
		profile: pairedDisplayProfile,
		modules: modules, header: testPEHeaderFor(pairedDisplayProfile, 0x34567000), installed: 1,
		states:       [][]byte{state, state},
		trajectories: [][]byte{testTrajectory(5, 6, 7), testTrajectory(5, 6, 7)},
		autonomies:   [][]byte{testAutonomy(8, 9, 10, 1, 1, 0, 0, 0), testAutonomy(8, 9, 10, 1, 1, 0, 0, 0)},
		client:       client,
		role:         nativeRoleEvidence{Known: true, HasLocal: true, HasArbitrator: true},
	}
	pins := nativePins{Profile: pairedDisplayProfile, PydHeader: testPEHeaderFor(pairedDisplayProfile, pydPreferredBase)}
	return mem, pins, cfg
}

func TestNativeProfileSelectionIsHashBound(t *testing.T) {
	if got := nativeProfileFor(formalClientSHA256, formalPydSHA256); got != formalD42Profile {
		t.Fatalf("D42 hashes selected %v", got)
	}
	if got := nativeProfileFor(strings.ToUpper(formalClientSHA256), pairedPydSHA256); got != pairedDisplayProfile {
		t.Fatalf("paired hashes selected %v", got)
	}
	if got := nativeProfileFor(formalClientSHA256, "0000000000000000000000000000000000000000000000000000000000000000"); got != nil {
		t.Fatalf("unknown pyd hash selected a profile: %v", got)
	}
	if got := nativeProfileFor("0000000000000000000000000000000000000000000000000000000000000000", pairedPydSHA256); got != nil {
		t.Fatalf("unknown client hash selected a profile: %v", got)
	}
	if pairedDisplayProfile.PydSHA256 != pairedPydSHA256 || formalD42Profile.PydSHA256 != formalPydSHA256 {
		t.Fatal("profile hashes do not match their pins")
	}
	if pairedDisplayProfile.ClientSHA256 != formalClientSHA256 {
		t.Fatal("paired candidate must still bind the frozen Client.exe hash")
	}
}

func TestNativeProfileDoesNotReuseD42RVAs(t *testing.T) {
	if pairedDisplayProfile.PydSizeOfImage == formalD42Profile.PydSizeOfImage ||
		pairedDisplayProfile.PydTimestamp == formalD42Profile.PydTimestamp ||
		pairedDisplayProfile.InstalledRVA == formalD42Profile.InstalledRVA ||
		pairedDisplayProfile.StateRVA == formalD42Profile.StateRVA ||
		pairedDisplayProfile.TrajectoryRVA == formalD42Profile.TrajectoryRVA ||
		pairedDisplayProfile.AutonomyRVA == formalD42Profile.AutonomyRVA ||
		pairedDisplayProfile.DrawHook.PydTargetRVA == formalD42Profile.DrawHook.PydTargetRVA {
		t.Fatal("paired profile reuses a D42 header/RVA")
	}
	for i := range pairedDisplayProfile.MovementHooks {
		if pairedDisplayProfile.MovementHooks[i].PydTargetRVA == formalD42Profile.MovementHooks[i].PydTargetRVA {
			t.Fatalf("movement hook %d reuses the D42 target", i)
		}
		if pairedDisplayProfile.MovementHooks[i].ClientRVA != formalD42Profile.MovementHooks[i].ClientRVA {
			t.Fatalf("movement hook %d changed the frozen client call site", i)
		}
	}
	want := [4]uint32{0x1dc90, 0x1dcb0, 0x1dcc0, 0x1dcd0}
	for i, target := range want {
		if pairedDisplayProfile.MovementHooks[i].PydTargetRVA != target {
			t.Fatalf("movement target %d = %#x, want %#x", i, pairedDisplayProfile.MovementHooks[i].PydTargetRVA, target)
		}
	}
	if pairedDisplayProfile.DrawHook.PydTargetRVA != 0xec20 || pairedDisplayProfile.DrawHook.Opcode != 0xE9 {
		t.Fatalf("draw hook = %+v", pairedDisplayProfile.DrawHook)
	}
	if pairedDisplayProfile.InstalledRVA != 0x19e329 || pairedDisplayProfile.StateRVA != 0x19e330 ||
		pairedDisplayProfile.TrajectoryRVA != 0x1ba37c || pairedDisplayProfile.AutonomyRVA != 0x1ae35c {
		t.Fatal("paired data RVAs do not match the audited PE/symbol evidence")
	}
	if pairedDisplayProfile.autonomyRecordsRVA() != 0x1ae35c+32 {
		t.Fatalf("records RVA = %#x", pairedDisplayProfile.autonomyRecordsRVA())
	}
	if pairedDisplayProfile.AutonomyRecordSlots != 512 || pairedDisplayProfile.AutonomyRecordSize != 96 ||
		pairedDisplayProfile.AutonomyRecordHeadSize != 16 || pairedDisplayProfile.AutonomyRecordBodyOffset != 32 ||
		pairedDisplayProfile.AutonomyRecordBodySize != 64 {
		t.Fatal("autonomy record ABI changed")
	}
}

func TestNativePairedProfileReadsOwnRVAsAndCounters(t *testing.T) {
	mem, pins, cfg := buildPairedFixture(t)
	obs := evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxCountersNoMove {
		t.Fatalf("state = %s, detail=%s", obs.State, obs.Detail)
	}
	if obs.Native == nil || obs.Native.MovementHooks != 4 || obs.Native.DrawHooks != 1 || !obs.Native.HookComplete {
		t.Fatalf("hooks = %+v", obs.Native)
	}
	if obs.Native.Counters.Accepted != 512 || obs.Native.Counters.Predicted != 9001 || obs.Native.Counters.Draws != 3 ||
		obs.Native.Counters.RouteRevision != 44 || obs.Native.Counters.SceneTick != 777 {
		t.Fatalf("counters = %+v", obs.Native.Counters)
	}
	if obs.Native.Trajectory.Draws != 7 || obs.Native.Autonomy.Draws != 10 {
		t.Fatalf("diagnostics = %+v / %+v", obs.Native.Trajectory, obs.Native.Autonomy)
	}
	seen := make(map[uint32]bool)
	for _, rva := range mem.pydRVAs {
		seen[rva] = true
	}
	for _, want := range []uint32{0, pairedInstalledRVA, pairedStateRVA, pairedTrajectoryRVA, pairedAutonomyRVA} {
		if !seen[want] {
			t.Fatalf("missing paired pyd read %#x in %v", want, mem.pydRVAs)
		}
	}
	for _, old := range []uint32{installedRVA, stateRVA, trajectoryRVA, autonomyRVA} {
		if seen[old] {
			t.Fatalf("paired process read D42 RVA %#x", old)
		}
	}
	if allowedPydRead(pairedDisplayProfile, stateRVA, stateReadSize) {
		t.Fatal("paired profile whitelist accepted the D42 state RVA")
	}
	if allowedPydRead(formalD42Profile, pairedStateRVA, stateReadSize) {
		t.Fatal("D42 profile whitelist accepted the paired state RVA")
	}
	if allowedPydRead(pairedDisplayProfile, pairedInstalledRVA, 1) != true || allowedPydRead(pairedDisplayProfile, pairedInstalledRVA+1, 1) != false {
		t.Fatal("paired installed whitelist mismatch")
	}
	if allowedPydRead(pairedDisplayProfile, pairedAutonomyRVA+32, 96) {
		t.Fatal("paired generic ReadPyd accepted a full record")
	}
}

func TestNativeProfileHeaderPinsRejectWrongBuild(t *testing.T) {
	pairedHeader := testPEHeaderFor(pairedDisplayProfile, pydPreferredBase)
	if !pairedDisplayProfile.headerMatches(pairedHeader) {
		t.Fatal("paired header rejected")
	}
	if pairedDisplayProfile.headerMatches(testPEHeaderFor(formalD42Profile, pydPreferredBase)) {
		t.Fatal("D42 header accepted by paired profile")
	}
	if pairedDisplayProfile.headerMatches(pairedHeader[:512]) {
		t.Fatal("truncated header accepted")
	}
	// The disk pin is the preferred base; only the runtime copy may differ.
	if pairedDisplayProfile.headerMatches(testPEHeaderFor(pairedDisplayProfile, 0x34567000)) {
		t.Fatal("relocated disk header accepted")
	}
	badTimestamp := append([]byte(nil), pairedHeader...)
	binary.LittleEndian.PutUint32(badTimestamp[0x78+8:], pairedPydTimestamp+1)
	if pairedDisplayProfile.headerMatches(badTimestamp) {
		t.Fatal("wrong timestamp accepted")
	}
	badSize := append([]byte(nil), pairedHeader...)
	binary.LittleEndian.PutUint32(badSize[0x78+24+56:], pairedPydSizeOfImage+0x1000)
	if pairedDisplayProfile.headerMatches(badSize) {
		t.Fatal("wrong SizeOfImage accepted")
	}

	mem, pins, cfg := buildPairedFixture(t)
	mem.header = testPEHeaderFor(formalD42Profile, 0x34567000)
	obs := evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxUnknownVersion {
		t.Fatalf("wrong runtime header state = %s", obs.State)
	}
	if mem.reads != 1 || len(mem.pydRVAs) != 1 || mem.pydRVAs[0] != 0 {
		t.Fatalf("wrong header still read counters: reads=%d rvas=%v", mem.reads, mem.pydRVAs)
	}

	// Unknown hashes never yield a profile, so evalNative reads nothing.
	unknown := nativePins{Err: "qqtfeatures.pyd hash mismatch"}
	mem2, _, cfg2 := buildPairedFixture(t)
	obs = evalNative(mem2, unknown, cfg2, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxUnknownVersion || mem2.reads != 0 {
		t.Fatalf("unknown hash state=%s reads=%d", obs.State, mem2.reads)
	}
}

func TestNativeProfileChangeStartsNewGeneration(t *testing.T) {
	mem, pins, cfg := buildPairedFixture(t)
	gen := &nativeGeneration{}
	now := time.Unix(1000, 0)
	_ = evalNative(mem, pins, cfg, gen, now)
	before := gen.Generation
	_ = evalNative(mem, pins, cfg, gen, now.Add(time.Second))
	if gen.Generation != before {
		t.Fatalf("stable same-profile sample changed generation: %d -> %d", before, gen.Generation)
	}
	gen.LastProfile = formalD42Profile.Name
	_ = evalNative(mem, pins, cfg, gen, now.Add(2*time.Second))
	if gen.Generation != before+1 {
		t.Fatalf("profile change did not start a new generation: %d -> %d", before, gen.Generation)
	}
}

func TestNativeRoleEvidenceHostGuestUnknown(t *testing.T) {
	// Paired candidate, networked host with the raw 0x806a89 bit left at 0.
	mem, pins, cfg := buildPairedFixture(t)
	mem.role = nativeRoleEvidence{Known: true, HasLocal: true, HasArbitrator: true, LocalIsArbitrator: true, HostID: 1, HostIDMatches: true}
	obs := evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxHostMode || obs.Native == nil || !obs.Native.HostMode {
		t.Fatalf("networked host = %s, native=%+v", obs.State, obs.Native)
	}
	if !strings.Contains(obs.Detail, "联网房主") || !strings.Contains(obs.Detail, "不判失效") || strings.Contains(obs.Detail, "已失效") {
		t.Fatalf("host detail = %s", obs.Detail)
	}

	// Paired candidate guest: counters must still be read.
	mem, pins, cfg = buildPairedFixture(t)
	mem.role = nativeRoleEvidence{Known: true, HasLocal: true, HasArbitrator: true, HostID: 2}
	obs = evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxCountersNoMove || obs.Native == nil || obs.Native.HostMode {
		t.Fatalf("guest = %s, native=%+v", obs.State, obs.Native)
	}
	if obs.Native.Counters.Accepted != 512 {
		t.Fatalf("guest counters = %+v", obs.Native.Counters)
	}

	// The raw 0x806a89 bit alone must not turn a guest into a host.
	mem.client[hostFlagRVA] = []byte{1}
	obs = evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxCountersNoMove || obs.Native.HostMode {
		t.Fatalf("raw mode bit alone changed the role: %s, native=%+v", obs.State, obs.Native)
	}

	// Empty/unknown role fields stay unknown, never host and never failed.
	mem, pins, cfg = buildPairedFixture(t)
	mem.role = nativeRoleEvidence{}
	obs = evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxReadUnknown || !strings.Contains(obs.Detail, "主辅角色未知") || strings.Contains(obs.Detail, "已失效") {
		t.Fatalf("unknown role = %s, detail=%s", obs.State, obs.Detail)
	}
	mem.failRole = true
	obs = evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxReadUnknown || !strings.Contains(obs.Detail, "主辅角色读取失败") {
		t.Fatalf("role read failure = %s, detail=%s", obs.State, obs.Detail)
	}

	// The original D42 profile uses the same authoritative role rule.
	d42, d42Pins, d42Cfg, _ := testNativeFixture(t)
	d42.role = nativeRoleEvidence{Known: true, HasLocal: true, HasArbitrator: true, LocalIsArbitrator: true, HostID: 1, HostIDMatches: true}
	obs = evalNative(d42, d42Pins, d42Cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxHostMode || !obs.Native.HostMode {
		t.Fatalf("D42 host = %s, native=%+v", obs.State, obs.Native)
	}
}

type roleReadCall struct {
	address uintptr
	size    int
}

func roleMemory(local, arbitrator uint32, hostID, localHostID uint16) map[uintptr][]byte {
	base := uintptr(clientRequiredBase)
	game := uintptr(0x20000000)
	put32 := func(value uint32) []byte {
		data := make([]byte, 4)
		binary.LittleEndian.PutUint32(data, value)
		return data
	}
	put16 := func(value uint16) []byte {
		data := make([]byte, 2)
		binary.LittleEndian.PutUint16(data, value)
		return data
	}
	return map[uintptr][]byte{
		base + uintptr(pairedDisplayProfile.GamePointerRVA):              put32(uint32(game)),
		game + uintptr(pairedDisplayProfile.GameLocalActorOffset):        put32(local),
		game + uintptr(pairedDisplayProfile.GameArbitratorOffset):        put32(arbitrator),
		game + uintptr(pairedDisplayProfile.GameHostIDOffset):            put16(hostID),
		uintptr(local) + uintptr(pairedDisplayProfile.ActorHostIDOffset): put16(localHostID),
	}
}

func roleReadFunc(mem map[uintptr][]byte, calls *[]roleReadCall, mutate func(n int)) func(uintptr, int) ([]byte, error) {
	return func(address uintptr, size int) ([]byte, error) {
		*calls = append(*calls, roleReadCall{address: address, size: size})
		if mutate != nil {
			mutate(len(*calls))
		}
		data, ok := mem[address]
		if !ok || len(data) < size {
			return nil, errUnlistedRead
		}
		return append([]byte(nil), data[:size]...), nil
	}
}

func TestNativeRoleGuardRejectsUnstableOrEmptyFields(t *testing.T) {
	const game = uint32(0x20000000)
	const local = uint32(0x21111000)
	cases := map[string]struct {
		mutate  func(map[uintptr][]byte)
		want    nativeRoleEvidence
		wantErr bool
	}{
		"host_stable": {
			mutate: nil,
			want:   nativeRoleEvidence{Known: true, HasLocal: true, HasArbitrator: true, LocalIsArbitrator: true, HostID: 1, HostIDMatches: true},
		},
		"guest_stable": {
			mutate: func(m map[uintptr][]byte) {
				m[uintptr(game)+uintptr(pairedDisplayProfile.GameArbitratorOffset)] = []byte{0x00, 0x20, 0x11, 0x21}
			},
			want: nativeRoleEvidence{Known: true, HasLocal: true, HasArbitrator: true, HostID: 1},
		},
		"empty_local": {
			mutate: func(m map[uintptr][]byte) {
				m[uintptr(game)+uintptr(pairedDisplayProfile.GameLocalActorOffset)] = []byte{0, 0, 0, 0}
			},
			want: nativeRoleEvidence{HasArbitrator: true, HostID: 1},
		},
		"empty_arbitrator": {
			mutate: func(m map[uintptr][]byte) {
				m[uintptr(game)+uintptr(pairedDisplayProfile.GameArbitratorOffset)] = []byte{0, 0, 0, 0}
			},
			want: nativeRoleEvidence{HasLocal: true, HostID: 1},
		},
		"host_id_mismatch": {
			mutate: func(m map[uintptr][]byte) {
				m[uintptr(local)+uintptr(pairedDisplayProfile.ActorHostIDOffset)] = []byte{9, 0}
			},
			want: nativeRoleEvidence{HasLocal: true, HasArbitrator: true, LocalIsArbitrator: true, HostID: 1},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			mem := roleMemory(local, local, 1, 1)
			if tc.mutate != nil {
				tc.mutate(mem)
			}
			var calls []roleReadCall
			got, err := readNativeRole(roleReadFunc(mem, &calls, nil), pairedDisplayProfile, clientRequiredBase, game)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if got != tc.want {
				t.Fatalf("evidence = %+v, want %+v", got, tc.want)
			}
			for _, call := range calls {
				if call.size != 2 && call.size != 4 {
					t.Fatalf("role read size %d at %#x", call.size, call.address)
				}
			}
		})
	}
}

func TestNativeRoleGuardRejectsChangeDuringReads(t *testing.T) {
	const game = uint32(0x20000000)
	const local = uint32(0x21111000)
	for name, mutate := range map[string]func(map[uintptr][]byte, int){
		"local_changed": func(m map[uintptr][]byte, n int) {
			if n == 5 {
				m[uintptr(game)+uintptr(pairedDisplayProfile.GameLocalActorOffset)] = []byte{0x04, 0x10, 0x11, 0x21}
			}
		},
		"game_changed": func(m map[uintptr][]byte, n int) {
			if n == 2 {
				m[uintptr(clientRequiredBase)+uintptr(pairedDisplayProfile.GamePointerRVA)] = []byte{0x00, 0x00, 0x00, 0x30}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			mem := roleMemory(local, local, 1, 1)
			var calls []roleReadCall
			got, err := readNativeRole(roleReadFunc(mem, &calls, func(n int) { mutate(mem, n) }), pairedDisplayProfile, clientRequiredBase, game)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if got.Known || got.LocalIsArbitrator {
				t.Fatalf("unstable role accepted: %+v", got)
			}
		})
	}
}

func TestNativeRoleReadsAreBoundedScalars(t *testing.T) {
	const game = uint32(0x20000000)
	const local = uint32(0x21111000)
	mem := roleMemory(local, local, 1, 1)
	var calls []roleReadCall
	if got, err := readNativeRole(roleReadFunc(mem, &calls, nil), pairedDisplayProfile, clientRequiredBase, game); err != nil || !got.Known {
		t.Fatalf("stable host = %+v, err=%v", got, err)
	}
	allowed := map[uintptr]bool{
		uintptr(clientRequiredBase) + uintptr(pairedDisplayProfile.GamePointerRVA): true,
		uintptr(game) + uintptr(pairedDisplayProfile.GameLocalActorOffset):         true,
		uintptr(game) + uintptr(pairedDisplayProfile.GameArbitratorOffset):         true,
		uintptr(game) + uintptr(pairedDisplayProfile.GameHostIDOffset):             true,
		uintptr(local) + uintptr(pairedDisplayProfile.ActorHostIDOffset):           true,
	}
	total := 0
	for _, call := range calls {
		if !allowed[call.address] {
			t.Fatalf("unreviewed role read at %#x", call.address)
		}
		if call.size != 2 && call.size != 4 {
			t.Fatalf("role read is not a small scalar: %+v", call)
		}
		total += call.size
	}
	if total > 64 {
		t.Fatalf("role evidence read %d bytes, expected a handful of scalars", total)
	}
}
