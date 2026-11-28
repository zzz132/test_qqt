package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// This is command/admission/wire/settlement integration with a synthetic map
// catalog and temporary database, not a native scene or wall-clock play test.
func contestDamageEntryFixture(t *testing.T) (*Server, *connectionSession, []byte, net.Conn) {
	t.Helper()
	root := t.TempDir()
	for name, content := range map[string]string{
		"map/mapDesc.py":            "(1900, 'pve', 'damage fixture', 15, 13, 4, 'damage.map', 'x', 'x', 0, '', 0, 3),\n",
		"map/damage.map":            "contest-command-integration-fixture",
		"config/Continue.ini":       "[public]\ncontinuenum=1\n[continue1]\nmaps=1900\n",
		"object/mapElem/mapElem.py": "class QQTMapElem1(QQTMapElem):\n    imageID = 1\n    GridAttr = (0,)\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	left, right := net.Pipe()
	t.Cleanup(func() { left.Close(); right.Close() })
	const uin = 1000001
	template := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, uin, nil)
	owner := newChatSession(uin, 1, 1, 0, left, template)
	owner.localAddress, owner.remoteAddress = "127.0.0.1:8000", "127.0.0.1:9000"
	server := newChatTestServer(t, map[net.Conn]*connectionSession{left: owner})
	server.playerStore = openStaffMuteStore(t)
	if err := server.playerStore.Save(t.Context(), uin, owner.Profile); err != nil {
		t.Fatal(err)
	}
	var err error
	server.mapCatalog, err = mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	server.adventureRules, err = mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"/qqt events sync", "/qqt events prepare damage 1650"} {
		result, handled := server.handlePlayerFeatureCommand(owner, template, command, false)
		if !handled || result.result != "qqt_event_command" || len(result.response) == 0 {
			t.Fatalf("event route failed: %s", command)
		}
	}
	roomID, err := server.createAllocatedSessionRoom(owner, byte(roomstate.GameTypeAdventure), 0, roomstate.Properties{})
	if err != nil || roomID != 400 {
		t.Fatalf("challenge room = %d, %v", roomID, err)
	}
	payload := binary.BigEndian.AppendUint32(nil, uin)
	payload = binary.BigEndian.AppendUint32(payload, 1)
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, roomID, uin, payload)
	owner.notePacket(request)
	return server, owner, request, right
}

