package probe

import (
	"encoding/binary"
	"fmt"
	"net"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
	"time"
)

func difficultySundaySet(t *testing.T, server *Server, actor *connectionSession, level byte) {
	t.Helper()
	s := server.roomSignupSnapshot(actor.RoomID)
	result := server.handleAdventureDifficultyCommand(actor, nil, []string{"pve-difficulty", "set", fmt.Sprint(s.RoomID), fmt.Sprint(s.Signup.Instance), fmt.Sprint(s.Revision), fmt.Sprint(level)}, true)
	if !result.handled {
		t.Fatal("difficulty request was not handled")
	}
}

func TestAdventureDifficultyRetiredAllWeekAndZeroRecovery(t *testing.T) {
	for day := 0; day < 7; day++ {
		at := time.Date(2026, 10, 19+day, 12, 0, 0, 0, adventureExperienceLocation)
		t.Run(at.Weekday().String(), func(t *testing.T) {
			server, owner, state := eveningRoomFixture(t)
			server.adventureDifficultyClock = func() time.Time { return at }
			if adventureDifficultyOpenAt(at) {
				t.Fatal("difficulty calendar reopened")
			}
			if _, err := state.UpdateMatchSettings(owner.Profile.PlayerID, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(1623), GameType: roomstate.GameTypeAdventure, AdventureDifficulty: 9}); err != nil {
				t.Fatal(err)
			}
			owner.adventureDifficultyReady.Store(true)
			before := state.Snapshot()
			for level := byte(1); level <= 9; level++ {
				difficultySundaySet(t, server, owner, level)
				after := state.Snapshot()
				if after.Settings.AdventureDifficulty != 0 || after.Revision != before.Revision {
					t.Fatal("retired request changed room", after)
				}
			}
			difficultySundaySet(t, server, owner, 0)
			if state.Snapshot().Settings.AdventureDifficulty != 0 {
				t.Fatal("ordinary reset failed")
			}
		})
	}
}

func difficultySundayEntryFixture(t *testing.T, level byte) (*Server, []*connectionSession, []byte) {
	t.Helper()
	server, sessions := lostForestEntryParty(t)
	owner := sessions[0]
	if err := server.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(473, 2)); err != nil {
		t.Fatal(err)
	}
	current := server.roomSignupSnapshot(owner.RoomID).Settings
	current.AdventureDifficulty = level
	if _, err := server.worldState().UpdateMatchSettings(owner.UIN, current); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().SetReady(sessions[1].UIN, true); err != nil {
		t.Fatal(err)
	}
	body := binary.BigEndian.AppendUint32(nil, owner.UIN)
	body = binary.BigEndian.AppendUint32(body, 1)
	return server, sessions, testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, body)
}

func TestAdventureDifficultyRetiredNativeStartAndEntry(t *testing.T) {
	for _, day := range []int{25, 26} {
		for _, cached := range []byte{0, 9} {
			t.Run(fmt.Sprintf("day%d/cache%d", day, cached), func(t *testing.T) {
				server, sessions, request := difficultySundayEntryFixture(t, cached)
				owner, peer := sessions[0], sessions[1]
				server.adventureDifficultyClock = func() time.Time { return time.Date(2026, 10, day, 12, 0, 0, 0, adventureExperienceLocation) }
				// Neither participant needs the retired client component.
				owner.adventureDifficultyReady.Store(false)
				peer.adventureDifficultyReady.Store(false)
				result := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, owner, "retired-test", "local", "local", request)
				if !result.handled || result.result != "qqt_start_game_success" {
					t.Fatal("ordinary native start blocked", result.result)
				}
				packet, err := game.InspectLocalPacket(result.response)
				if err != nil || len(packet.Payload) != 2 || binary.BigEndian.Uint16(packet.Payload) != game.StartGameResultSuccess {
					t.Fatal("native start result", err)
				}
				battle, err := server.adventureBattle(owner.CurrentGameID)
				if err != nil || battle.Difficulty() != 0 || server.roomSignupSnapshot(owner.RoomID).Settings.AdventureDifficulty != 0 {
					t.Fatal("legacy cache restored match buffs", err)
				}
				item, found, err := server.playerStore.InventoryItem(t.Context(), owner.UIN, 473)
				if err != nil || !found || item.NumOfItem != 1 {
					t.Fatal("owner entry debit", item, err)
				}
				item, found, err = server.playerStore.InventoryItem(t.Context(), peer.UIN, 473)
				if err != nil || (found && item.NumOfItem != 0) {
					t.Fatal("peer without feather could not enter", item, err)
				}
			})
		}
	}
}

func TestAdventureDifficultyRetiredStateKeepsOwnerContract(t *testing.T) {
	server, owner, state := eveningRoomFixture(t)
	owner.adventureDifficultyReady.Store(true)
	left, right := net.Pipe()
	t.Cleanup(func() { server.stopTCP(left); left.Close(); right.Close() })
	owner.connection = left
	owner.notePacket(testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil))
	for day := 0; day < 7; day++ {
		snapshot := state.Snapshot()
		snapshot.Settings.AdventureDifficulty = 9 // obsolete external snapshot cannot advertise a buff
		read := readChatPackets(right, 1)
		server.sendAdventureDifficultyState(owner, owner.UIN, snapshot)
		select {
		case packet := <-read:
			frame, err := game.InspectLocalPacket(packet.packet)
			if packet.err != nil || err != nil || len(frame.Payload) < 6 {
				t.Fatal("state transport", packet.err, err)
			}
			n := int(binary.BigEndian.Uint16(frame.Payload[4:6]))
			if n > len(frame.Payload)-6 {
				t.Fatal("truncated STATE")
			}
			fields := strings.Split(string(frame.Payload[6:6+n]), "|")
			if len(fields) != 14 || fields[11] != "0" || fields[13] != "0" || fields[6] != fmt.Sprint(snapshot.OwnerID) || fields[7] != fmt.Sprint(owner.Profile.PlayerID) {
				t.Fatal("neutral owner metadata", fields)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing owner STATE")
		}
	}
}

func TestAdventureDifficultyRetiredCannotDiscardActiveBattle(t *testing.T) {
	server, sessions, battle, _ := adventurePenaltyParty(t, 2)
	if err := server.discardUnstartedAdventureBattle(sessions[0].RoomID, 88); err == nil {
		t.Fatal("active battle discarded")
	}
	if kept, err := server.adventureBattle(88); err != nil || kept != battle {
		t.Fatal("active battle disappeared", err)
	}
}
