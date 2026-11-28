package probe

import (
	"encoding/binary"
	"encoding/hex"
	"path/filepath"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"strconv"
	"strings"
	"testing"
)

func TestMatchPetSnapshotLatestDurablePetBeforeBeginBothModes(t *testing.T) {
	for _, mode := range []roomstate.GameType{roomstate.GameTypeCompetitiveNoItem, roomstate.GameTypeAdventure} {
		for _, active := range []bool{true, false} {
			t.Run(strconv.Itoa(int(mode))+"/active="+strconv.FormatBool(active), func(t *testing.T) {
				mapID := uint32(1)
				if mode == roomstate.GameTypeAdventure {
					mapID = 1601
				}
				f := newMatchStartDeliveryFixtureForMode(t, mode, mapID)
				store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pets.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer store.Close()
				f.server.playerStore = store
				for _, p := range []*connectionSession{f.owner, f.peer} {
					if err = store.Save(t.Context(), p.UIN, p.Profile); err != nil {
						t.Fatal(err)
					}
				}
				old, err := store.GrantPet(t.Context(), f.owner.UIN, 25001, "old")
				if err != nil {
					t.Fatal(err)
				}
				current, err := store.GrantPet(t.Context(), f.owner.UIN, 25002, "new")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = store.SetPetActive(t.Context(), f.owner.UIN, current.PetID, true); err != nil {
					t.Fatal(err)
				}
				if !active {
					if _, err = store.SetPetActive(t.Context(), f.owner.UIN, current.PetID, false); err != nil {
						t.Fatal(err)
					}
				}
				f.owner.Profile.GameInfo.PetID = old.PetID // stale room/native cached identity
				ownerWire := recordMatchStartDelivery(t, f.server, f.owner)
				peerWire := recordMatchStartDelivery(t, f.server, f.peer)
				start := f.start(t, f.peer)
				f.deliver(t, start)
				r := f.server.activityRound(f.owner.CurrentGameID)
				if r == nil || len(r.petSnapshots) != 2 {
					t.Fatal("start has no pet snapshot")
				}
				wantID := current.PetID
				if !active {
					wantID = 0
				}
				for _, entry := range []struct {
					s *connectionSession
					w *roundDispatchWrittenConn
				}{{f.owner, ownerWire}, {f.peer, peerWire}} {
					found, begin := false, false
					for _, packet := range matchStartDeliveredPackets(t, f.server, entry.s, entry.w) {
						if packet.Command == game.GameBeginNotifyCommand {
							begin = true
							if !found {
								t.Fatal("GAME_BEGIN preceded pet record")
							}
						}
						if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 {
							continue
						}
						n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
						text := string(packet.Payload[6 : 6+n])
						parts := strings.Split(text, "|")
						if len(parts) != 6 || parts[0] != "QQT_MATCH_PET" || parts[3] != strconv.Itoa(int(f.owner.UIN)) {
							continue
						}
						pet, err := hex.DecodeString(parts[5])
						if err != nil || len(pet) != 58 {
							t.Fatal(text)
						}
						if parts[2] != strconv.Itoa(int(r.wireID())) || binary.BigEndian.Uint32(pet) != wantID {
							t.Fatalf("wrong pet/wire %s", text)
						}
						if !active {
							for _, v := range pet {
								if v != 0 {
									t.Fatal("withdraw did not clear entire pet")
								}
							}
						}
						found = true
					}
					if !found || !begin {
						t.Fatalf("missing pet/begin %v/%v", found, begin)
					}
				}
				// Stage packets are re-keyed for the next map, keeping this round's pet.
				previousWire := r.wireID()
				if r.adventure != nil {
					if err := r.adventure.AdvanceStage(1602, f.owner.Profile.PlayerID, r.adventure.Participants()); err != nil {
						t.Fatal(err)
					}
					if !r.adventure.PublishWireStage(r.matchID, previousWire+1) {
						t.Fatal("could not publish next wire stage")
					}
					if previousWire == r.wireID() {
						t.Fatal("fixture did not advance wire stage")
					}
				}
				prefix := f.server.matchPetsPrefix(r.matchID, f.owner.packetTemplate())
				firstSize := binary.BigEndian.Uint32(prefix)
				text := roomPetRecordFromPacket(t, prefix[:firstSize])
				if !strings.Contains(text, "|"+strconv.Itoa(int(r.wireID()))+"|") {
					t.Fatal("stage retained old wire game")
				}
			})
		}
	}
}

func TestMatchPetSnapshotRoundExistsOutsideActivityRoutes(t *testing.T) {
	f := newMatchStartDeliveryFixtureForMode(t, roomstate.GameTypeAdventure, 1601)
	f.start(t, f.peer)
	original := f.server.activityRound(f.owner.CurrentGameID)
	f.server.initializeAdventureActivity(f.owner.RoomID, f.owner.CurrentGameID, 999999, original.adventure)
	current := f.server.activityRound(f.owner.CurrentGameID)
	if current == original || current == nil || current.adventureRoute.LastMap != 0 {
		t.Fatal("adventure without a seasonal route must retain round state without drop eligibility")
	}
}
