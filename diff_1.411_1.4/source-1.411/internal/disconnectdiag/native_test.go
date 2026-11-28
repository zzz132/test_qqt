//go:build windows

package disconnectdiag

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeNativeMemory struct {
	profile      *nativeProfile
	modules      nativeModules
	header       []byte
	installed    byte
	states       [][]byte
	stateIndex   int
	trajectories [][]byte
	trajIndex    int
	autonomies   [][]byte
	autIndex     int
	client       map[uint32][]byte
	failHeader   bool
	failState    bool
	failModules  bool
	failClient   bool
	reads        int
	pydRVAs      []uint32
	clientAbs    []uint32
	role         nativeRoleEvidence
	failRole     bool
	roleReads    int
	records      map[uint32]autonomyRecordSlices
	failRecords  bool
	recordReads  int
}

func (f *fakeNativeMemory) Modules() (nativeModules, error) {
	if f.failModules {
		return nativeModules{}, errors.New("module snapshot unavailable")
	}
	return f.modules, nil
}

func (f *fakeNativeMemory) profileOrDefault() *nativeProfile {
	if f.profile != nil {
		return f.profile
	}
	return formalD42Profile
}

func (f *fakeNativeMemory) ReadPyd(rva uint32, size int) ([]byte, error) {
	f.reads++
	f.pydRVAs = append(f.pydRVAs, rva)
	p := f.profileOrDefault()
	if f.failHeader && rva == 0 {
		return nil, errors.New("header read failed")
	}
	switch {
	case rva == 0 && size == int(p.PydHeadersSize):
		return append([]byte(nil), f.header...), nil
	case rva == p.InstalledRVA && size == 1:
		return []byte{f.installed}, nil
	case rva == p.AutonomyRVA && size == p.AutonomySize:
		if len(f.autonomies) == 0 {
			return make([]byte, size), nil
		}
		index := f.autIndex
		if index >= len(f.autonomies) {
			index = len(f.autonomies) - 1
		}
		out := append([]byte(nil), f.autonomies[index]...)
		f.autIndex++
		if len(out) < size {
			out = append(out, make([]byte, size-len(out))...)
		}
		return out[:size], nil
	case rva == p.TrajectoryRVA && size == p.TrajectorySize:
		if len(f.trajectories) == 0 {
			return make([]byte, size), nil
		}
		index := f.trajIndex
		if index >= len(f.trajectories) {
			index = len(f.trajectories) - 1
		}
		out := append([]byte(nil), f.trajectories[index]...)
		f.trajIndex++
		if len(out) < size {
			out = append(out, make([]byte, size-len(out))...)
		}
		return out[:size], nil
	case rva == p.StateRVA && (size == p.StateReadSize || size == p.StateReadSize+4):
		if f.failState {
			return nil, errors.New("state read failed")
		}
		if len(f.states) == 0 {
			return make([]byte, size), nil
		}
		index := f.stateIndex
		if index >= len(f.states) {
			index = len(f.states) - 1
		}
		out := append([]byte(nil), f.states[index]...)
		f.stateIndex++
		if len(out) < size {
			out = append(out, make([]byte, size-len(out))...)
		}
		return out[:size], nil
	default:
		return nil, errUnlistedRead
	}
}

func (f *fakeNativeMemory) ReadClient(rva uint32, size int) ([]byte, error) {
	f.reads++
	f.clientAbs = append(f.clientAbs, uint32(f.modules.Client.Base)+rva)
	if f.failClient {
		return nil, errors.New("client read failed")
	}
	if data, ok := f.client[rva]; ok && len(data) >= size {
		return append([]byte(nil), data[:size]...), nil
	}
	return make([]byte, size), nil
}

