package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// No installed-client fixture: these assertions must also run in source-only CI.
func TestCooperativeClientTimeoutWaitsForAuthoritativeDraw(t *testing.T) {
	for _, mapID := range []uint32{11, 701, 702} {
		t.Run(fmt.Sprint(mapID), func(t *testing.T) {
			server := &Server{logWriter: io.Discard}
			owner := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
			if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
				t.Fatal(err)
			}
			owner.CurrentGameID, owner.CurrentMapID = 10, mapID
			room, _ := server.sessionRoom(owner)
			if _, err := room.StartMatch(10); err != nil {
				t.Fatal(err)
			}
			if err := server.replaceCompetitiveBattle(10, mapID, owner.Profile.PlayerID,
				[]match.CompetitiveParticipant{{PlayerID: owner.Profile.PlayerID, RoleID: 1, TeamID: 1}},
				match.CompetitiveRuleConfig{Objective: match.CompetitiveObjectiveBoss,
					TeamTopology: match.CompetitiveTeamsCooperative, ConclusionPolicy: match.CompetitiveConclusionClientRule,
					BossID: "timeout-test", BossEntityIDs: []uint16{30001}}); err != nil {
				t.Fatal(err)
			}
			battle, _ := server.competitiveBattle(10)
			early := game.GameOverData{Time: game.DefaultCompetitiveGameTimeMS,
				Results: []game.GameResultData{{PlayerID: owner.Profile.PlayerID, Result: game.GameResultLoss}}}
			body, err := early.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			event := game.GameEvent{Schema: game.NotifyGameOverEvent, Body: body}
			output, err := server.handleMatchGameOver(owner, nil, event)
			if err != nil || !output.handledWithoutResponse || output.completeCompetitiveAfterSend || output.competitiveRoomSettlement != nil || battle.IsConcluded() {
				t.Fatalf("native timeout committed early: %+v, %v", output, err)
			}
			owner.Profile.PlayerID++
			if _, err := server.handleMatchGameOver(owner, nil, event); err == nil {
				t.Fatal("non-arbitrator timeout accepted")
			}
			owner.Profile.PlayerID--
			resolution, err := battle.ConcludeTimeout()
			if err != nil || !resolution.NewlyConcluded || resolution.AllPlayersLost {
				t.Fatalf("server timeout: %+v, %v", resolution, err)
			}
			settled := competitiveGameOverData(early.Time, resolution)
			if len(settled.Results) != 1 || settled.Results[0].Result != game.GameResultDraw {
				t.Fatalf("wire settlement is not a draw: %+v", settled)
			}
		})
	}
}

func TestConsumedInventoryCommandsPushAbsoluteZero(t *testing.T) {
	for _, command := range []string{"card use 4052", "card use 4055", "card use 4058", "card use 4061", "card use 4062", "vip use 30121", "discard 20043 1 confirm"} {
		t.Run(command, func(t *testing.T) {
			var id uint16
			if strings.HasPrefix(command, "discard") {
				id = 20043
			} else if _, err := fmt.Sscanf(command, strings.Fields(command)[0]+" use %d", &id); err != nil {
				t.Fatal(err)
			}
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "items.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			const uin uint32 = 1000001
			profile := game.DefaultPlayerProfile()
			profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(id, 1)}
			if err := store.Save(t.Context(), uin, profile); err != nil {
				t.Fatal(err)
			}
			serverSide, clientSide := net.Pipe()
			defer serverSide.Close()
			defer clientSide.Close()
			_ = serverSide.SetDeadline(time.Now().Add(3 * time.Second))
			_ = clientSide.SetDeadline(time.Now().Add(3 * time.Second))
			session := &connectionSession{UIN: uin, Profile: profile, connection: serverSide, connectionID: "inventory"}
			session.liveUIN.Store(uin)
			session.notePacket(testLocalRoutedPacket(t, 0x0107, 4, 0xFFFF, 0, uin))
			cap, err := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			defer cap.Close()
			server := &Server{playerStore: store, logWriter: io.Discard, capture: cap,
				liveSessions: map[net.Conn]*connectionSession{serverSide: session}}
			message, after := server.executePlayerFeatureCommand(session, command)
			if after == nil {
				t.Fatalf("command failed: %s", message)
			}
			done := make(chan struct{})
			go func() { defer close(done); after() }()
			prefix := make([]byte, 4)
			if _, err := io.ReadFull(clientSide, prefix); err != nil {
				t.Fatal(err)
			}
			size := binary.BigEndian.Uint32(prefix)
			if size < 4 || size > 65536 {
				t.Fatalf("packet size %d", size)
			}
			packet := make([]byte, size)
			copy(packet, prefix)
			if _, err := io.ReadFull(clientSide, packet[4:]); err != nil {
				t.Fatal(err)
			}
			<-done
			inspection, err := game.InspectLocalPacket(packet)
			if err != nil {
				t.Fatal(err)
			}
			if inspection.Command != game.PlayerItemAddNotifyCommand {
				t.Fatalf("command %x", inspection.Command)
			}
			refresh, err := game.ParsePlayerItemAddNotification(inspection.Payload)
			if err != nil {
				t.Fatal(err)
			}
			if refresh.UIN != uin || refresh.CommodityID != 0 {
				t.Fatalf("not an absolute inventory update: %+v", refresh)
			}
			foundZero := false
			for _, item := range refresh.Items {
				if item.ItemID == id && item.NumOfItem == 0 {
					foundZero = true
				}
			}
			if !foundZero {
				t.Fatalf("missing consumed item zero: %+v", refresh)
			}
			if _, found, err := store.InventoryItem(t.Context(), uin, id); err != nil || found {
				t.Fatalf("consumed item still stored: %t %v", found, err)
			}
		})
	}
}
