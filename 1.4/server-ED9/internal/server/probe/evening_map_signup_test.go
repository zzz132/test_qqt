package probe

import (
	"fmt"
	"io"
	"os"
	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"slices"
	"strings"
	"testing"
)

func TestEveningWorkbookActualMapGameBeginConservesPool(t *testing.T) {
	root := os.Getenv("QQT_EVENING_MAP_ROOT")
	if root == "" {
		t.Skip("QQT_EVENING_MAP_ROOT not supplied")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{logWriter: io.Discard}
	session := &connectionSession{RoomID: 1, CurrentGameID: 19}
	participants := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}}
	cases := 0
	for _, id := range []uint32{901, 1001, 212, 216, 701, 702} {
		entry, ok := catalog.CompetitiveMap(id)
		if !ok {
			t.Fatalf("missing map%d", id)
		}
		for _, boss := range []bool{false, true} {
			if boss && len(entry.BossCandidates) == 0 {
				continue
			}
			begin, err := server.newCompetitiveGameData(session, entry, roomstate.CompetitiveFieldNoItem, 1, participants, boss)
			if err != nil {
				t.Fatalf("map%d Boss%t: %v", id, boss, err)
			}
			roll, err := entry.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{ItemSeed: begin.ItemSeed, ParticipantCount: 2, LargestTeamSize: 1, BossActive: boss})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(begin.Items, mergeCompetitiveSceneItems(roll.PendingItems)) || !slices.Equal(begin.NewItems, mergeCompetitiveSceneItems(roll.FinalItems)) {
				t.Fatalf("map%d emitted different quota", id)
			}
			wire, err := begin.MarshalLengthPrefixedNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := game.ParseLengthPrefixedGameBeginDataNetwork(wire)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(begin.Items, decoded.Items) || !slices.Equal(begin.NewItems, decoded.NewItems) {
				t.Fatalf("map%d wire lost quantity", id)
			}
			cases++
		}
	}
	if cases < 6 {
		t.Fatal("empty real-map GameBegin coverage")
	}
	t.Logf("actual resource GameBegin and parsed wire: %d map/Boss cases", cases)
}

func eveningRoomFixture(t *testing.T) (*Server, *connectionSession, *roomstate.State) {
	t.Helper()
	server := &Server{logWriter: io.Discard}
	t.Cleanup(server.roomActors.close)
	t.Cleanup(server.roomReadyTimeouts.close)
	t.Cleanup(server.roomLobbyPushes.close)
	owner := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.UpdateMatchSettings(owner.Profile.PlayerID, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(212), GameType: roomstate.GameTypeCompetitiveNoItem}); err != nil {
		t.Fatal(err)
	}
	return server, owner, state
}

func TestEveningSignupCommandUsesAuthenticatedRoomAndEpoch(t *testing.T) {
	server, owner, state := eveningRoomFixture(t)
	send := func(args []string) {
		t.Helper()
		if err := runRoomActor(server, owner.RoomID, "signup-fixture", func() error {
			result := server.handleRoomSignupCommand(owner, nil, args, true)
			if !result.handled {
				t.Fatal("command unhandled")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	token := state.Snapshot().Signup
	args := []string{"room-signup", "open", fmt.Sprint(owner.RoomID), fmt.Sprint(token.Instance), fmt.Sprint(token.Epoch)}
	send(args)
	if state.Snapshot().Signup.Phase != roomstate.SignupDisabled {
		t.Fatal("unsupported client enabled signup")
	}
	send([]string{"room-signup", "sync"})
	send(args)
	if state.Snapshot().Signup.Phase != roomstate.SignupOpen || !state.Snapshot().Signup.Contains(owner.Profile.PlayerID) {
		t.Fatal("authenticated owner did not enroll")
	}
	before := state.Snapshot()
	args[1] = "close"
	send(args)
	if state.Snapshot().Signup.Phase != roomstate.SignupOpen {
		t.Fatal("stale epoch closed current offer")
	}
	args[4] = fmt.Sprint(before.Signup.Epoch)
	args[2] = fmt.Sprint(owner.RoomID + 1)
	send(args)
	if state.Snapshot().Signup.Phase != roomstate.SignupOpen {
		t.Fatal("other-room request accepted")
	}
	record := roomSignupRecord(owner.UIN, owner.Profile.PlayerID, before)
	if !strings.HasPrefix(record, "QQT_ROOM_SIGNUP|1000001|STATE|") {
		t.Fatal(record)
	}
}

// Real production admission handler and game-event codec, with in-memory room
// state. Native physical landing and public-network delivery are separate tests.
func TestEveningWorkbookHandlerRoundIdentityAndDuplicate(t *testing.T) {
	server, owner, state := eveningRoomFixture(t)
	owner.CurrentGameID = 71
	owner.CurrentMapID = 212
	if _, err := state.StartMatch(71); err != nil {
		t.Fatal(err)
	}
	participants := []match.CompetitiveParticipant{{PlayerID: owner.Profile.PlayerID, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}}
	if err := server.replaceCompetitiveBattle(71, 212, owner.Profile.PlayerID, participants, match.CompetitiveRuleConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := server.initializeWorkbookDelivery(game.GameBeginData{GameID: 71, ItemSeed: 9, ArbitratorPlayerID: owner.Profile.PlayerID, Items: []game.GameItemType{{ItemID: 1, Quantity: 1}}}); err != nil {
		t.Fatal(err)
	}
	pending := itemdelivery.ExpandPending(9, []uint32{1})[0]
	receipt := itemdelivery.Receipt{Kind: itemdelivery.ReceiptRegister, GameID: 71, Epoch: 1, AuthorID: owner.Profile.PlayerID, Sequence: 1, Count: 1, Ordinal: 1, SceneID: 1, DueMS: pending.DueMS, SceneTimeMS: 150000, Row: 0, Col: 1}
	send := func(r itemdelivery.Receipt, uin uint32) gameEventMessageResult {
		t.Helper()
		body, err := r.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := game.MarshalGameEventPayload(uin, 1, itemdelivery.ReceiptSchema, body)
		if err != nil {
			t.Fatal(err)
		}
		request := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.RoomID, uin, payload)
		event, err := game.ParseGameEventPayload(payload)
		if err != nil {
			t.Fatal(err)
		}
		return server.handleWorkbookDelivery(owner, request, event)
	}
	if result := send(receipt, owner.UIN+1); result.result != "qqt_workbook_delivery_rejected" {
		t.Fatal("foreign UIN accepted")
	}
	old := receipt
	old.GameID--
	send(old, owner.UIN)
	if server.workbookDelivery(71).ledger.Cursor() != 1 {
		t.Fatal("other game mutated journal")
	}
	if result := send(receipt, owner.UIN); result.result == "qqt_workbook_delivery_rejected" {
		t.Fatal("valid registration rejected")
	}
	before := server.workbookDelivery(71).ledger.Cursor()
	send(receipt, owner.UIN)
	if server.workbookDelivery(71).ledger.Cursor() != before {
		t.Fatal("duplicate appended")
	}
	receipt.Kind = itemdelivery.ReceiptPrepared
	receipt.Outcome = itemdelivery.LandingCreated
	send(receipt, owner.UIN)
	if server.workbookDelivery(71).ledger.Cursor() != before+1 {
		t.Fatal("positive landing did not commit")
	}
	server.removeCompetitiveBattle(71)
	if server.workbookDelivery(71) != nil {
		t.Fatal("ended battle retained journal")
	}
}