func (f *fakeNativeMemory) ReadAutonomyRecord(slot uint32) (autonomyRecordSlices, error) {
	f.recordReads++
	if f.failRecords {
		return autonomyRecordSlices{}, errors.New("record read failed")
	}
	if record, ok := f.records[slot]; ok {
		return record, nil
	}
	return autonomyRecordSlices{}, errors.New("record slot not present")
}

func (f *fakeNativeMemory) ReadRole(gamePointer uint32) (nativeRoleEvidence, error) {
	f.roleReads++
	if f.failRole {
		return nativeRoleEvidence{}, errors.New("role read failed")
	}
	return f.role, nil
}

func (f *fakeNativeMemory) Close() error { return nil }
func testPEHeader(imageBase uint32) []byte {
	return testPEHeaderFor(formalD42Profile, imageBase)
}

func testPEHeaderFor(p *nativeProfile, imageBase uint32) []byte {
	data := make([]byte, p.PydHeadersSize)
	pe := 0x78
	binary.LittleEndian.PutUint32(data[0x3c:], uint32(pe))
	copy(data[pe:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(data[pe+4:], 0x14c)
	binary.LittleEndian.PutUint32(data[pe+8:], p.PydTimestamp)
	opt := pe + 24
	binary.LittleEndian.PutUint16(data[opt:], 0x10b)
	binary.LittleEndian.PutUint32(data[opt+16:], p.PydEntryRVA)
	binary.LittleEndian.PutUint32(data[opt+28:], imageBase)
	binary.LittleEndian.PutUint32(data[opt+56:], p.PydSizeOfImage)
	binary.LittleEndian.PutUint32(data[opt+60:], p.PydHeadersSize)
	return data
}

func testState(c NativeCounters, scene, tick uint32) []byte {
	data := make([]byte, stateReadSize)
	binary.LittleEndian.PutUint32(data[0:], c.Accepted)
	binary.LittleEndian.PutUint32(data[4:], c.Bypassed)
	binary.LittleEndian.PutUint32(data[8:], c.Draws)
	binary.LittleEndian.PutUint32(data[12:], c.Predicted)
	binary.LittleEndian.PutUint32(data[16:], c.Corrected)
	binary.LittleEndian.PutUint32(data[20:], c.PathFailures)
	binary.LittleEndian.PutUint32(data[24:], c.RouteRevision)
	binary.LittleEndian.PutUint32(data[28:], scene)
	binary.LittleEndian.PutUint32(data[32:], tick)
	return data
}

func testTrajectory(published, ticks, draws uint32) []byte {
	data := make([]byte, trajectorySize)
	for i, value := range []uint32{published, ticks, draws, 0, 0, 0, 0, 0} {
		binary.LittleEndian.PutUint32(data[i*4:], value)
	}
	return data
}

func testAutonomy(published, ticks, draws, entered, released, blocked, unsupported, resets uint32) []byte {
	data := make([]byte, autonomySize)
	for i, value := range []uint32{published, ticks, draws, entered, released, blocked, unsupported, resets} {
		binary.LittleEndian.PutUint32(data[i*4:], value)
	}
	return data
}

func testCall(fromRVA uint32, opcode byte, targetVA uint64) []byte {
	base := uint64(clientRequiredBase)
	rel := int32(int64(targetVA) - int64(base+uint64(fromRVA)+5))
	data := make([]byte, 5)
	data[0] = opcode
	binary.LittleEndian.PutUint32(data[1:], uint32(rel))
	return data
}

func testNativeFixture(t *testing.T) (*fakeNativeMemory, nativePins, *Config, nativeModules) {
	t.Helper()
	clientPath := `C:\install\runtime\client-patched\Client.exe`
	pydPath := `C:\install\runtime\client-patched\qqtfeatures.pyd`
	cfg := &Config{RootFinal: `C:\install`, ClientPath: clientPath}
	modules := nativeModules{
		Client: nativeModule{Base: clientRequiredBase, Size: 0xd64000, Path: clientPath},
		Pyd:    nativeModule{Base: 0x20000000, Size: pydSizeOfImage, Path: pydPath},
	}
	client := make(map[uint32][]byte)
	for _, hook := range movementHooks {
		client[hook.ClientRVA] = testCall(hook.ClientRVA, hook.Opcode, uint64(modules.Pyd.Base)+uint64(hook.PydTargetRVA))
	}
	client[drawHook.ClientRVA] = testCall(drawHook.ClientRVA, drawHook.Opcode, uint64(modules.Pyd.Base)+uint64(drawHook.PydTargetRVA))
	client[hostFlagRVA] = []byte{0}
	client[practiceFlagRVA] = []byte{0}
	game := uint32(0x11223344)
	gameBytes := make([]byte, 4)
	binary.LittleEndian.PutUint32(gameBytes, game)
	client[gamePointerRVA] = gameBytes
	c := NativeCounters{Accepted: 222, Bypassed: 676, Draws: 0, Predicted: 93287, Corrected: 0, PathFailures: 0, RouteRevision: 367, SceneTick: 215206}
	state := testState(c, game, c.SceneTick)
	mem := &fakeNativeMemory{
		profile: formalD42Profile,
		modules: modules, header: testPEHeader(0x23456000), installed: 1,
		states: [][]byte{state, state}, trajectories: [][]byte{testTrajectory(0, 0, 0), testTrajectory(0, 0, 0)},
		autonomies: [][]byte{testAutonomy(528572, 142611, 385961, 29087, 29021, 23628, 0, 102), testAutonomy(528572, 142611, 385961, 29087, 29021, 23628, 0, 102)}, client: client,
		role: nativeRoleEvidence{Known: true, HasLocal: true, HasArbitrator: true},
	}
	pins := nativePins{Profile: formalD42Profile, PydHeader: testPEHeader(pydPreferredBase)}
	return mem, pins, cfg, modules
}

func TestNativeValidSampleSeparatesCountersAndHooks(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	gen := &nativeGeneration{}
	now := time.Unix(1000, 0)
	obs := evalNative(mem, pins, cfg, gen, now)
	if obs.State != AuxCountersNoMove {
		t.Fatalf("state = %s, detail=%s", obs.State, obs.Detail)
	}
	if obs.Native == nil || obs.Native.MovementHooks != 4 || obs.Native.DrawHooks != 1 || !obs.Native.HookComplete {
		t.Fatalf("hooks = %+v", obs.Native)
	}
	if obs.Native.Counters.Accepted != 222 || obs.Native.Counters.Predicted != 93287 || obs.Native.Counters.Draws != 0 || obs.Native.Counters.RouteRevision != 367 || obs.Native.Counters.SceneTick != 215206 {
		t.Fatalf("counters = %+v", obs.Native.Counters)
	}
	if !obs.Native.SceneBound || !obs.Native.TwoReadsStable {
		t.Fatalf("scene/stable = %+v", obs.Native)
	}
	if strings.Contains(obs.Detail, "已失效") || strings.Contains(obs.Detail, "优化正常") {
		t.Fatalf("detail overclaims: %s", obs.Detail)
	}
	// A later window with accepted/predicted growth must be reported as
	// updating while draws stays at zero and is not judged by itself.
	c := NativeCounters{Accepted: 230, Bypassed: 676, Draws: 0, Predicted: 93295, Corrected: 0, PathFailures: 0, RouteRevision: 368, SceneTick: 215300}
	mem.states = [][]byte{testState(c, 0x11223344, c.SceneTick), testState(c, 0x11223344, c.SceneTick)}
	mem.stateIndex = 0
	mem.trajectories = [][]byte{testTrajectory(0, 0, 0), testTrajectory(0, 0, 0)}
	mem.trajIndex = 0
	mem.autonomies = [][]byte{testAutonomy(528580, 142621, 385966, 29087, 29021, 23628, 0, 102), testAutonomy(528580, 142621, 385966, 29087, 29021, 23628, 0, 102)}
	mem.autIndex = 0
	obs = evalNative(mem, pins, cfg, gen, now.Add(6*time.Second))
	if obs.State != AuxCountersMoving {
		t.Fatalf("growth state = %s, detail=%s", obs.State, obs.Detail)
	}
	if obs.Native.AcceptedDelta != 8 || obs.Native.AutonomyTicksDelta != 10 || obs.Native.AutonomyDrawsDelta != 5 || obs.Native.TrajectoryDrawsDelta != 0 || obs.Native.LegacyDrawsDelta != 0 {
		t.Fatalf("deltas = %+v", obs.Native)
	}
	if !strings.Contains(obs.Detail, "autonomyTicks") || !strings.Contains(obs.Detail, "autonomyDraws") {
		t.Fatalf("draws wording missing: %s", obs.Detail)
	}
	genBefore := gen.Generation
	// Same counters for the next full window: the current window must drop
	// back to "no growth" rather than staying permanently "updating".
	mem.states = [][]byte{testState(c, 0x11223344, c.SceneTick), testState(c, 0x11223344, c.SceneTick)}
	mem.stateIndex = 0
	mem.trajectories = [][]byte{testTrajectory(0, 0, 0), testTrajectory(0, 0, 0)}
	mem.trajIndex = 0
	mem.autonomies = [][]byte{testAutonomy(528580, 142621, 385966, 29087, 29021, 23628, 0, 102), testAutonomy(528580, 142621, 385966, 29087, 29021, 23628, 0, 102)}
	mem.autIndex = 0
	frozen := evalNative(mem, pins, cfg, gen, now.Add(12*time.Second))
	if frozen.State != AuxCountersNoMove || frozen.Native.CounterGrowthSeen {
		t.Fatalf("frozen window = %s growth=%v", frozen.State, frozen.Native.CounterGrowthSeen)
	}
	if gen.Generation != genBefore {
		t.Fatalf("frozen counters started a new generation: %d -> %d", genBefore, gen.Generation)
	}
}

func TestNativeTrajectoryZeroDoesNotClaimDraw(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	mem.trajectories = [][]byte{testTrajectory(0, 0, 0), testTrajectory(0, 0, 0)}
	mem.trajIndex = 0
	mem.autonomies = [][]byte{testAutonomy(1, 10, 20, 1, 0, 0, 0, 0), testAutonomy(1, 10, 20, 1, 0, 0, 0, 0)}
	mem.autIndex = 0
	gen := &nativeGeneration{}
	now := time.Unix(1000, 0)
	_ = evalNative(mem, pins, cfg, gen, now)
	c := NativeCounters{Accepted: 223, Bypassed: 676, Draws: 0, Predicted: 93799, Corrected: 0, PathFailures: 0, RouteRevision: 367, SceneTick: 215206}
	mem.states = [][]byte{testState(c, 0x11223344, c.SceneTick), testState(c, 0x11223344, c.SceneTick)}
	mem.stateIndex = 0
	mem.trajectories = [][]byte{testTrajectory(0, 0, 0), testTrajectory(0, 0, 0)}
	mem.trajIndex = 0
	mem.autonomies = [][]byte{testAutonomy(1, 11, 21, 1, 0, 0, 0, 0), testAutonomy(1, 11, 21, 1, 0, 0, 0, 0)}
	mem.autIndex = 0
	obs := evalNative(mem, pins, cfg, gen, now.Add(6*time.Second))
	if obs.State != AuxCountersMoving {
		t.Fatalf("state = %s", obs.State)
	}
	if obs.Native.TrajectoryDrawsDelta != 0 || !strings.Contains(obs.Detail, "trajectory +0/+0") {
		t.Fatalf("trajectory zero not retained: %s", obs.Detail)
	}
	if obs.Native.AutonomyDrawsDelta != 1 {
		t.Fatalf("autonomy delta = %+v", obs.Native)
	}
	if strings.Contains(obs.Detail, "已失效") {
		t.Fatalf("detail overclaims: %s", obs.Detail)
	}
}

func TestNativeHookAndASLRValidation(t *testing.T) {
	mem, pins, cfg, modules := testNativeFixture(t)
	mem.client[movementHooks[0].ClientRVA] = testCall(movementHooks[0].ClientRVA, movementHooks[0].Opcode, uint64(modules.Pyd.Base)+0x9999)
	obs := evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxHookIncomplete || obs.Native.MovementHooks != 3 || obs.Native.DrawHooks != 1 {
		t.Fatalf("hook incomplete = %+v", obs)
	}
	if !strings.Contains(obs.Detail, "辅机钩子未安装/已变化") {
		t.Fatalf("detail = %s", obs.Detail)
	}

	// Only ImageBase may differ between the runtime and disk header.
	mem, pins, cfg, _ = testNativeFixture(t)
	bad := append([]byte(nil), mem.header...)
	bad[0x200] ^= 0xff
	mem.header = bad
	obs = evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxUnknownVersion {
		t.Fatalf("header mismatch state = %s", obs.State)
	}
}

func TestNativeUnknownVersionDoesNotRead(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	pins.Err = "hash mismatch"
	obs := evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	if obs.State != AuxUnknownVersion || mem.reads != 0 {
		t.Fatalf("state=%s reads=%d", obs.State, mem.reads)
	}
}

func TestNativeHostPracticeNoGameAndScene(t *testing.T) {
	cases := map[string]struct {
		mutate func(*fakeNativeMemory)
		want   AuxState
	}{
		"networked_host": {
			mutate: func(m *fakeNativeMemory) {
				// 0x806a89 stays 0 like the live host/guest baseline; the
				// authoritative role is local actor == arbitrator.
				m.role = nativeRoleEvidence{Known: true, HasLocal: true, HasArbitrator: true, LocalIsArbitrator: true, HostID: 1, HostIDMatches: true}
			},
			want: AuxHostMode,
		},
		"practice": {mutate: func(m *fakeNativeMemory) { m.client[practiceFlagRVA] = []byte{1} }, want: AuxNonValidSample},
		"nogame":   {mutate: func(m *fakeNativeMemory) { m.client[gamePointerRVA] = []byte{0, 0, 0, 0} }, want: AuxNonValidSample},
		"scene":    {mutate: func(m *fakeNativeMemory) { m.client[gamePointerRVA] = []byte{4, 3, 2, 1} }, want: AuxNonValidSample},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			mem, pins, cfg, _ := testNativeFixture(t)
			tc.mutate(mem)
			obs := evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
			if obs.State != tc.want {
				t.Fatalf("state = %s, want %s, detail=%s", obs.State, tc.want, obs.Detail)
			}
			if !strings.Contains(obs.Detail, "不判失效") {
				t.Fatalf("detail = %s", obs.Detail)
			}
		})
	}
}

