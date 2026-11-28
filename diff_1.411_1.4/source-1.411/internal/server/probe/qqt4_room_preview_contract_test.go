package probe

import (
	"bytes"
	"fmt"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestQQT4RoomPreviewPublicContract(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "沙漠队", roomstate.GameTypeAdventure)
	state, _ := server.worldState().Room(1)
	before := state.Snapshot()
	if _, err := server.worldState().SetAdventureDifficulty(1001, before.Signup.Instance, before.Revision, 9); err == nil {
		t.Fatal("retired difficulty request accepted")
	}
	viewer, client := roomLobbyRecipient(t, server, 10, 1, true)
	packet := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, 10, nil)
	result, handled := server.handlePlayerFeatureCommand(viewer, packet, "/qqt room-previews sync 1 1", false)
	if !handled || result.result != "qqt_room_preview" || result.postResponse == nil {
		t.Fatalf("lobby map/difficulty query unavailable: handled=%v result=%s", handled, result.result)
	}
	result.postResponse()
	read := <-readChatPackets(client, 1)
	if read.err != nil {
		t.Fatal(read.err)
	}
	inspection, err := game.InspectLocalPacket(read.packet)
	want := fmt.Sprintf("QQT_ROOM_PREVIEW|1|10|1|1|%d|0|", before.Settings.Map.MapID)
	if err != nil || inspection.Command != game.SectionChatNotifyCommand || !bytes.Contains(inspection.Payload, []byte(want)) {
		t.Fatalf("wrong authenticated map/difficulty readout: %x, %v; want %s", inspection.Payload, err, want)
	}
	if after := state.Snapshot(); after.Revision != before.Revision || after.Settings.AdventureDifficulty != 0 || after.Properties.Name != "沙漠队" {
		t.Fatal("preview changed authoritative room")
	}
}
