package probe

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	lobbystate "qqtang/internal/game/lobby"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"sort"
	"strconv"
	"testing"
	"time"
)

// Frozen exact deployed baseline oracle, for wire-equivalence comparison only.
func (server *Server) legacyPlayerListEntriesOracle(session *connectionSession, request game.PlayerListRequest) ([]game.PlayerListEntry, error) {
	snapshot, err := server.lobbySnapshot(session)
	if err != nil {
		return nil, err
	}
	entries := make([]game.PlayerListEntry, 0, len(snapshot.Players))
	stalePlayers := make([]lobbystate.Presence, 0)
	for _, presence := range snapshot.Players {
		// The lobby state is the durable projection used by room/list adapters,
		// but online presence ultimately belongs to a live primary game socket.
		// A process crash can race the legacy disconnect callback; never expose
		// that stale projection as an online player on the next periodic refresh.
		// Auxiliary shop sockets intentionally keep liveUIN at zero and therefore
		// cannot keep a disconnected account visible here.
		if !server.isLiveLobbyPlayer(session, presence.UIN, presence.SectionID) {
			stalePlayers = append(stalePlayers, presence)
			continue
		}
		profile := server.config.playerProfileForUIN(presence.UIN)
		switch {
		case presence.UIN == session.UIN:
			profile = session.Profile
		case server.playerStore != nil:
			profile, err = server.playerStore.Load(context.Background(), presence.UIN)
			if err != nil {
				return nil, fmt.Errorf("load online profile %d: %w", presence.UIN, err)
			}
		}
		// Presence owns the live section identity; SQLite owns durable profile
		// fields. They must agree, but preserving the live IDs prevents a stale
		// row from aliasing another online player during this response.
		profile.PlayerID = presence.PlayerID
		if profile.Nickname == "" {
			profile.Nickname = presence.Nickname
		}
		// The selected character is online session state, not durable account
		// state. SQLite therefore legitimately loads RoleID 0 for a remote
		// player; recover the live role before resolving role-scoped namecards
		// and other external equipment for every initial/periodic list page.
		if live := server.primarySessionForUIN(presence.UIN); live != nil {
			profile.GameInfo.RoleID = live.routingRoleID()
		}
		profile, assignments, projectionErr := server.projectProfileEquipment(context.Background(), presence.UIN, profile)
		if projectionErr != nil {
			return nil, fmt.Errorf("project online profile %d equipment: %w", presence.UIN, projectionErr)
		}
		profile, projectionErr = server.effectivePublicProfile(context.Background(), presence.UIN, profile, time.Now())
		if projectionErr != nil {
			return nil, fmt.Errorf("project online profile %d temporary identity: %w", presence.UIN, projectionErr)
		}
		entry := game.PlayerListEntryFromProfile(presence.UIN, profile)
		entry.Player.ExtItemIDs = server.equipmentCatalog.ItemIDsForRole(assignments, profile.GameInfo.RoleID)
		entries = append(entries, entry)
	}
	server.pruneStaleLobbyPlayers(session, stalePlayers)

	// Original lobby behavior orders by competitive experience. Degree is a
	// stable secondary projection; PlayerID guarantees deterministic ties.
	sort.Slice(entries, func(i, j int) bool {
		left, right := entries[i].Player, entries[j].Player
		if left.GameInfo.Point != right.GameInfo.Point {
			return left.GameInfo.Point > right.GameInfo.Point
		}
		if left.GameInfo.Degree != right.GameInfo.Degree {
			return left.GameInfo.Degree > right.GameInfo.Degree
		}
		return left.PlayerID < right.PlayerID
	})

	start := 0
	if request.StartPlayerID != 0 {
		for index := range entries {
			if entries[index].Player.PlayerID == request.StartPlayerID {
				start = index + 1
				break
			}
		}
	}
	if start >= len(entries) || request.Number == 0 {
		return nil, nil
	}
	limit := int(request.Number)
	if limit > game.PlayerListMaximumCount {
		limit = game.PlayerListMaximumCount
	}
	end := start + limit
	if end > len(entries) {
		end = len(entries)
	}
	return append([]game.PlayerListEntry(nil), entries[start:end]...), nil
}

// pruneStaleLobbyPlayers heals the durable lobby projection after an abrupt
// process exit raced or bypassed the legacy disconnect callback. The live
// primary game socket is the online-presence authority; shop/continuation
// sockets deliberately never satisfy isLiveLobbyPlayer. Pruning is idempotent
// and also increments the lobby revision, so every client's next periodic
// list refresh observes the departure instead of retaining an empty profile.
func TestLobbyPublicWireMatchesDeployedOracle(t *testing.T) {
	ctx := context.Background()
	store, e := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "fictional.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	catalog, e := equipment.NewCatalog([]itemcatalog.Entry{{ID: 1000, Index: 4, Name: "hat", Categories: []string{"cap"}}})
	if e != nil {
		t.Fatal(e)
	}
	s := &Server{playerStore: store, equipmentCatalog: catalog, liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
	section, e := s.worldState().Section(1)
	if e != nil {
		t.Fatal(e)
	}
	var viewer *connectionSession
	for i := 1; i <= 35; i++ {
		p := game.DefaultPlayerProfile()
		p.PlayerID = uint16(i)
		p.SectionID = 1
		p.Nickname = fmt.Sprintf("fiction%d", i)
		p.GameInfo.Point = uint32(i%4) * 10
		p.Honor = uint32(i)
		p.IconID = byte(i % 10)
		p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(1000, 1)}
		u := uint32(9900000 + i)
		if e = store.Save(ctx, u, p); e != nil {
			t.Fatal(e)
		}
		if e = store.ApplyEquipmentChanges(ctx, u, []equipment.Change{{RoleID: 7, Slot: equipment.SlotHeadFront, ItemID: 1000, Equipped: true}}); e != nil {
			t.Fatal(e)
		}
		session := &connectionSession{UIN: u, Profile: p}
		session.setUIN(u)
		session.setSelectedRoleID(7)
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		s.liveSessions[a] = session
		if viewer == nil {
			viewer = session
		}
		if e = section.UpsertPlayer(lobbystate.Presence{UIN: u, PlayerID: p.PlayerID, SectionID: 1, Nickname: p.Nickname}); e != nil {
			t.Fatal(e)
		}
	}
	if size, _ := strconv.Atoi(os.Getenv("QQT_DIAG_READ_POOL")); size != 0 {
		if e := store.EnableLobbyReadPool(ctx, size); e != nil {
			t.Fatal(e)
		}
	}
	for _, start := range []uint16{0, 1, 17, 35, 99} {
		for _, count := range []uint16{0, 1, 7, 30, 100} {
			r := game.PlayerListRequest{StartPlayerID: start, Number: count}
			a, e := s.legacyPlayerListEntriesOracle(viewer, r)
			if e != nil {
				t.Fatal(e)
			}
			b, e := s.playerListEntries(viewer, r)
			if e != nil {
				t.Fatal(e)
			}
			x, e := game.BuildPlayerListPayload(a)
			if e != nil {
				t.Fatal(e)
			}
			y, e := game.BuildPlayerListPayload(b)
			if e != nil {
				t.Fatal(e)
			}
			if !bytes.Equal(x, y) {
				t.Fatalf("wire changed start%d count%d", start, count)
			}
		}
	}
}