func TestNativeCounterRegressionStartsNewGeneration(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	gen := &nativeGeneration{}
	now := time.Unix(1000, 0)
	first := evalNative(mem, pins, cfg, gen, now)
	if first.Native.Generation != 1 {
		t.Fatalf("generation = %d", first.Native.Generation)
	}
	c := NativeCounters{Accepted: 1, Predicted: 2, RouteRevision: 1}
	mem.states = [][]byte{testState(c, 0x11223344, 1), testState(c, 0x11223344, 1)}
	mem.stateIndex = 0
	mem.trajectories = [][]byte{testTrajectory(1, 1, 1), testTrajectory(1, 1, 1)}
	mem.trajIndex = 0
	mem.autonomies = [][]byte{testAutonomy(1, 1, 1, 1, 1, 1, 0, 1), testAutonomy(1, 1, 1, 1, 1, 1, 0, 1)}
	mem.autIndex = 0
	second := evalNative(mem, pins, cfg, gen, now.Add(time.Second))
	if second.Native.Generation != 2 || second.Native.Growth != "new_generation" {
		t.Fatalf("after regression = %+v", second.Native)
	}
	if second.State == AuxReadUnknown || strings.Contains(second.Detail, "优化失效") {
		t.Fatalf("regression should not be unknown/failure: %+v", second)
	}
}

