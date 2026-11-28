package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type nativeIntegrationClosed struct {
	id     string
	report nativeDataHookReport
	err    error
}

func nativeIntegrationRegistry(t *testing.T, depth, capacity int, gate <-chan struct{}) (*nativeDataHookRegistry, string, chan nativeIntegrationClosed) {
	t.Helper()
	root := t.TempDir()
	closed := make(chan nativeIntegrationClosed, capacity+4)
	r, err := newNativeDataHookRegistry(depth, capacity, func(id string) (*contests.NativeDataRun, error) {
		if gate != nil {
			<-gate
		}
		return contests.NewNativeDataRun(root, id, contests.NativeDataOptions{})
	}, func(id string, report nativeDataHookReport, err error) {
		closed <- nativeIntegrationClosed{id, report, err}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return r, root, closed
}

func nativeIntegrationInit(gameID, wire, mapID uint32, room uint16, players ...contests.NativeDataPlayer) contests.NativeDataStageInit {
	return contests.NativeDataStageInit{Key: contests.NativeDataStageKey{GameID: gameID, StageGameID: wire, MapID: mapID, RoomID: room},
		SourceRevision: strings.Repeat("a", 40), Resources: []contests.NativeDataResource{{Name: "synthetic-test-only", SHA256: strings.Repeat("b", 64)}},
		Roster: players, GameBeginWire: []byte("explicit synthetic registry fixture, not native evidence"), StartedAt: time.Date(2026, 10, 24, 1, 2, 3, 0, time.UTC)}
}

func nativeIntegrationWait(t *testing.T, closed <-chan nativeIntegrationClosed) nativeIntegrationClosed {
	t.Helper()
	select {
	case result := <-closed:
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("bounded asynchronous close did not drain")
	}
	return nativeIntegrationClosed{}
}
func nativeIntegrationRows(t *testing.T, root string, result nativeIntegrationClosed, stage int) []contests.NativeDataRecord {
	t.Helper()
	if stage >= len(result.report.Run.Stages) {
		t.Fatalf("missing stage %d: %+v", stage, result)
	}
	read, err := contests.ReadNativeDataJournal(filepath.Join(root, "native-data", result.id, result.report.Run.Stages[stage].DataFile))
	if err != nil {
		t.Fatal(err)
	}
	return read.Records
}
func nativeIntegrationWireRows(t *testing.T, rows []contests.NativeDataRecord) []contests.NativeDataAcceptedWire {
	t.Helper()
	var out []contests.NativeDataAcceptedWire
	for _, row := range rows {
		if row.Lane == "accepted-wire" {
			var wire contests.NativeDataAcceptedWire
			if err := json.Unmarshal(row.Value, &wire); err != nil {
				t.Fatal(err)
			}
			out = append(out, wire)
		}
	}
	return out
}

func TestNativeServerHookRegistryStagesOwnedBytesAndTail(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	r, root, closed := nativeIntegrationRegistry(t, 32, 2, gate)
	defer release()
	id := strings.Repeat("1", 32)
	init := nativeIntegrationInit(101, 701, 1601, 9, contests.NativeDataPlayer{UIN: 1000001, PlayerID: 17, RoleID: 1, TeamID: 1})
	init.ServerCombat = []game.AdventureCombatSelection{{UIN: 1000001, PlayerID: 17, SelectedHP: 4321}}
	init.InitialExtensions = []contests.NativeDataExtension{{Wire: []byte("owned prepared prefix")}}
	if err := r.BeginPublishedStage(id, init); err != nil {
		t.Fatal(err)
	}
	first := []byte{1, 2, 3}
	wire := contests.NativeDataAcceptedWire{UIN: 1000001, PlayerID: 17, Wire: first, Transport: "udp", HasInputOuterSequence: true, InputOuterSequence: 0, HasForwardedOuterSequence: true, ForwardedOuterSequence: 999}
	for range 2 {
		if err := r.AppendAcceptedWire(9, 701, wire); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.SealStage(101, 9, 701, contests.NativeDataTerminal{Outcome: "stage_advanced"}); err != nil {
		t.Fatal(err)
	}
	next := nativeIntegrationInit(101, 42, 1602, 9, init.Roster...)
	if err := r.BeginPublishedStage(id, next); err != nil {
		t.Fatal(err)
	}
	if err := r.AppendAcceptedWire(9, 42, wire); err != nil {
		t.Fatal(err)
	}
	first[0] = 9
	init.GameBeginWire[0] = 'X'
	init.InitialExtensions[0].Wire[0] = 'X'
	init.ServerCombat[0].SelectedHP = 1
	returned := make(chan struct{})
	go func() { r.CloseGame(101, "match_closed"); close(returned) }()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("close admission waited on slow journal factory")
	}
	r.mu.Lock()
	entry := r.active[101]
	used := len(r.active)
	r.mu.Unlock()
	if entry == nil || used != 1 {
		t.Fatal("draining run budget released before accepted tail")
	}
	release()
	result := nativeIntegrationWait(t, closed)
	if result.report.FirstError != "" || result.report.RejectedHooks != 0 || result.report.CaptureComplete || result.report.Run.NativeDataComplete {
		t.Fatalf("witness misclassified: %+v", result)
	}
	if len(result.report.Run.Stages) != 2 || result.report.Run.Stages[0].Key.Epoch != 1 || result.report.Run.Stages[1].Key.Epoch != 2 || result.report.Run.Stages[1].Key.StageGameID != 42 {
		t.Fatal("logical epoch predicted wire identity", result.report)
	}
	rows := nativeIntegrationRows(t, root, result, 0)
	var frozen contests.NativeDataStageInit
	if err := json.Unmarshal(rows[0].Value, &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen.GameBeginWire[0] == 'X' || frozen.InitialExtensions[0].Wire[0] == 'X' || frozen.ServerCombat[0].SelectedHP != 4321 {
		t.Fatal("caller-owned initialization changed queued evidence")
	}
	wires := nativeIntegrationWireRows(t, rows)
	if len(wires) != 2 || wires[0].Wire[0] != 1 || wires[1].ArrivalOrdinal != 2 || !wires[0].HasInputOuterSequence || wires[0].InputOuterSequence != 0 || wires[0].ForwardedOuterSequence != 999 {
		t.Fatalf("repeat/known-zero/input preservation: %+v", wires)
	}
	wires = nativeIntegrationWireRows(t, nativeIntegrationRows(t, root, result, 1))
	if len(wires) != 1 || wires[0].ArrivalOrdinal != 3 {
		t.Fatal("accepted final stage tail lost")
	}
}

func TestNativeServerHookRegistryRejectsGapRosterAndCapacity(t *testing.T) {
	t.Run("unknown_stage_gap", func(t *testing.T) {
		r, _, closed := nativeIntegrationRegistry(t, 16, 1, nil)
		if err := r.AppendAcceptedWire(9, 22, contests.NativeDataAcceptedWire{UIN: 1, PlayerID: 1, Wire: []byte{1}}); err == nil {
			t.Fatal("unknown stage accepted")
		}
		init := nativeIntegrationInit(101, 22, 1601, 9, contests.NativeDataPlayer{UIN: 1, PlayerID: 1})
		if err := r.BeginPublishedStage(strings.Repeat("2", 32), init); err != nil {
			t.Fatal(err)
		}
		r.CloseGame(101, "closed")
		result := nativeIntegrationWait(t, closed)
		if result.report.FirstError == "" || result.report.RejectedHooks == 0 || result.report.CaptureComplete {
			t.Fatal("stage gap disappeared", result)
		}
	})
	t.Run("wrong_roster_and_wire", func(t *testing.T) {
		r, _, closed := nativeIntegrationRegistry(t, 16, 1, nil)
		init := nativeIntegrationInit(101, 22, 1601, 9, contests.NativeDataPlayer{UIN: 1, PlayerID: 1})
		if err := r.BeginPublishedStage(strings.Repeat("3", 32), init); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []struct {
			wire uint32
			uin  uint32
			pid  uint16
		}{{23, 1, 1}, {22, 2, 1}, {22, 1, 2}} {
			if err := r.AppendAcceptedWire(9, bad.wire, contests.NativeDataAcceptedWire{UIN: bad.uin, PlayerID: bad.pid, Wire: []byte{1}}); err == nil {
				t.Fatal("unbound wire accepted")
			}
		}
		r.CloseGame(101, "closed")
		result := nativeIntegrationWait(t, closed)
		if result.report.RejectedHooks != 3 || result.report.FirstError == "" {
			t.Fatal("registry rejection omitted from final receipt", result)
		}
	})
	t.Run("bounded_active_while_factory_slow", func(t *testing.T) {
		gate := make(chan struct{})
		var once sync.Once
		release := func() { once.Do(func() { close(gate) }) }
		defer release()
		t.Cleanup(release)
		r, _, closed := nativeIntegrationRegistry(t, 4, 1, gate)
		if err := r.BeginPublishedStage(strings.Repeat("4", 32), nativeIntegrationInit(101, 22, 1601, 9)); err != nil {
			t.Fatal(err)
		}
		r.CloseGame(101, "closed")
		if err := r.BeginPublishedStage(strings.Repeat("5", 32), nativeIntegrationInit(102, 23, 1601, 10)); !errors.Is(err, contests.ErrNativeDataCapacity) {
			t.Fatal("active budget bypassed by slow drain", err)
		}
		release()
		nativeIntegrationWait(t, closed)
	})
}

func TestNativeServerHookOldCloseCannotDeleteRoomReplacement(t *testing.T) {
	root := t.TempDir()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	r, err := newNativeDataHookRegistry(16, 2, func(id string) (*contests.NativeDataRun, error) {
		return contests.NewNativeDataRun(root, id, contests.NativeDataOptions{})
	}, func(id string, _ nativeDataHookReport, _ error) {
		if id == strings.Repeat("6", 32) {
			close(entered)
			<-release
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		unblock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	if err = r.BeginPublishedStage(strings.Repeat("6", 32), nativeIntegrationInit(101, 12, 1601, 9)); err != nil {
		t.Fatal(err)
	}
	r.CloseGame(101, "closed")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("old callback absent")
	}
	if err = r.BeginPublishedStage(strings.Repeat("7", 32), nativeIntegrationInit(102, 19, 1601, 9, contests.NativeDataPlayer{UIN: 1, PlayerID: 1})); err != nil {
		t.Fatal(err)
	}
	unblock()
	if err = r.AppendAcceptedWire(9, 19, contests.NativeDataAcceptedWire{UIN: 1, PlayerID: 1, Wire: []byte{1}}); err != nil {
		t.Fatal("old callback revoked new room", err)
	}
	r.mu.Lock()
	old := r.active[101]
	r.mu.Unlock()
	if old != nil {
		select {
		case <-old.closed:
		case <-time.After(5 * time.Second):
			t.Fatal("old close did not finish")
		}
	}
	r.mu.Lock()
	replacement := r.rooms[9]
	r.mu.Unlock()
	if replacement == nil || replacement.key.GameID != 102 {
		t.Fatal("old callback deleted replacement")
	}
}

func TestNativeServerHookActualUDPAndAuthenticatedTCPMirrors(t *testing.T) {
	r := qqt2NewMatrixRoom(t, 2)
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	t.Cleanup(release)
	registry, root, closed := nativeIntegrationRegistry(t, 32, 2, gate)
	r.server.nativeDataHooks = registry
	players := make([]contests.NativeDataPlayer, 0, len(r.players))
	for _, p := range r.players {
		players = append(players, contests.NativeDataPlayer{UIN: p.UIN, PlayerID: p.routingPlayerID(), RoleID: p.Profile.GameInfo.RoleID, TeamID: 1})
	}
	if err := registry.BeginPublishedStage(strings.Repeat("8", 32), nativeIntegrationInit(77, 77, 1601, 7, players...)); err != nil {
		t.Fatal(err)
	}
	original, _, _ := r.packet(t, 0, 1, 77)
	want := append([]byte(nil), original...)
	for range 2 {
		r.relay(t, 0, original)
	} // no virtual targets; record before its early return
	var parsed game.LegacyUDPControlPacket
	var err error
	parsed, err = game.DecodeLegacyUDPControlPacket(original)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := game.DecodeQQTPPPGameplayBatch(parsed.Multicast.Data)
	if err != nil {
		t.Fatal(err)
	}
	fast := encodeAdventurePickupFastTest(t, r.players[0].UIN, r.players[1].routingPlayerID(), batch.Entries[0].Package)
	fastWant := append([]byte(nil), fast...)
	if !r.server.handleRoomFastPacket(r.players[0], "native-hook-authenticated", fast) {
		t.Fatal("authenticated TCP mirror closed")
	}
	badFast := append([]byte(nil), fast...)
	binary.BigEndian.PutUint32(badFast[12:16], r.players[1].UIN)
	if !r.server.handleRoomFastPacket(r.players[0], "native-hook-rejected", badFast) {
		t.Fatal("normal reject should not close valid session")
	}
	unauthorized := parsed
	unauthorized.Header.UIN++
	bad, err := unauthorized.Encode()
	if err != nil {
		t.Fatal(err)
	}
	r.server.handleLegacyUDPControl(r.listener, "native-hook-bad", "bad", r.listener.LocalAddr().String(), r.sockets[0].LocalAddr().(*net.UDPAddr), bad)
	noTargets := parsed
	noTargets.Multicast = &game.LegacyUDPMulticastPayload{Data: parsed.Multicast.Data, Targets: []game.LegacyUDPMulticastTarget{{PlayerID: 60001, UIN: 3000001}}}
	bad, err = noTargets.Encode()
	if err != nil {
		t.Fatal(err)
	}
	r.server.handleLegacyUDPControl(r.listener, "native-hook-empty", "bad", r.listener.LocalAddr().String(), r.sockets[0].LocalAddr().(*net.UDPAddr), bad)
	for i := range original {
		original[i] = 0
	}
	for i := range fast {
		fast[i] = 0
	}
	removed := make(chan error, 1)
	go func() { removed <- r.server.removeAdventureBattleIfCurrent(77, nil) }()
	select {
	case err := <-removed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("actual battle removal waited for slow recorder factory")
	}
	release()
	result := nativeIntegrationWait(t, closed)
	wires := nativeIntegrationWireRows(t, nativeIntegrationRows(t, root, result, 0))
	if len(wires) != 3 {
		t.Fatalf("accepted/rejected real transport count %+v; got %d", result.report, len(wires))
	}
	for i := 0; i < 2; i++ {
		if !bytes.Equal(wires[i].Wire, want) || !wires[i].HasInputOuterSequence || wires[i].InputOuterSequence != parsed.Header.PacketNumber || !wires[i].HasForwardedOuterSequence {
			t.Fatal("original UDP datagram/sequence not retained")
		}
	}
	if !bytes.Equal(wires[2].Wire, fastWant) || wires[2].Transport != "tcp" || wires[2].WireBoundary != "authenticated_tcp_frame" || wires[2].HasInputOuterSequence || wires[2].HasForwardedOuterSequence {
		t.Fatal("TCP full original frame/unknown sequence not preserved")
	}
	if result.report.Run.NativeDataComplete || result.report.CaptureComplete || result.report.FirstError != "" {
		t.Fatal("accepted transport is not native application proof", result.report)
	}
}

func TestNativeServerHookActualPreparedStartAndNaturalStages(t *testing.T) {
	fixture := newMatchStartDeliveryFixtureForMode(t, roomstate.GameTypeAdventure, 1601)
	rootInput := os.Getenv("QQT_NATIVE_HOOK_TEST_CLIENT_ROOT")
	if rootInput == "" {
		t.Fatal("explicit previously verified public static resource view required")
	}
	catalog, err := mapdata.LoadCatalog(rootInput)
	if err != nil {
		t.Fatal(err)
	}
	fixture.server.mapCatalog = catalog
	registry, root, closed := nativeIntegrationRegistry(t, 64, 2, nil)
	fixture.server.nativeDataHooks = registry
	fixture.server.config.NativeDataHooks.SourceRevision = strings.Repeat("a", 40)
	fixture.server.config.NativeDataHooks.Resources = []contests.NativeDataResource{{Name: "synthetic-resource-pin-only", SHA256: strings.Repeat("b", 64)}}
	start := fixture.start(t, fixture.peer)
	stable := fixture.owner.CurrentGameID
	registry.mu.Lock()
	entry := registry.active[stable]
	registry.mu.Unlock()
	if entry == nil {
		t.Fatal("real start never installed optional registry")
	}
	firstWire := entry.key.StageGameID
	for stage := 0; stage < 2; stage++ {
		battle, err := fixture.server.adventureBattle(stable)
		if err != nil {
			t.Fatal(err)
		}
		rule, ok := fixture.server.adventureStageRule(fixture.owner.CurrentMapID)
		if !ok {
			t.Fatal("missing fixture rule")
		}
		for n := uint32(0); n < rule.ExpectedNPCDeaths; n++ {
			if _, err = battle.RecordNPCDeath(1); err != nil {
				t.Fatal(err)
			}
		}
		nextMap, ok := fixture.server.mapCatalog.Next(fixture.owner.CurrentMapID)
		if !ok {
			t.Fatal("fixture has no natural next stage")
		}
		body := binary.BigEndian.AppendUint16(nil, fixture.owner.routingPlayerID())
		body = binary.BigEndian.AppendUint32(body, uint32(1000+stage*1000))
		body = binary.BigEndian.AppendUint32(body, game.NoRemoteContinueFileIDWire)
		body = binary.BigEndian.AppendUint32(body, nextMap.ID)
		payload, err := game.MarshalGameEventPayload(fixture.owner.UIN, 1, game.RequestGameNextMap, body)
		if err != nil {
			t.Fatal(err)
		}
		packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, fixture.owner.RoomID, fixture.owner.UIN, payload)
		fixture.owner.mu.Lock()
		next, err := fixture.server.handleAdventureNextMap(fixture.owner, packet)
		fixture.owner.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if len(next.followUp) == 0 {
			t.Fatal("natural next-map did not build scene")
		}
		registry.mu.Lock()
		actual := entry.key
		registry.mu.Unlock()
		if actual.StageGameID != battle.WireStageGameID() || actual.StageGameID != fixture.owner.CurrentStageGameID || actual.Epoch != uint64(stage+2) || actual.MapID != nextMap.ID {
			t.Fatal("hook used guessed/unpublished stage", actual)
		}
	}
	registry.CloseGame(stable, "closed")
	result := nativeIntegrationWait(t, closed)
	if len(result.report.Run.Stages) != 3 || result.report.FirstError != "" {
		t.Fatal("actual stage lifecycle evidence lost", result.report)
	}
	rows := nativeIntegrationRows(t, root, result, 0)
	var init contests.NativeDataStageInit
	if err := json.Unmarshal(rows[0].Value, &init); err != nil {
		t.Fatal(err)
	}
	parsed, err := game.InspectLocalPacket(start.followUp)
	if err != nil {
		t.Fatal(err)
	}
	begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(parsed.Payload)
	if err != nil {
		t.Fatal(err)
	}
	want, err := begin.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(init.GameBeginWire, want) || init.Key.StageGameID != firstWire || len(init.Roster) != 2 || init.Roster[0].UIN == 0 || len(init.ServerCombat) != 0 || len(init.InitialExtensions) == 0 || init.InitialExtensionsCaptured {
		t.Fatal("actual prepared envelope/roster/server-only combat projection mismatch", init)
	}
	if result.report.Run.NativeDataComplete || result.report.CaptureComplete {
		t.Fatal("prepared prefix incorrectly claimed native applied")
	}
}

func TestNativeServerHookActualRebasedDatagramPreservesInput(t *testing.T) {
	r := qqt2NewMatrixRoom(t, 2)
	registry, root, closed := nativeIntegrationRegistry(t, 16, 1, nil)
	r.server.nativeDataHooks = registry
	host := r.players[0]
	if err := registry.BeginPublishedStage(strings.Repeat("c", 32), nativeIntegrationInit(77, 77, 1601, 7, contests.NativeDataPlayer{UIN: host.UIN, PlayerID: host.routingPlayerID()})); err != nil {
		t.Fatal(err)
	}
	r.server.roomPeerUDPMu.Lock()
	r.server.roomPeerUDPSequences[host.UIN] = firstAckServer(66).roomPeerUDPSequences[1]
	r.server.roomPeerUDPMu.Unlock()
	raw, _, _ := r.packet(t, 0, 1, 77)
	packet, err := game.DecodeLegacyUDPControlPacket(raw)
	if err != nil {
		t.Fatal(err)
	}
	packet.Header.PacketNumber = 0
	original, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !r.server.handleLegacyUDPControl(r.listener, "native-rebase", "native-rebase", r.listener.LocalAddr().String(), r.sockets[0].LocalAddr().(*net.UDPAddr), original) {
		t.Fatal("real datagram unhandled")
	}
	forwarded, err := game.DecodeLegacyUDPControlPacket(recoveryTestRead(t, r.sockets[1]))
	if err != nil {
		t.Fatal(err)
	}
	if forwarded.Header.PacketNumber != 701 || !bytes.Equal(forwarded.Multicast.Data, packet.Multicast.Data) {
		t.Fatal("controlled old-generation rebase did not occur", forwarded.Header)
	}
	registry.CloseGame(77, "closed")
	result := nativeIntegrationWait(t, closed)
	wires := nativeIntegrationWireRows(t, nativeIntegrationRows(t, root, result, 0))
	if len(wires) != 1 || !bytes.Equal(wires[0].Wire, original) || !wires[0].HasInputOuterSequence || wires[0].InputOuterSequence != 0 || !wires[0].HasForwardedOuterSequence || wires[0].ForwardedOuterSequence != 701 {
		t.Fatal("original zero versus rewritten outer sequence was conflated", wires)
	}
}

func TestNativeServerHookActualSelectedHPIsNotLostToWire(t *testing.T) {
	fixture := newMatchStartDeliveryFixtureForMode(t, roomstate.GameTypeAdventure, 1601)
	fixture.server.config.EnableGameplayCompatibilityMode = true
	fixture.server.config.EnableAdventureExperiencePenalties = true
	fixture.server.config.EnableAdventureClearGuard = true
	fixture.server.config.NativeDataHooks.SourceRevision = strings.Repeat("a", 40)
	fixture.server.config.NativeDataHooks.Resources = []contests.NativeDataResource{{Name: "synthetic-resource-pin-only", SHA256: strings.Repeat("b", 64)}}
	registry, root, closed := nativeIntegrationRegistry(t, 16, 1, nil)
	fixture.server.nativeDataHooks = registry
	start := fixture.start(t, fixture.peer)
	battle, err := fixture.server.adventureBattle(fixture.owner.CurrentGameID)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, ok := battle.AdventureGuardSnapshot(time.Now())
	if !ok || len(snapshot.Roster) != 2 {
		t.Fatal("official game builder did not freeze actual combat selection")
	}
	packet, err := game.InspectLocalPacket(start.followUp)
	if err != nil {
		t.Fatal(err)
	}
	begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(begin.ServerAdventureCombat) != 0 {
		t.Fatal("server-only field unexpectedly entered client wire")
	}
	registry.CloseGame(fixture.owner.CurrentGameID, "closed")
	result := nativeIntegrationWait(t, closed)
	rows := nativeIntegrationRows(t, root, result, 0)
	var init contests.NativeDataStageInit
	if err = json.Unmarshal(rows[0].Value, &init); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(init.ServerCombat, snapshot.Roster) {
		t.Fatal("recording lost actual selected server HP", init.ServerCombat, snapshot.Roster)
	}
	for _, row := range init.ServerCombat {
		if row.UIN == 0 || row.SelectedHP == 0 {
			t.Fatal("unbound/fabricated HP selection", row)
		}
	}
}

func TestNativeServerHookColdBudgetDefaultOffAndOwnership(t *testing.T) {
	t.Run("default_off", func(t *testing.T) {
		s := &Server{config: Config{NativeDataHooks: NativeDataHookConfig{Directory: filepath.Join(t.TempDir(), "must-not-create")}}, logWriter: io.Discard}
		s.initNativeDataHooks()
		if s.nativeDataHooks != nil {
			t.Fatal("default is not off")
		}
		if _, err := os.Stat(s.config.NativeDataHooks.Directory); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("default-off performed root I/O", err)
		}
	})
	t.Run("fixed_reservations_and_single_owner", func(t *testing.T) {
		cfg := NativeDataHookConfig{Enabled: true, Directory: filepath.Join(t.TempDir(), "owned"), DiskLimitMB: 512}
		d, err := newNativeHookDiskBudget(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer d.closeOwnedLock()
		if _, err = newNativeHookDiskBudget(cfg); err == nil {
			t.Fatal("second writer may independently exceed total quota")
		}
		for i := 0; i < 3; i++ {
			if err = d.reserve(fmt.Sprintf("%032x", i+1)); err != nil {
				t.Fatal(err)
			}
		}
		if err = d.reserve(strings.Repeat("f", 32)); !errors.Is(err, contests.ErrNativeDataCapacity) {
			t.Fatal("fourth conservative reservation exceeded 512MiB", err)
		}
		if d.used+d.reserved > d.limit || d.reserved != 3*nativeHookRunReservation {
			t.Fatal("fixed reservation accounting drift")
		}
	})
	t.Run("foreign_root_untouched", func(t *testing.T) {
		root := t.TempDir()
		p := filepath.Join(root, "foreign.txt")
		before := []byte("existing unrelated data")
		if err := os.WriteFile(p, before, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := newNativeHookDiskBudget(NativeDataHookConfig{Directory: root}); err == nil {
			t.Fatal("foreign directory accepted")
		}
		after, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("foreign data changed")
		}
	})
	t.Run("replaced_unknown_lock_not_deleted", func(t *testing.T) {
		cfg := NativeDataHookConfig{Directory: filepath.Join(t.TempDir(), "owned")}
		d, err := newNativeHookDiskBudget(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err = d.lockFile.Close(); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(d.root, nativeHookProcessLock)
		if err = os.Rename(p, p+".old-self"); err != nil {
			t.Fatal(err)
		}
		unknown := []byte("unknown replacement lock")
		if err = os.WriteFile(p, unknown, 0600); err != nil {
			t.Fatal(err)
		}
		d.closeOwnedLock()
		after, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(after, unknown) {
			t.Fatal("unknown lock was removed")
		}
	})
	t.Run("low_disk_budget_records_incomplete_not_game_rejection", func(t *testing.T) {
		s := &Server{config: Config{NativeDataHooks: NativeDataHookConfig{Enabled: true, Directory: filepath.Join(t.TempDir(), "owned"), DiskLimitMB: 1}}, logWriter: io.Discard}
		s.initNativeDataHooks()
		if s.nativeDataHooks == nil {
			t.Fatal("missing optional recorder")
		}
		t.Cleanup(s.nativeDataHooks.onShutdown) // disposable failure fixture only
		var result nativeDataHookReport
		original := s.nativeDataHooks.onClosed
		s.nativeDataHooks.onClosed = func(id string, r nativeDataHookReport, err error) { result = r; original(id, r, err) }
		if err := s.nativeDataHooks.BeginPublishedStage(strings.Repeat("9", 32), nativeIntegrationInit(1, 1, 1601, 1)); err != nil {
			t.Fatal("admission blocked rather than asynchronous budget result", err)
		}
		if err := s.nativeDataHooks.Close(context.Background()); !errors.Is(err, ErrNativeHookRecoveryPending) {
			t.Fatal("failed recorder must retain recoverable ownership", err)
		}
		s.nativeDataHooks.mu.Lock()
		retained := len(s.nativeDataHooks.active)
		s.nativeDataHooks.mu.Unlock()
		if retained != 1 {
			t.Fatal("failed recorder was garbage-collected despite pending bytes")
		}
		if result.FirstError == "" || result.CaptureComplete {
			t.Fatal("budget failure missing", result)
		}
	})
}

func TestNativeServerHookFinalWitnessFieldsOwnedAndBudgeted(t *testing.T) {
	t.Run("all_new_backing_owned", func(t *testing.T) {
		gate := make(chan struct{})
		var once sync.Once
		release := func() { once.Do(func() { close(gate) }) }
		defer release()
		root, id := t.TempDir(), strings.Repeat("a", 32)
		q, err := newNativeDataHookQueue(16, func() (*contests.NativeDataRun, error) {
			<-gate
			return contests.NewNativeDataRun(root, id, contests.NativeDataOptions{})
		})
		if err != nil {
			t.Fatal(err)
		}
		init := nativeIntegrationInit(101, 22, 1601, 9)
		init.Key.Epoch = 1
		init.PerspectiveID = "synthetic-perspective"
		init.SourceInventoryWitness = []byte("synthetic-inventory-only")
		capture := contests.NativeDataCapture{Kind: "source-evidence", CaptureSessionID: "synthetic-stream", CaptureID: "synthetic-source", PerspectiveID: init.PerspectiveID, ApplyID: "synthetic-apply", ApplySequence: 42, HasApplySequence: true, Body: []byte("body"), ApplyWitness: []byte("apply"), SourceEnvelope: []byte("source"), SourceEndWitness: []byte("source-end"), ApplyEndWitness: []byte("apply-end"), Index: 1}
		if err = q.BeginPublishedStage(init); err != nil {
			t.Fatal(err)
		}
		if err = q.AppendNativeCapture(init.Key, capture); err != nil {
			t.Fatal(err)
		}
		for _, raw := range [][]byte{init.SourceInventoryWitness, capture.Body, capture.ApplyWitness, capture.SourceEnvelope, capture.SourceEndWitness, capture.ApplyEndWitness} {
			raw[0] = 'X'
		}
		release()
		report, _ := q.Close(context.Background(), "interrupted", 1)
		if len(report.Run.Stages) != 1 {
			t.Fatal(report)
		}
		read, err := contests.ReadNativeDataJournal(filepath.Join(root, "native-data", id, report.Run.Stages[0].DataFile))
		if err != nil {
			t.Fatal(err)
		}
		var storedInit contests.NativeDataStageInit
		if err = json.Unmarshal(read.Records[0].Value, &storedInit); err != nil {
			t.Fatal(err)
		}
		if storedInit.PerspectiveID != init.PerspectiveID || string(storedInit.SourceInventoryWitness) != "synthetic-inventory-only" {
			t.Fatal("new init witness aliases caller")
		}
		var stored contests.NativeDataCapture
		if err = json.Unmarshal(read.Records[1].Value, &stored); err != nil {
			t.Fatal(err)
		}
		if stored.CaptureSessionID != "synthetic-stream" || stored.CaptureID != "synthetic-source" || stored.PerspectiveID != init.PerspectiveID || stored.ApplyID != "synthetic-apply" || !stored.HasApplySequence || stored.ApplySequence != 42 || string(stored.Body) != "body" || string(stored.ApplyWitness) != "apply" || string(stored.SourceEnvelope) != "source" || string(stored.SourceEndWitness) != "source-end" || string(stored.ApplyEndWitness) != "apply-end" {
			t.Fatal("final capture field lost or aliased", stored)
		}
		if report.CaptureComplete || report.Run.NativeDataComplete {
			t.Fatal("opaque synthetic witness claimed complete")
		}
	})
	t.Run("aggregate_backing_budget_before_clone", func(t *testing.T) {
		gate := make(chan struct{})
		var once sync.Once
		release := func() { once.Do(func() { close(gate) }) }
		defer release()
		q, err := newNativeDataHookQueue(64, func() (*contests.NativeDataRun, error) {
			<-gate
			return nil, errors.New("synthetic factory intentionally does not write")
		})
		if err != nil {
			t.Fatal(err)
		}
		init := nativeIntegrationInit(101, 22, 1601, 9)
		init.Key.Epoch = 1
		if err = q.BeginPublishedStage(init); err != nil {
			t.Fatal(err)
		}
		blob := make([]byte, nativeDataHookMaxWireBytes)
		capture := contests.NativeDataCapture{Kind: "source-evidence", Body: blob, ApplyWitness: blob, SourceEnvelope: blob, SourceEndWitness: blob, ApplyEndWitness: blob}
		accepted := 0
		for ; accepted < 64; accepted++ {
			if err = q.AppendNativeCapture(init.Key, capture); err != nil {
				break
			}
		}
		if !errors.Is(err, contests.ErrNativeDataCapacity) || accepted == 0 || accepted >= 63 {
			t.Fatal("new witness backings bypassed 8MiB accounting", accepted, err)
		}
		q.mu.Lock()
		queued, slots, rejected := q.queuedBytes, len(q.requests), q.rejected
		q.mu.Unlock()
		if queued > nativeDataHookMaxQueuedBytes || slots >= 64 || rejected != 1 {
			t.Fatal("capacity guard used count only or cloned rejected input", queued, slots, rejected)
		}
		release()
		report, _ := q.Close(context.Background(), "interrupted", 1)
		if report.FirstError == "" || report.RejectedHooks != 1 || report.CaptureComplete {
			t.Fatal(report)
		}
	})
	t.Run("upstream_error_marks_inner_run", func(t *testing.T) {
		gate := make(chan struct{})
		var once sync.Once
		release := func() { once.Do(func() { close(gate) }) }
		defer release()
		root, id := t.TempDir(), strings.Repeat("b", 32)
		q, err := newNativeDataHookQueue(8, func() (*contests.NativeDataRun, error) {
			<-gate
			return contests.NewNativeDataRun(root, id, contests.NativeDataOptions{})
		})
		if err != nil {
			t.Fatal(err)
		}
		init := nativeIntegrationInit(101, 22, 1601, 9)
		init.Key.Epoch = 1
		if err = q.BeginPublishedStage(init); err != nil {
			t.Fatal(err)
		}
		q.fail(errors.New("synthetic upstream gap before slow factory opened"))
		release()
		report, _ := q.Close(context.Background(), "interrupted", 1)
		if report.FirstError == "" || !strings.Contains(report.Run.FirstError, "server_hook_gap_or_error") || report.Run.NativeDataComplete {
			t.Fatal("outer queue failure absent from independent inner seal", report)
		}
		persisted, err := contests.ReadNativeDataRun(root, id)
		if err != nil {
			t.Fatal(err)
		}
		if persisted.FirstError != report.Run.FirstError {
			t.Fatal("MarkIncomplete was not persisted", persisted)
		}
	})
}

func TestNativeServerHookOwnedColdRecorderPersistsOuterReceipt(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "dedicated-witness")
	s := &Server{config: Config{NativeDataHooks: NativeDataHookConfig{Enabled: true, Directory: directory, QueueDepth: 16, MaxActive: 1}}, logWriter: io.Discard}
	s.initNativeDataHooks()
	if s.nativeDataHooks == nil {
		t.Fatal("optional cold init unavailable")
	}
	id := strings.Repeat("d", 32)
	init := nativeIntegrationInit(1, 1, 1601, 1, contests.NativeDataPlayer{UIN: 1, PlayerID: 1})
	if err := s.nativeDataHooks.BeginPublishedStage(id, init); err != nil {
		t.Fatal(err)
	}
	if err := s.nativeDataHooks.AppendAcceptedWire(1, 1, contests.NativeDataAcceptedWire{UIN: 2, PlayerID: 1, Wire: []byte{1}}); err == nil {
		t.Fatal("wrong roster accepted")
	}
	if err := s.nativeDataHooks.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(directory, "native-data", id, "server-hook-report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report nativeDataHookReport
	if err = json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.FirstError == "" || report.RejectedHooks == 0 || report.CaptureComplete || report.Run.NativeDataComplete || report.RunManifestSHA256 == "" {
		t.Fatal("outer failure/actual manifest digest not persisted", report)
	}
	read, err := contests.ReadNativeDataRun(directory, id)
	if err != nil {
		t.Fatal(err)
	}
	if read.ManifestSHA256 != report.RunManifestSHA256 || read.FirstError == "" {
		t.Fatal("inner incomplete receipt and outer manifest binding mismatch", read)
	}
	if _, err = os.Stat(filepath.Join(directory, nativeHookProcessLock)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("owned process lock not released after drain", err)
	}
	size, err := nativeHookDiskSize(directory)
	if err != nil || size > 512*1024*1024 {
		t.Fatal("actual cold recorder budget violated", size, err)
	}
	// A later cold init can audit this owned root; no arbitrary directory is
	// scanned and no old recording is removed to make room.
	d, err := newNativeHookDiskBudget(NativeDataHookConfig{Directory: directory})
	if err != nil {
		t.Fatal(err)
	}
	defer d.closeOwnedLock()
	if d.used != size {
		t.Fatal("cold retained-byte accounting mismatch", d.used, size)
	}
}

func TestNativeServerHookColdRootMarkerAndRetainedLimit(t *testing.T) {
	t.Run("oversized_marker_refused_unchanged", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, nativeHookOwnerName)
		before := bytes.Repeat([]byte{'x'}, 2048)
		if err := os.WriteFile(path, before, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := newNativeHookDiskBudget(NativeDataHookConfig{Directory: root}); err == nil {
			t.Fatal("unbounded ownership marker accepted")
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("ownership marker changed")
		}
		if _, err = os.Stat(filepath.Join(root, nativeHookProcessLock)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("rejected marker claimed a writer lock")
		}
	})
	t.Run("retained_bytes_above_config_refused_without_deletion", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, nativeHookOwnerName), []byte(nativeHookOwnerText), 0600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "old-evidence.dat")
		before := bytes.Repeat([]byte{0x6d}, 2*1024*1024)
		if err := os.WriteFile(path, before, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := newNativeHookDiskBudget(NativeDataHookConfig{Directory: root, DiskLimitMB: 1}); !errors.Is(err, contests.ErrNativeDataCapacity) {
			t.Fatal("retained disk limit ignored", err)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("old evidence pruned to free budget")
		}
		if _, err = os.Stat(filepath.Join(root, nativeHookProcessLock)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("failed cold initialization leaked its own writer lock")
		}
	})
}
