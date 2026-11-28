package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	lobbystate "qqtang/internal/game/lobby"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func pagedLobbyFixture(t *testing.T, count, poolSize int) (*Server, *connectionSession, []*connectionSession) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic-lobby.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	catalog, err := equipment.NewCatalog([]itemcatalog.Entry{
		{ID: 1000, Index: 4, Name: "fixture-hat", Categories: []string{"cap"}},
		{ID: 12087, Index: 92, Name: "fixture-card", Categories: []string{"namecard"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, equipmentCatalog: catalog, liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
	section, err := server.worldState().Section(1)
	if err != nil {
		t.Fatal(err)
	}
	var sessions []*connectionSession
	for i := 1; i <= count; i++ {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID, profile.SectionID = uint16(1000+i), 1 // durable ID deliberately differs from live ID
		profile.Nickname, profile.Honor = fmt.Sprintf("fixture%03d", i), uint32(i)
		profile.GameInfo.Point, profile.GameInfo.Degree = uint32(i%5)*101, uint16((i/5)%3+1)
		if i%3 == 0 {
			profile.Identity = uint32(game.IdentityPurpleDiamond)
		}
		profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(1000, 1), game.NewPermanentItemInfo(12087, 1)}
		uin := uint32(9900000 + i)
		if i == 1 {
			profile.GameInfo.Point = game.MaxPlayerExperience // must not replace the viewer's current session rank
		}
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
		if i%11 == 0 {
			if err := store.ApplyEquipmentChanges(t.Context(), uin, []equipment.Change{
				{RoleID: 7, Slot: equipment.SlotHeadFront, ItemID: 1000, Equipped: true},
				{RoleID: 7, Slot: equipment.SlotNamecard, ItemID: 12087, Equipped: true},
			}); err != nil {
				t.Fatal(err)
			}
		}
		profile.PlayerID = uint16(count + 1 - i)
		if i == 1 {
			profile.GameInfo.Point, profile.GameInfo.Degree = 0, 0
		}
		session := &connectionSession{UIN: uin, Profile: profile}
		session.setSelectedRoleID(byte(7 + i%2))
		session.setUIN(uin)
		left, right := net.Pipe()
		t.Cleanup(func() { left.Close(); right.Close() })
		server.liveSessions[left] = session
		sessions = append(sessions, session)
		if err := section.UpsertPlayer(lobbystate.Presence{UIN: uin, PlayerID: profile.PlayerID, SectionID: 1, Nickname: "presence-fallback"}); err != nil {
			t.Fatal(err)
		}
	}
	if poolSize != 0 {
		if err := store.EnableLobbyReadPool(t.Context(), poolSize); err != nil {
			t.Fatal(err)
		}
	}
	return server, sessions[0], sessions
}

func assertPagePayloadEqual(t *testing.T, server *Server, viewer *connectionSession, request game.PlayerListRequest) {
	t.Helper()
	want, err := server.fullPublicPlayerListBaseline(viewer, request)
	if err != nil {
		t.Fatal(err)
	}
	got, err := server.playerListEntries(viewer, request)
	if err != nil {
		t.Fatal(err)
	}
	wantWire, err := game.BuildPlayerListPayload(want)
	if err != nil {
		t.Fatal(err)
	}
	gotWire, err := game.BuildPlayerListPayload(got)
	if err != nil || !bytes.Equal(wantWire, gotWire) {
		t.Fatalf("page wire changed: start=%d count=%d: %v", request.StartPlayerID, request.Number, err)
	}
}

func TestPagedLobbySmallPagesAndWire(t *testing.T) {
	for _, pool := range []int{0, 4} {
		t.Run(fmt.Sprint(pool), func(t *testing.T) {
			server, viewer, _ := pagedLobbyFixture(t, 37, pool)
			for _, start := range []uint16{0, 1, 17, 37, 65535} {
				for _, number := range []uint16{0, 1, 7, 30, 100, 65535} {
					assertPagePayloadEqual(t, server, viewer, game.PlayerListRequest{StartPlayerID: start, Number: number})
				}
			}
			var ids []uint16
			var marker uint16
			for {
				page, err := server.playerListEntries(viewer, game.PlayerListRequest{StartPlayerID: marker, Number: 7})
				if err != nil {
					t.Fatal(err)
				}
				if len(page) == 0 {
					break
				}
				for _, entry := range page {
					ids = append(ids, entry.Player.PlayerID)
				}
				marker = page[len(page)-1].Player.PlayerID
				if len(ids) > 37 {
					t.Fatal("page repeated across exclusive marker")
				}
			}
			if len(ids) != 37 {
				t.Fatalf("cross-page count=%d want37", len(ids))
			}
			seen := map[uint16]bool{}
			for _, id := range ids {
				if seen[id] {
					t.Fatalf("duplicate live PlayerID %d", id)
				}
				seen[id] = true
			}
		})
	}
}

func TestPagedLobbyEmptyOnlineList(t *testing.T) {
	server, viewer, _ := pagedLobbyFixture(t, 1, 4)
	server.worldState().LeaveLobby(viewer.UIN, viewer.Profile.SectionID)
	for _, number := range []uint16{0, 1, 30} {
		assertPagePayloadEqual(t, server, viewer, game.PlayerListRequest{Number: number})
		page, err := server.playerListEntries(viewer, game.PlayerListRequest{Number: number})
		if err != nil || len(page) != 0 {
			t.Fatalf("empty online page: %+v / %v", page, err)
		}
	}
}

func TestPagedLobby300HydratesOnlyRequestedPage(t *testing.T) {
	server, viewer, _ := pagedLobbyFixture(t, 300, 4)
	var output bytes.Buffer
	server.logWriter = &output
	request := game.PlayerListRequest{Number: 30}
	var baselineMS, pagedMS []float64
	for round := 0; round < 3; round++ {
		for _, baseline := range []bool{true, false} {
			output.Reset()
			viewer.lobbyDiagnosticBits.Store(0)
			at := time.Now()
			var page []game.PlayerListEntry
			var err error
			if baseline {
				page, err = server.fullPublicPlayerListBaseline(viewer, request)
			} else {
				page, err = server.playerListEntries(viewer, request)
			}
			elapsed := float64(time.Since(at).Microseconds()) / 1000
			if err != nil || len(page) != 30 {
				t.Fatalf("300->30 baseline=%v: count=%d err=%v", baseline, len(page), err)
			}
			var event logEvent
			if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &event); err != nil {
				t.Fatal(err)
			}
			wantLoads := 30
			if baseline {
				wantLoads = 299
				baselineMS = append(baselineMS, elapsed)
			} else {
				pagedMS = append(pagedMS, elapsed)
			}
			if event.RequestTiming == nil || event.RequestTiming.ProfileLoads != wantLoads || event.RequestTiming.Returned != 30 {
				t.Fatalf("unexpected actual hydration counter baseline=%v: %+v", baseline, event.RequestTiming)
			}
		}
	}
	server.logWriter = io.Discard
	assertPagePayloadEqual(t, server, viewer, request)
	t.Logf("synthetic_online=300 requested=30 public_hydrations_before=299 after=30 baseline_ms=%v paged_ms=%v", baselineMS, pagedMS)
}

func TestPagedLobbyCompletedRankUpdateAndZeroCountPrune(t *testing.T) {
	server, viewer, sessions := pagedLobbyFixture(t, 37, 4)
	target := sessions[len(sessions)-1]
	changed := target.Profile
	changed.GameInfo.Point = game.MaxPlayerExperience
	if err := server.playerStore.Save(t.Context(), target.UIN, changed); err != nil {
		t.Fatal(err)
	}
	page, err := server.playerListEntries(viewer, game.PlayerListRequest{Number: 1})
	if err != nil || len(page) != 1 || page[0].Player.UIN != target.UIN {
		t.Fatalf("completed rank update not visible: %+v / %v", page, err)
	}
	assertPagePayloadEqual(t, server, viewer, game.PlayerListRequest{Number: 30})
	section, _ := server.worldState().Section(1)
	if err := section.UpsertPlayer(lobbystate.Presence{UIN: 9999999, PlayerID: 60000, SectionID: 1, Nickname: "stale-no-row"}); err != nil {
		t.Fatal(err)
	}
	if err := server.playerStore.Close(); err != nil {
		t.Fatal(err)
	}
	// A zero-count refresh still heals stale presence, but needs no rank or
	// profile query at all: the database/read pool are deliberately closed.
	if page, err := server.playerListEntries(viewer, game.PlayerListRequest{}); err != nil || len(page) != 0 {
		t.Fatalf("zero-count queried closed database: %+v / %v", page, err)
	}
	snapshot, _ := server.lobbySnapshot(viewer)
	if len(snapshot.Players) != 37 {
		t.Fatalf("zero-count stale row survived: %d", len(snapshot.Players))
	}
}

func TestPagedLobbyConcurrentPages(t *testing.T) {
	server, viewer, _ := pagedLobbyFixture(t, 300, 4)
	requests := []game.PlayerListRequest{{Number: 1}, {Number: 7}, {Number: 30}, {StartPlayerID: 1, Number: 7}, {StartPlayerID: 17, Number: 30}, {StartPlayerID: 65535, Number: 30}}
	expected := make([][]byte, len(requests))
	for index, request := range requests {
		page, err := server.fullPublicPlayerListBaseline(viewer, request)
		if err != nil {
			t.Fatal(err)
		}
		expected[index], err = game.BuildPlayerListPayload(page)
		if err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			requester := &connectionSession{UIN: viewer.UIN, Profile: viewer.Profile}
			for repeat := 0; repeat < 6; repeat++ {
				index := (worker + repeat) % len(requests)
				page, err := server.playerListEntries(requester, requests[index])
				if err != nil {
					errors <- err
					return
				}
				wire, err := game.BuildPlayerListPayload(page)
				if err != nil || !bytes.Equal(wire, expected[index]) {
					errors <- fmt.Errorf("concurrent wire changed: request%d: %w", index, err)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
}

func TestPagedLobbyConcurrentRankUpdatesKeepReturnedOrder(t *testing.T) {
	server, viewer, sessions := pagedLobbyFixture(t, 37, 4)
	stop, done := make(chan struct{}), make(chan struct{})
	errors := make(chan error, 1)
	go func() {
		defer close(done)
		for repeat := 0; repeat < 200; repeat++ {
			select {
			case <-stop:
				return
			default:
			}
			target := sessions[1+repeat%(len(sessions)-1)]
			profile := target.Profile
			profile.GameInfo.Point, profile.GameInfo.Degree = 0, 0
			if repeat%2 == 0 {
				profile.GameInfo.Point, profile.GameInfo.Degree = game.MaxPlayerExperience, game.MaxPlayerLevel
			}
			if err := server.playerStore.Save(t.Context(), target.UIN, profile); err != nil {
				errors <- err
				return
			}
		}
	}()
	defer func() {
		close(stop)
		<-done
		close(errors)
		for err := range errors {
			t.Error(err)
		}
	}()
	for repeat := 0; repeat < 60; repeat++ {
		page, err := server.playerListEntries(viewer, game.PlayerListRequest{Number: 30})
		if err != nil || len(page) != 30 {
			t.Fatalf("rank-update page size=%d / %v", len(page), err)
		}
		for index := 1; index < len(page); index++ {
			left, right := page[index-1].Player, page[index].Player
			if left.GameInfo.Point < right.GameInfo.Point ||
				left.GameInfo.Point == right.GameInfo.Point && left.GameInfo.Degree < right.GameInfo.Degree ||
				left.GameInfo.Point == right.GameInfo.Point && left.GameInfo.Degree == right.GameInfo.Degree && left.PlayerID >= right.PlayerID {
				t.Fatalf("displayed rank fields disagree with this response's ordering: index%d: %+v / %+v", index, left, right)
			}
		}
		if _, err := game.BuildPlayerListPayload(page); err != nil {
			t.Fatal(err)
		}
	}
}

// Frozen 4f475f93 full-public-profile baseline; never used by production.
func (server *Server) fullPublicPlayerListBaseline(session *connectionSession, request game.PlayerListRequest) ([]game.PlayerListEntry, error) {
	id := ""
	if session != nil {
		id = session.connectionID
	}
	timing := server.beginRequestTiming(session, id, "player_list", 8)
	defer timing.finish()
	snapshot, err := server.lobbySnapshot(session)
	if err != nil {
		return nil, err
	}
	timing.online = len(snapshot.Players)
	readView := server.playerStore.LobbyReadView()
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
			timing.loads++
			if readView != nil {
				profile, err = readView.LoadPublicProfile(context.Background(), presence.UIN)
			} else {
				profile, err = server.playerStore.LoadPublicProfile(context.Background(), presence.UIN)
			}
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
		var assignments []equipment.Assignment
		var projectionErr error
		if readView != nil {
			if server.equipmentCatalog != nil {
				assignments, projectionErr = readView.LoadEquipment(context.Background(), presence.UIN)
				if projectionErr == nil {
					profile.Inventory = server.equipmentCatalog.ProjectInventory(profile.Inventory, assignments)
				}
			}
		} else {
			profile, assignments, projectionErr = server.projectProfileEquipment(context.Background(), presence.UIN, profile)
		}
		if projectionErr != nil {
			return nil, fmt.Errorf("project online profile %d equipment: %w", presence.UIN, projectionErr)
		}
		if readView != nil {
			profile.Identity, projectionErr = readView.EffectiveIdentity(context.Background(), presence.UIN, profile.Identity, time.Now())
		} else {
			profile, projectionErr = server.effectivePublicProfile(context.Background(), presence.UIN, profile, time.Now())
		}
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
	timing.returned = end - start
	return append([]game.PlayerListEntry(nil), entries[start:end]...), nil
}