func TestNativeReadFailureAndWhitelist(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	mem.failState = true
	if obs := evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0)); obs.State != AuxReadUnknown {
		t.Fatalf("read failure state = %s", obs.State)
	}
	if allowedPydRead(formalD42Profile, stateRVA, 36) != true || allowedPydRead(formalD42Profile, stateRVA, 40) != false || allowedPydRead(formalD42Profile, stateRVA+1, 36) != false || allowedPydRead(formalD42Profile, 0, 1024) != true || allowedPydRead(formalD42Profile, autonomyRVA, 32) != true || allowedPydRead(formalD42Profile, autonomyRVA+32, 32) != false {
		t.Fatal("pyd whitelist mismatch")
	}
	if allowedClientRead(formalD42Profile, hostFlagRVA, 1) != true || allowedClientRead(formalD42Profile, gamePointerRVA, 1) != false || allowedClientRead(formalD42Profile, drawHook.ClientRVA, 5) != true {
		t.Fatal("client whitelist mismatch")
	}
	if allowedClientRead(formalD42Profile, 0x12345678, 4) {
		t.Fatal("unlisted client read allowed")
	}
}

func TestClientConstantsAreRVAsNotVAs(t *testing.T) {
	want := map[uint32]uint32{
		hostFlagRVA: 0x00806a89, practiceFlagRVA: 0x0085d97c, gamePointerRVA: 0x0080724c,
		0x001d0a54: 0x005d0a54, 0x001abfb7: 0x005abfb7, 0x001d0a5b: 0x005d0a5b,
		0x001d09ed: 0x005d09ed, 0x000063a2: 0x004063a2,
	}
	for rva, absolute := range want {
		if uint32(clientRequiredBase)+rva != absolute {
			t.Fatalf("RVA %#x + base = %#x, want absolute %#x", rva, uint32(clientRequiredBase)+rva, absolute)
		}
	}
}

