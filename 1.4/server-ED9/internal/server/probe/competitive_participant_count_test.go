package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestNativeParticipantRejectionMessage(t *testing.T) {
	err := fmt.Errorf("prepare match: %w", &mapdata.NativeParticipantCountError{NativeRule: 6, Count: 3})
	got := classifyStartGameRejection(err)
	if got.ResultID != game.StartGameResultTeamInvalid || got.Message != "该玩法需要偶数名玩家（至少两人）；当前3人，不能开始。" {
		t.Fatalf("unexpected rejection: %+v", got)
	}
}

func TestThreePlayersCannotStartNativeEvenPlayerModes(t *testing.T) {
	clientRoot := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if clientRoot == "" {
		clientRoot = filepath.Join("..", "..", "..", "client", "original")
		// Retail assets are deliberately excluded from the public repository.
		// An explicitly supplied client is always validated, never skipped.
		if _, err := os.Stat(filepath.Join(clientRoot, "map", "mapDesc.py")); os.IsNotExist(err) {
			t.Skip("set QQT_TEST_CLIENT_ROOT to run the verified-client integration test")
		}
	}
	catalog, err := mapdata.LoadCatalog(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []uint32{6} {
		for _, free := range []bool{false, true} {
			for _, random := range []bool{false, true} {
				t.Run(fmt.Sprintf("rule_%d/free_%t/random_%t", rule, free, random), func(t *testing.T) {
					server := &Server{mapCatalog: catalog, logWriter: io.Discard}
					profile := game.DefaultPlayerProfile()
					profile.GameInfo.Point = ^uint32(0)
					owner := &connectionSession{UIN: 1_000_001, Profile: profile}
					if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
						t.Fatal(err)
					}
					for id := uint16(2); id <= 3; id++ {
						teamID := byte(id)
						if free && id == 3 {
							teamID = 1 // Free room: two players against one.
						}
						if _, err := server.worldState().AttachMember(owner.RoomID, roomstate.Member{PlayerID: id, RoleID: 7, TeamID: teamID, Ready: true}); err != nil {
							t.Fatal(err)
						}
					}
					state, err := server.sessionRoom(owner)
					if err != nil {
						t.Fatal(err)
					}
					settings := state.Snapshot().Settings
					settings.CompetitiveMode = byte(rule)
					if !random {
						for _, id := range catalog.CompetitiveIDs() {
							candidate, ok := catalog.CompetitiveMap(id)
							if ok && candidate.Selectable && candidate.NativeRule == rule && candidate.PlayerLimit >= 3 && candidate.RequiredItemField == 0 {
								settings.Map = roomstate.FixedMapSelection(id)
								settings.PlayerLimit = candidate.PlayerLimit
								break
							}
						}
						if settings.Map.Kind != roomstate.MapSelectionFixed {
							t.Fatal("missing fixed map fixture")
						}
					}
					if _, err := state.UpdateMatchSettings(owner.Profile.PlayerID, settings); err != nil {
						t.Fatal(err)
					}
					if free {
						if _, err := state.UpdateProperties(owner.Profile.PlayerID, roomstate.Properties{Flag: roomstate.PropertyFlagFreeRule}); err != nil {
							t.Fatal(err)
						}
					}
					payload := make([]byte, 8)
					binary.BigEndian.PutUint32(payload[:4], owner.UIN)
					binary.BigEndian.PutUint32(payload[4:], 1)
					request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, owner.UIN, payload)
					result := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, owner, "odd-count", "local", "remote", request)
					if !result.handled || result.result != "qqt_start_game_rejected" || result.followUpResult != "qqt_start_game_rejection_notice" || len(result.response) == 0 || len(result.followUp) == 0 || len(result.startFollowUp) != 0 {
						t.Fatalf("unsafe start result: %+v", result)
					}
					if state.Snapshot().Phase != roomstate.PhasePreparing || owner.CurrentGameID != 0 || len(server.competitiveBattles) != 0 {
						t.Fatal("rejected start changed room or allocated a battle")
					}
				})
			}
		}
	}
}
