package probe

import (
	"encoding/binary"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

func seedVictoryMoodRound(t *testing.T, server *Server, sessions []*connectionSession) {
	t.Helper()
	server.petExperienceTable = []uint32{0, 180, 580}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range sessions {
		pet, err := players.GrantPet(t.Context(), session.UIN, 25001, "pet")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = players.SetPetActive(t.Context(), session.UIN, pet.PetID, true); err != nil {
			t.Fatal(err)
		}
		if _, err = server.playerStore.AdvanceActivePetCare(t.Context(), session.UIN, 20*40000); err != nil {
			t.Fatal(err)
		}
		server.startCarriedPetRound(session, 77)
	}
}

func TestPetVictoryMoodClientWinCannotInventACompletedRoom(t *testing.T) {
	server, owner, peer, battle := newOrdinaryGameOverAuthorityFixture(t)
	server.serverLifecycle = newServerLifecycle()
	db := retrySettlementDatabase(t, server, []*connectionSession{owner, peer})
	t.Cleanup(func() { server.Close() })
	seedVictoryMoodRound(t, server, []*connectionSession{owner, peer})
	for _, sender := range []*connectionSession{owner, peer} {
		result := ordinaryGameOverAuthorityUpload(t, server, sender, sender.Profile.PlayerID)
		if result.competitiveRoomSettlement != nil || battle.IsConcluded() {
			t.Fatal("client Win created an authoritative terminal")
		}
		pets, err := server.playerStore.ListPets(t.Context(), sender.UIN)
		if err != nil || len(pets) != 1 || pets[0].PetMood != 80 {
			t.Fatalf("untrusted victory changed mood: %+v %v", pets, err)
		}
	}
	var events int
	if err := db.QueryRow(`SELECT COUNT(*) FROM player_match_reward_events`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("untrusted terminal wrote events: %d %v", events, err)
	}
}

func TestPetVictoryMoodAuthoritativeWinnerReceiptRecoveryAndLegacyRefresh(t *testing.T) {
	for _, recovered := range []bool{false, true} {
		name := "normal"
		if recovered {
			name = "committed-reload-failure"
		}
		t.Run(name, func(t *testing.T) {
			server, sessions, battle, db, delivery, packet := retryCompetitiveFixture(t)
			var failure *failCommittedReload
			if recovered {
				failure = &failCommittedReload{PlayerStore: server.playerStore}
				players, err := application.NewPlayerService(failure, server.equipmentCatalog)
				if err != nil {
					t.Fatal(err)
				}
				server.playerService = players
			}
			seedVictoryMoodRound(t, server, sessions)
			wires := retryTimerRecordWires(server, sessions)
			delivery.connection = sessions[0].connection
			// The server already concluded that player1 won. A player's claim
			// that player2 won must be rejected or replaced by that real table.
			forged := ordinaryGameOverAuthorityUpload(t, server, sessions[1], sessions[1].Profile.PlayerID)
			if forged.competitiveRoomSettlement != nil {
				for _, row := range forged.competitiveRoomSettlement.GameOver.Results {
					if (row.Result == game.GameResultWin) != (row.PlayerID == sessions[0].Profile.PlayerID) {
						t.Fatalf("client replaced server winner: %+v", row)
					}
				}
				delivery.competitiveRoomSettlement = forged.competitiveRoomSettlement
			}
			if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "pet-victory-mood"); !handled || ok == recovered {
				t.Fatalf("completion/recovery result=%t/%t recovered=%t", handled, ok, recovered)
			}
			waitRetryState(t, server, sessions[0].RoomID, roomstate.PhasePreparing)
			server.competitiveCompletionWG.Wait()
			if recovered && !failure.failed.Load() {
				t.Fatal("owned post-COMMIT failure was not exercised")
			}
			for i, session := range sessions {
				want := uint16(80)
				if i == 0 {
					want++
				}
				pets, err := server.playerStore.ListPets(t.Context(), session.UIN)
				if err != nil || len(pets) != 1 || pets[0].PetMood != want || pets[0].PetExperience != 0 {
					t.Fatalf("authoritative short-round mood/XP=%+v want%d/0 %v", pets, want, err)
				}
				found := false
				for _, packet := range matchStartDeliveredPackets(t, server, session, wires[i]) {
					if packet.Command != game.PlayerPetsCommand {
						continue
					}
					// Actual compact PET_BASE_INFO in the legacy full-list packet:
					// count byte, then petID+0 and mood+18. No new UI protocol.
					if len(packet.Payload) < 21 || packet.Payload[0] != 1 ||
						binary.BigEndian.Uint32(packet.Payload[1:5]) != pets[0].PetID ||
						binary.BigEndian.Uint16(packet.Payload[19:21]) != want {
						t.Fatalf("legacy pet refresh differs from committed mood: %x", packet.Payload)
					}
					found = true
				}
				if !found {
					t.Fatal("committed mood was not refreshed to the old client")
				}
				if _, ok := battle.CommittedExperience(session.Profile.PlayerID); !ok {
					t.Fatal("existing receipt-based finalization was lost")
				}
			}
			server.deliverCompletedRoomGameOver(delivery, packet, "pet-victory-mood-replay")
			server.competitiveCompletionWG.Wait()
			pets, err := server.playerStore.ListPets(t.Context(), sessions[0].UIN)
			if err != nil || pets[0].PetMood != 81 {
				t.Fatalf("terminal retry repaid mood: %+v %v", pets, err)
			}
			for table, want := range map[string]int{"player_match_reward_events": 2, "competitive_settlement_receipts": 2, "room_settlement_batches": 1} {
				var count int
				if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil || count != want {
					t.Fatalf("%s count=%d want%d %v", table, count, want, err)
				}
			}
		})
	}
}
