package probe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"slices"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestAdventureWireSpawnEverySlotIsEquallyReachable(t *testing.T) {
	for count := 2; count <= 8; count++ {
		players := make([]game.PlayerGameInfo, count)
		for i := range players {
			players[i] = game.PlayerGameInfo{PlayerID: uint16(i + 1), RoleID: byte(i + 1), TeamID: 1,
				DelayTime: uint32(i * 10), ExtPoint: uint32(i * 100), NewItems: []game.GameItemType{{ItemID: 20044, Quantity: int16(i + 1)}}}
		}
		original := slices.Clone(players)
		counts := make([][]int, count)
		for i := range counts {
			counts[i] = make([]int, count)
		}
		seen := map[string]bool{}
		var enumerate func([]byte, int)
		enumerate = func(draws []byte, remaining int) {
			if remaining > 1 {
				for choice := 0; choice < remaining; choice++ {
					enumerate(append(draws, byte(choice)), remaining-1)
				}
				return
			}
			got, err := randomizeAdventureGamePlayers(players, bytes.NewReader(draws))
			if err != nil {
				t.Fatal(err)
			}
			key := fmt.Sprint(got)
			if seen[key] {
				t.Fatal("two draw sequences produced the same roster")
			}
			seen[key] = true
			for slot, player := range got {
				if !reflect.DeepEqual(player, original[player.PlayerID-1]) {
					t.Fatal("role, props, points or delay changed with spawn order")
				}
				counts[player.PlayerID-1][slot]++
			}
		}
		enumerate(nil, count)
		factorial := 1
		for i := 2; i <= count; i++ {
			factorial *= i
		}
		if len(seen) != factorial || !reflect.DeepEqual(players, original) {
			t.Fatalf("count %d permutation coverage/input mutation", count)
		}
		for _, slots := range counts {
			for _, n := range slots {
				if n != factorial/count {
					t.Fatalf("unfair slot counts: %v", slots)
				}
			}
		}
	}
}

func TestAdventureWireSpawnFailsClosedOnEntropyError(t *testing.T) {
	players := []game.PlayerGameInfo{{PlayerID: 1, RoleID: 8, TeamID: 1}, {PlayerID: 2, RoleID: 9, TeamID: 1}}
	before := slices.Clone(players)
	if got, err := randomizeAdventureGamePlayers(players, bytes.NewReader(nil)); got != nil || !errors.Is(err, io.EOF) {
		t.Fatalf("partial usable roster on entropy failure: %+v, %v", got, err)
	}
	if !reflect.DeepEqual(before, players) {
		t.Fatal("failed shuffle mutated input")
	}
	if got, err := randomizeAdventureGamePlayers(players[:1], bytes.NewReader(nil)); err != nil || !reflect.DeepEqual(got, players[:1]) {
		t.Fatal("solo round unexpectedly needs a shuffle")
	}
}

func TestStaffAdventureGameBeginPermutesCoordinatesWithoutChangingIdentity(t *testing.T) {
	type nativeCase struct {
		Label    string
		Identity uint32
		Stage    uint32
		Before   []game.PlayerGameInfo
		After    []game.PlayerGameInfo
	}
	var cases []nativeCase
	for _, identity := range []uint32{0, uint32(game.IdentityPatrol), uint32(game.IdentityNetAdmin)} {
		one, two := game.DefaultPlayerProfile(), game.DefaultPlayerProfile()
		one.Identity = identity
		two.PlayerID, two.GameInfo.RoleID = 2, 9
		actor := &connectionSession{UIN: 1_000_001, Profile: one, RoomID: 1, CurrentGameID: 7}
		peer := &connectionSession{UIN: 1_000_002, Profile: two, RoomID: 1, CurrentGameID: 7}
		peer.setUIN(peer.UIN)
		peer.setRoomID(1)
		server := &Server{liveSessions: map[net.Conn]*connectionSession{nil: peer}}
		participants := []match.AdventureParticipant{{UIN: actor.UIN, PlayerID: one.PlayerID, RoleID: one.GameInfo.RoleID, TeamID: 1},
			{UIN: peer.UIN, PlayerID: two.PlayerID, RoleID: two.GameInfo.RoleID, TeamID: 1}}
		original := slices.Clone(participants)
		for _, stage := range []uint32{7, 8} {
			// Eight seed bytes followed by the two-player Fisher-Yates choice 0.
			entropy := bytes.NewReader([]byte{1, 2, 3, 4, 5, 6, 7, 8, 0})
			data, err := server.newAdventureGameDataWithReader(actor, stage, mapdata.AdventureMap{ID: 1649}, one.PlayerID, participants, entropy)
			if err != nil {
				t.Fatal(err)
			}
			wire, err := data.MarshalLengthPrefixedNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := game.ParseLengthPrefixedGameBeginDataNetwork(wire)
			if err != nil {
				t.Fatal(err)
			}
			if decoded.ArbitratorPlayerID != one.PlayerID || len(decoded.Players) != 2 || decoded.Players[0].PlayerID != 2 || decoded.Players[1].PlayerID != 1 {
				t.Fatalf("identity %x stage %d retained the first-spawn pin or changed arbitration: %+v", identity, stage, decoded.Players)
			}
			for _, p := range decoded.Players {
				want := participants[p.PlayerID-1]
				if p.RoleID != want.RoleID || p.TeamID != 1 {
					t.Fatal("spawn permutation changed a role/team")
				}
			}
			if !reflect.DeepEqual(participants, original) || actor.Profile.PlayerID != 1 || peer.Profile.PlayerID != 2 || actor.Profile.Identity != identity {
				t.Fatal("authority/routing/input identities changed")
			}
			before := slices.Clone(decoded.Players)
			slices.SortFunc(before, func(a, b game.PlayerGameInfo) int { return int(a.PlayerID) - int(b.PlayerID) })
			cases = append(cases, nativeCase{fmt.Sprintf("identity_%x_stage_%d", identity, stage), identity, stage, before, decoded.Players})
		}
		if _, err := server.newAdventureGameDataWithReader(actor, 9, mapdata.AdventureMap{ID: 1649}, one.PlayerID, participants, bytes.NewReader(make([]byte, 8))); err == nil {
			t.Fatal("failed spawn entropy still produced GAME_BEGIN")
		}
	}
	if output := os.Getenv("QQT_NATIVE_SPAWN_FIXTURE_OUT"); output != "" {
		raw, err := json.MarshalIndent(cases, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(output, append(raw, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