func TestClientReadsUseFrozenAbsoluteAddresses(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	_ = evalNative(mem, pins, cfg, &nativeGeneration{}, time.Unix(1000, 0))
	want := map[uint32]bool{
		0x00806a89: true, 0x0085d97c: true, 0x0080724c: true,
		0x005d0a54: true, 0x005abfb7: true, 0x005d0a5b: true, 0x005d09ed: true, 0x004063a2: true,
	}
	if len(mem.clientAbs) != len(want) {
		t.Fatalf("client reads = %v", mem.clientAbs)
	}
	for _, absolute := range mem.clientAbs {
		if !want[absolute] {
			t.Fatalf("unexpected client absolute read %#x in %v", absolute, mem.clientAbs)
		}
		delete(want, absolute)
	}
	if len(want) != 0 {
		t.Fatalf("missing absolute reads: %v (got %v)", want, mem.clientAbs)
	}
}

func TestParsePEHeaderPins(t *testing.T) {
	header := testPEHeader(pydPreferredBase)
	timestamp, size, entry, headers, base, machine, magic, err := parsePEHeader(header)
	if err != nil || timestamp != pydTimestamp || size != pydSizeOfImage || entry != pydEntryRVA || headers != pydHeadersSize || base != pydPreferredBase || machine != 0x14c || magic != 0x10b {
		t.Fatalf("header parse: ts=%d size=%x entry=%x headers=%x base=%x machine=%x magic=%x err=%v", timestamp, size, entry, headers, base, machine, magic, err)
	}
}