func TestContestDamageEntryCommandsCreateFiveMinuteRunAndCommitTimeout(t *testing.T) {
	server, owner, request, client := contestDamageEntryFixture(t)
	go func() { _, _ = io.Copy(io.Discard, client) }()
	roomID := owner.RoomID
	prepared, err := server.prepareAdventureRoomMatchStart(owner, request)
	if err != nil {
		t.Fatal(err)
	}
	view, err := game.InspectLocalPacket(prepared.followUp)
	if err != nil {
		t.Fatal(err)
	}
	begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(view.Payload)
	if err != nil || begin.MapID != contests.DamageClientMapID || begin.GameTime != 300 || len(begin.Players) != 1 {
		t.Fatalf("challenge wire map/clock/roster = %+v, %v", begin, err)
	}
	if prepared.startFollowUpResult != "qqt_adventure_create_pve_npc_boss_map_1900_groups_1" {
		t.Fatal(prepared.startFollowUpResult)
	}
	gameID := owner.CurrentGameID
	run := server.contest(gameID)
	if run == nil || run.result.Kind != contests.Damage || run.result.MapID != 1650 {
		t.Fatal("formal damage run not registered")
	}
	defer run.archive.Close(0)
	if remaining := time.Until(run.battle.Deadline()); remaining <= 299*time.Second || remaining > contests.DamageDuration {
		t.Fatal(remaining)
	}
	if !server.contestDamage(run, 1, 15, 35500, time.Now()) || !server.contestDamage(run, 1, 15, 35500, time.Now()) {
		t.Fatal("damage/duplicate acknowledgement failed")
	}
	server.executeContestCommand(owner, []string{"events", "attest", run.id, "1", "35500", "0"})
	schedule := *prepared.adventureTimeout
	schedule.Stage, schedule.Deadline = run.battle.StageClock()
	if err := server.completeAdventureTimeoutOnRoomActor(schedule, schedule.Deadline); err != nil {
		t.Fatal(err)
	}
	server.finalizeContest(gameID) // Explicitly finish the bounded attestation drain; no wall-clock play claimed.
	stored, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil || stored.Status != "timeout" || stored.ElapsedMS != 300000 || stored.Damage != 35500 || !stored.InformationComplete {
		t.Fatalf("timeout not committed exactly: %+v, %v", stored, err)
	}
	if owner.CurrentGameID != 0 || owner.RoomID != roomID {
		t.Fatal("challenge did not return to retained room")
	}
	if err := server.completeAdventureTimeoutOnRoomActor(schedule, schedule.Deadline.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	again, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil || again.Damage != stored.Damage || again.ElapsedMS != stored.ElapsedMS {
		t.Fatal("late timer changed committed result")
	}
}

// Real admission and framed packets through the existing ordered TCP
// writer. Callbacks are excluded: this tests wire order, not native loading.
func TestContestDamageConfigurationPrecedesGameBeginAndBoss(t *testing.T) {
	server, owner, request, client := contestDamageEntryFixture(t)
	inspection, inspectErr := game.InspectLocalPacket(request)
	if inspectErr != nil || inspection.Command != game.StartGameCommand {
		t.Fatalf("bad fixture start packet: %+v, %v", inspection, inspectErr)
	}
	config := ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}
	result := server.handleMatchStartMessage(config, owner, "contest-order", owner.localAddress, owner.remoteAddress, request)
	var outcome tcpDispatchOutcome
	outcome.applyMatchStart(result)
	run := server.contest(owner.CurrentGameID)
	if run == nil {
		t.Fatalf("formal damage run missing: handled=%v result=%s", result.handled, result.result)
	}
	defer run.archive.Close(0)
	if len(outcome.beforeResponse) == 0 {
		t.Fatal("contest configuration is missing before GAME_BEGIN")
	}
	expected, err := game.BuildLocalRawSectionChatNotification(request, eventRecord(owner.UIN, "BEGIN", run.id, contests.Damage, 1650))
	if err != nil {
		t.Fatal(err)
	}
	wantConfig, err := game.InspectLocalPacket(expected)
	if err != nil {
		t.Fatal(err)
	}
	// The ordered prefix can also carry runtime-clock admission. Validate
	// every frame separately instead of treating the concatenation as one.
	var beforePackets [][]byte
	for pending := outcome.beforeResponse; len(pending) > 0; {
		if len(pending) < 4 {
			t.Fatal("truncated configuration framing")
		}
		size := int(binary.BigEndian.Uint32(pending))
		if size < 4 || size > len(pending) {
			t.Fatal("invalid configuration frame length")
		}
		if _, err := game.InspectLocalPacket(pending[:size]); err != nil {
			t.Fatal(err)
		}
		beforePackets = append(beforePackets, pending[:size])
		pending = pending[size:]
	}
	gotConfig, err := game.InspectLocalPacket(beforePackets[0])
	if err != nil || gotConfig.Command != wantConfig.Command || !bytes.Equal(gotConfig.Payload, wantConfig.Payload) {
		t.Fatalf("wrong private configuration: %v", err)
	}
	if len(outcome.response) == 0 || len(outcome.followUp) == 0 || len(outcome.startFollowUp) == 0 {
		t.Fatal("ACK, GAME_BEGIN or boss spawn missing")
	}
	wantPackets := append(beforePackets, outcome.response, outcome.followUp, outcome.startFollowUp)
	packets := readChatPackets(client, len(wantPackets))
	if !server.deliverTCPSequence(tcpSequenceDelivery{
		connection: owner.connection, session: owner, config: config, connectionID: "contest-order",
		request: request, local: owner.localAddress, remote: owner.remoteAddress,
		beforeResponse: outcome.beforeResponse, beforeResponseResult: outcome.beforeResponseResult,
		response: outcome.response, result: outcome.result,
		followUp: outcome.followUp, followUpResult: outcome.followUpResult,
		startFollowUp: outcome.startFollowUp, startFollowUpResult: outcome.startFollowUpResult,
	}) {
		t.Fatal("ordered start delivery failed")
	}
	for i, want := range wantPackets {
		select {
		case got := <-packets:
			if got.err != nil || !bytes.Equal(got.packet, want) {
				t.Fatalf("start packet %d out of order: %v", i, got.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("start packet %d not received", i)
		}
	}
}
