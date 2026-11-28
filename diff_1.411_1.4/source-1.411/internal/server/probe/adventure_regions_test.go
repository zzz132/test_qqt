package probe

import (
	"encoding/binary"
	"qqtang/internal/protocol/game"
	"testing"

	"qqtang/internal/game/match"
)

func regionTestCommand(t *testing.T, server *Server, actor *connectionSession, command string) protocolMessageResult {
	t.Helper()
	payload := binary.BigEndian.AppendUint32(nil, actor.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 1)
	payload = binary.BigEndian.AppendUint16(payload, 0xffff)
	payload = binary.BigEndian.AppendUint16(payload, uint16(len(command)))
	payload = append(payload, command...)
	packet := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, actor.RoomID, actor.UIN, payload)
	actor.mu.Lock()
	defer actor.mu.Unlock()
	return server.handleChatMessage(actor, "region-withdrawn", packet)
}

func TestAdventureRegionSynchronizationWithdrawn(t *testing.T) {
	for _, command := range []string{
		"/qqt pve-region sync 1 77 1601",
		"/qqt pve-region unlock 77 77 1601 1 1 1",
		"/qqt pve-region applied 77 77 1601 1 1 1",
		"/qqt pve-region sync 1 76 1601",
		"/qqt pve-region malformed",
	} {
		t.Run(command, func(t *testing.T) {
			server, host, peer, battle := newAdventureKillTransitionFixture(t)
			var err error
			battle, err = match.NewAdventureBattleWithStage(77, 1601, 123, 20, host.Profile.PlayerID, []match.AdventureParticipant{
				{PlayerID: host.Profile.PlayerID, TeamID: 1}, {PlayerID: peer.Profile.PlayerID, TeamID: 1},
			})
			if err != nil {
				t.Fatal(err)
			}
			server.battles[77] = battle
			// Old clients that opted in before withdrawal may not produce fanout.
			host.regionReadyStage.Store(77)
			peer.regionReadyStage.Store(77)
			before, err := battle.RegionState(host.Profile.PlayerID, 77, 1601)
			if err != nil {
				t.Fatal(err)
			}
			for _, actor := range []*connectionSession{host, peer} {
				result := regionTestCommand(t, server, actor, command)
				if !result.handled || result.result != "qqt_region_disabled" || len(result.response) == 0 || result.postResponse != nil || len(result.followUp) != 0 {
					t.Fatalf("withdrawn command still executes or leaks to chat: %+v", result)
				}
				if actor.regionControlCount != 0 {
					t.Fatal("withdrawn control updates runtime budget")
				}
			}
			after, err := battle.RegionState(host.Profile.PlayerID, 77, 1601)
			if err != nil || after != before {
				t.Fatalf("region state changed: %+v -> %+v %v", before, after, err)
			}
			if _, err := battle.PrepareNextStage(host.Profile.PlayerID); err == nil {
				t.Fatal("NPC completion gate bypassed")
			}
		})
	}
}

func TestAdventureRegionRetiredControlIsConsumedOutsideRoom(t *testing.T) {
	server, host, _, _ := newAdventureKillTransitionFixture(t)
	packet := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 0, host.UIN, nil)
	result, handled := server.handlePlayerFeatureCommand(host, packet, "/qqt pve-region sync 1 77 1601", false)
	if !handled || result.result != "qqt_region_disabled" || result.postResponse != nil {
		t.Fatal("retired command must be swallowed without effects")
	}
}
