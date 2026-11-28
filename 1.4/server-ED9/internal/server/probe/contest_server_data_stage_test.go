package probe

import (
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/protocol/game"
)

// Uses actual candidate map/rule resources, temporary SQLite and authenticated
// packet handlers. This is a server regression, not a native-client playtest.
func TestContestServerDataNativeDoorwayPublishesStageBeforeRecording(t *testing.T) {
	for _, kind := range []contests.Kind{contests.Speedrun, contests.LowTier} {
		for _, mapID := range []uint32{1649, 1628} {
			t.Run(fmt.Sprintf("%s/map%d", kind, mapID), func(t *testing.T) {
				testContestServerDataDoorwayRoute(t, kind, mapID)
			})
		}
	}
}

func testContestServerDataDoorwayRoute(t *testing.T, kind contests.Kind, mapID uint32) {
	t.Helper()
	server, owner, run := newServerDataParty(t, kind, mapID)
	server.liveSessions[nil] = owner
	deathSequence := uint32(0)
	clearStage := func() {
		t.Helper()
		count := run.battle.ReplaySnapshot().ExpectedNPCDeaths
		if count == 0 {
			t.Fatal("actual route has no NPC objectives")
		}
		for range count {
			deathSequence++
			death := game.PlayerDeathEvent{PlayerID: 30001, ClientTime: deathSequence * 100, PosX: 80, PosY: 80}
			body, err := death.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			payload, err := game.MarshalGameEventPayload(owner.UIN, deathSequence, game.NotifyPlayerDieEvent, body)
			if err != nil {
				t.Fatal(err)
			}
			packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload)
			if _, err = server.handleAdventureNPCDeath(owner, packet, death, run.battle, adventureDeathDispatchResult{}); err != nil {
				t.Fatal(err)
			}
		}
		if run.dataFailed {
			t.Fatalf("accepted NPC ledger failed before doorway: %s", run.dataError)
		}
	}
	stages := uint16(0)
	for {
		clearStage()
		stages++
		nextMap, hasNext := server.mapCatalog.Next(owner.CurrentMapID)
		if !hasNext {
			break
		}
		previousWire := run.battle.WireStageGameID()
		body := binary.BigEndian.AppendUint16(nil, owner.Profile.PlayerID)
		body = binary.BigEndian.AppendUint32(body, 12000)
		body = binary.BigEndian.AppendUint32(body, game.NoRemoteContinueFileIDWire)
		body = binary.BigEndian.AppendUint32(body, nextMap.ID)
		payload, err := game.MarshalGameEventPayload(owner.UIN, deathSequence+1, game.RequestGameNextMap, body)
		if err != nil {
			t.Fatal(err)
		}
		packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload)
		next, err := server.handleAdventureNextMap(owner, packet)
		if err != nil || len(next.followUp) == 0 || owner.CurrentMapID != nextMap.ID || run.battle.WireStageGameID() == previousWire {
			t.Fatalf("actual doorway did not publish a fresh stage: map=%d wire=%d err=%v", owner.CurrentMapID, run.battle.WireStageGameID(), err)
		}
		if run.dataFailed {
			t.Fatalf("valid native doorway poisoned the recording: %s", run.dataError)
		}
	}
	run.finishingAt, run.finishStatus = time.Now(), "cleared"
	if !server.finalizeContestAt(run.gameID, run.finishingAt, false) {
		t.Fatal("completed route did not finalize")
	}
	result, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil || !result.ServerDataComplete || !result.InformationComplete || result.ServerDataStatus != "complete" || result.ClearedStages != stages {
		t.Fatalf("full route lost its completed data proof: %+v, %v", result, err)
	}
	replay, err := contests.OpenServerDataReplayContext(t.Context(), server.playerStore.ContestArchiveRoot(), result)
	if err != nil {
		t.Fatal(err)
	}
	replay.Close()
	view, err := server.playerStore.ContestBestBoard(t.Context(), kind, mapID, 0, owner.UIN)
	if err != nil || view.Total != 1 || view.Mine.Entry == nil || view.Mine.Entry.Rank != 1 || view.Mine.Entry.Result.ReplayState != "verified" {
		t.Fatalf("valid data-only route not certified: %+v %v", view, err)
	}
}
