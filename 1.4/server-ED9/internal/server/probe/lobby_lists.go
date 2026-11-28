package probe

import (
	"context"
	"fmt"
	"math"
	"qqtang/internal/game/equipment"
	"sort"
	"time"

	lobbystate "qqtang/internal/game/lobby"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

const (
	localLobbyServerID     uint32 = 1
	localLobbyDialogID     uint16 = 1
	localLobbyReadPoolSize        = 4
)

func (server *Server) lobbySnapshot(session *connectionSession) (lobbystate.Snapshot, error) {
	if session == nil || session.UIN == 0 || session.Profile.SectionID == 0 {
		return lobbystate.Snapshot{}, fmt.Errorf("lobby list requires a logged-in session")
	}
	return server.worldState().LobbySnapshot(session.Profile.SectionID, 0)
}

func (server *Server) playerListEntries(session *connectionSession, request game.PlayerListRequest) ([]game.PlayerListEntry, error) {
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
	type rankedPresence struct {
		presence lobbystate.Presence
		point    uint32
		degree   uint16
	}
	ranked := make([]rankedPresence, 0, len(snapshot.Players))
	stalePlayers := make([]lobbystate.Presence, 0)
	remoteUINs := make([]uint32, 0, len(snapshot.Players))
	for _, presence := range snapshot.Players {
		// Keep primary-socket ownership authoritative before selecting a page;
		// offline and auxiliary-only rows cannot take a page slot.
		if !server.isLiveLobbyPlayer(session, presence.UIN, presence.SectionID) {
			stalePlayers = append(stalePlayers, presence)
			continue
		}
		candidate := rankedPresence{presence: presence}
		switch {
		case presence.UIN == session.UIN:
			candidate.point, candidate.degree = session.Profile.GameInfo.Point, session.Profile.GameInfo.Degree
		case server.playerStore != nil:
			remoteUINs = append(remoteUINs, presence.UIN)
		default:
			profile := server.config.playerProfileForUIN(presence.UIN)
			candidate.point, candidate.degree = profile.GameInfo.Point, profile.GameInfo.Degree
		}
		ranked = append(ranked, candidate)
	}
	server.pruneStaleLobbyPlayers(session, stalePlayers)
	if len(ranked) == 0 || request.Number == 0 {
		return nil, nil
	}
	if len(remoteUINs) != 0 {
		var keys map[uint32]persistence.LobbyRankKey
		if readView != nil {
			keys, err = readView.LoadLobbyRankKeys(context.Background(), remoteUINs)
		} else {
			keys, err = server.playerStore.LoadLobbyRankKeys(context.Background(), remoteUINs)
		}
		if err != nil {
			return nil, fmt.Errorf("load online ranking keys: %w", err)
		}
		for index := range ranked {
			if ranked[index].presence.UIN != session.UIN {
				key := keys[ranked[index].presence.UIN]
				ranked[index].point, ranked[index].degree = key.Point, key.Degree
			}
		}
	}
	// Preserve Point descending, Degree descending, live PlayerID ascending,
	// and the original exclusive StartPlayerID/missing-marker semantics.
	sort.Slice(ranked, func(i, j int) bool {
		left, right := ranked[i], ranked[j]
		if left.point != right.point {
			return left.point > right.point
		}
		if left.degree != right.degree {
			return left.degree > right.degree
		}
		return left.presence.PlayerID < right.presence.PlayerID
	})
	start := 0
	if request.StartPlayerID != 0 {
		for index := range ranked {
			if ranked[index].presence.PlayerID == request.StartPlayerID {
				start = index + 1
				break
			}
		}
	}
	if start >= len(ranked) {
		return nil, nil
	}
	end := min(start+min(int(request.Number), game.PlayerListMaximumCount), len(ranked))
	var page map[uint32]persistence.LobbyPageProfile
	if server.playerStore != nil {
		uins := make([]uint32, 0, end-start)
		for _, candidate := range ranked[start:end] {
			uins = append(uins, candidate.presence.UIN)
			if candidate.presence.UIN != session.UIN {
				timing.loads++
			}
		}
		if readView != nil {
			page, err = readView.LoadLobbyPage(context.Background(), uins, session.UIN, session.Profile, server.equipmentCatalog != nil, time.Now())
		} else {
			page, err = server.playerStore.LoadLobbyPage(context.Background(), uins, session.UIN, session.Profile, server.equipmentCatalog != nil, time.Now())
		}
		if err != nil {
			return nil, fmt.Errorf("load online page: %w", err)
		}
	}
	entries := make([]game.PlayerListEntry, 0, end-start)
	for _, candidate := range ranked[start:end] {
		presence := candidate.presence
		profile := server.config.playerProfileForUIN(presence.UIN)
		var assignments []equipment.Assignment
		if page != nil {
			profile, assignments = page[presence.UIN].Profile, page[presence.UIN].Equipment
		} else if presence.UIN == session.UIN {
			profile = session.Profile
		}
		// Presence owns the live actor ID; the requester's session and remote
		// durable profile retain their original public-field ownership.
		profile.PlayerID = presence.PlayerID
		if profile.Nickname == "" {
			profile.Nickname = presence.Nickname
		}
		if live := server.primarySessionForUIN(presence.UIN); live != nil {
			profile.GameInfo.RoleID = live.routingRoleID()
		}
		// Ranking and page hydration are separate reads. Keep the displayed
		// sort fields from this request's rank projection if a reward commits
		// between them; the response must agree with its own ordering.
		profile.GameInfo.Point, profile.GameInfo.Degree = candidate.point, candidate.degree
		if server.equipmentCatalog != nil && server.playerStore != nil {
			profile.Inventory = server.equipmentCatalog.ProjectInventory(profile.Inventory, assignments)
		}
		entry := game.PlayerListEntryFromProfile(presence.UIN, profile)
		entry.Player.ExtItemIDs = server.equipmentCatalog.ItemIDsForRole(assignments, profile.GameInfo.RoleID)
		entries = append(entries, entry)
	}
	timing.returned = len(entries)
	return entries, nil
}

// pruneStaleLobbyPlayers heals the durable lobby projection after an abrupt
// process exit raced or bypassed the legacy disconnect callback. The live
// primary game socket is the online-presence authority; shop/continuation
// sockets deliberately never satisfy isLiveLobbyPlayer. Pruning is idempotent
// and also increments the lobby revision, so every client's next periodic
// list refresh observes the departure instead of retaining an empty profile.
func (server *Server) pruneStaleLobbyPlayers(locked *connectionSession, players []lobbystate.Presence) {
	for _, presence := range players {
		server.liveMu.Lock()
		live := server.isLiveLobbyPlayerLocked(presence.UIN, presence.SectionID)
		if !live {
			// Keep the live-session ownership lock through compare-and-delete.
			// A reconnect either publishes liveUIN first and prevents this delete,
			// or starts afterwards and recreates its presence normally.
			server.worldState().LeaveLobby(presence.UIN, presence.SectionID)
		}
		server.liveMu.Unlock()
		if live {
			continue
		}
		server.log(logEvent{
			Level: "warn", Event: "stale_lobby_presence_pruned",
			AccountID: fmt.Sprint(presence.UIN), Result: fmt.Sprintf("section_%d", presence.SectionID),
		})
	}
}

func (server *Server) roomListEntries(session *connectionSession) ([]game.RoomListEntry, error) {
	snapshot, err := server.lobbySnapshot(session)
	if err != nil {
		return nil, err
	}
	rooms := make([]game.RoomListEntry, 0, len(snapshot.Rooms))
	for _, room := range snapshot.Rooms {
		entry, entryErr := roomListEntry(room)
		if entryErr != nil {
			return nil, entryErr
		}
		rooms = append(rooms, entry)
	}
	return rooms, nil
}

func roomListEntry(room lobbystate.RoomSummary) (game.RoomListEntry, error) {
	if room.MapID > math.MaxUint16 {
		return game.RoomListEntry{}, fmt.Errorf("room %d map ID %d exceeds ROOM_INFO uint16", room.RoomID, room.MapID)
	}
	population, err := game.PackRoomPopulation(room.Players, room.MaxPlayers)
	if err != nil {
		return game.RoomListEntry{}, fmt.Errorf("room %d: %w", room.RoomID, err)
	}
	// QQTSection consumes bit 0 as the preparing marker and derives
	// joinable/full from the packed population. A cleared bit renders an
	// in-match disabled card. Bits 1, 2 and 3 are password, free rule and VIP.
	var roomListFlag game.RoomListFlag
	switch room.Phase {
	case lobbystate.RoomPhasePreparing:
		roomListFlag |= game.RoomListFlagPreparing
	case lobbystate.RoomPhaseInMatch, lobbystate.RoomPhaseSettling:
		roomListFlag |= game.RoomListFlagInMatch
	default:
		return game.RoomListEntry{}, fmt.Errorf("room %d has unknown lobby phase %d", room.RoomID, room.Phase)
	}
	if room.HasPassword {
		roomListFlag |= game.RoomListFlagPassword
	}
	if room.UsesFreeRule {
		roomListFlag |= game.RoomListFlagFreeRule
	}
	if room.IsVIP {
		roomListFlag |= game.RoomListFlagVIP
	}
	return game.RoomListEntry{
		Name: roomDisplayNameGBK(room.RoomID, room.Name), RoomID: room.RoomID, RoomFlag: roomListFlag,
		MapID: uint16(room.MapID), NumOfPlayer: population,
		GameType: room.GameType, ContinueID: room.ContinueID,
	}, nil
}

func (server *Server) roomListPage(session *connectionSession, request game.RoomListRequest) ([]game.RoomListEntry, error) {
	id := ""
	if session != nil {
		id = session.connectionID
	}
	timing := server.beginRequestTiming(session, id, "room_list", 4)
	defer timing.finish()
	snapshot, err := server.lobbySnapshot(session)
	if err != nil {
		return nil, err
	}
	rooms := make([]game.RoomListEntry, 0, len(snapshot.Rooms))
	for _, room := range snapshot.Rooms {
		if !roomMatchesListRequest(room, request) {
			continue
		}
		entry, entryErr := roomListEntry(room)
		if entryErr != nil {
			return nil, entryErr
		}
		rooms = append(rooms, entry)
	}
	start := 0
	if request.StartRoomID != 0 {
		for start < len(rooms) && rooms[start].RoomID < request.StartRoomID {
			start++
		}
	}
	if start >= len(rooms) || request.Number == 0 {
		return nil, nil
	}
	limit := int(request.Number)
	if limit > game.RoomListMaximumCount {
		limit = game.RoomListMaximumCount
	}
	end := start + limit
	if end > len(rooms) {
		end = len(rooms)
	}
	timing.returned = end - start
	return append([]game.RoomListEntry(nil), rooms[start:end]...), nil
}

func roomMatchesListRequest(room lobbystate.RoomSummary, request game.RoomListRequest) bool {
	if room.GameType != request.GameType {
		return false
	}
	if request.Operation == game.RoomListOperationRefresh && room.Phase != lobbystate.RoomPhasePreparing {
		return false
	}
	switch request.GameMode {
	case game.RoomListFilterAllRooms:
		return true
	default:
		mode, specific := request.GameMode.CompetitiveMode()
		return specific && room.Phase == lobbystate.RoomPhasePreparing && room.GameMode == mode
	}
}

func (server *Server) findFriendResponse(session *connectionSession, friendUIN uint32) (game.FindFriendResponse, error) {
	snapshot, err := server.lobbySnapshot(session)
	if err != nil {
		return game.FindFriendResponse{}, err
	}
	var presence lobbystate.Presence
	var hasPresence bool
	live := server.primarySessionForUIN(friendUIN)
	online := live != nil
	for index := range snapshot.Players {
		if snapshot.Players[index].UIN != friendUIN {
			continue
		}
		// Preserve the last advertised identity before pruning it. The legacy
		// client deliberately asks FIND_FRIEND about a row that survived its
		// merge-only player-list refresh; an offline response is what invokes
		// the client's native row-removal routine.
		presence = snapshot.Players[index]
		hasPresence = true
		if !server.isLiveLobbyPlayer(session, friendUIN, snapshot.Players[index].SectionID) {
			server.pruneStaleLobbyPlayers(session, []lobbystate.Presence{snapshot.Players[index]})
		}
		break
	}
	profile := server.config.playerProfileForUIN(friendUIN)
	if friendUIN == session.UIN {
		profile = session.Profile
	} else if server.playerStore != nil {
		profile, err = server.playerStore.Load(context.Background(), friendUIN)
		if err != nil {
			return game.FindFriendResponse{}, fmt.Errorf("load friend profile %d: %w", friendUIN, err)
		}
	}
	if hasPresence && (live == nil || presence.SectionID == live.routingSectionID()) {
		profile.PlayerID = presence.PlayerID
		profile.SectionID = presence.SectionID
		if profile.Nickname == "" {
			profile.Nickname = presence.Nickname
		}
	}
	if online {
		profile.GameInfo.RoleID = live.routingRoleID()
		if sectionID := live.routingSectionID(); sectionID != 0 {
			profile.SectionID = sectionID
		}
		if playerID := uint16(live.livePlayerID.Load()); playerID != 0 {
			profile.PlayerID = playerID
		}
	}
	profile, _, err = server.projectProfileEquipment(context.Background(), friendUIN, profile)
	if err != nil {
		return game.FindFriendResponse{}, fmt.Errorf("project friend profile %d equipment: %w", friendUIN, err)
	}
	profile, err = server.effectivePublicProfile(context.Background(), friendUIN, profile, time.Now())
	if err != nil {
		return game.FindFriendResponse{}, fmt.Errorf("project friend profile %d temporary identity: %w", friendUIN, err)
	}
	roomName := ""
	roomID := uint16(0)
	// RoomID alone is not enough: the original profile formatter prints the
	// room line only for status 2/3, and prints "online" for status 1.
	status := game.FindFriendStatusOffline
	if online {
		status = game.FindFriendStatusOnline
		if membership, room, valid := server.confirmedPlayerRoom(live); valid {
			roomID, roomName = membership.RoomID, room.Properties.Name
			profile.PlayerID, profile.SectionID = membership.PlayerID, membership.SectionID
			status = game.FindFriendStatusInRoom
			if room.Phase == roomstate.PhaseInMatch || room.Phase == roomstate.PhaseSettling {
				status = game.FindFriendStatusInGame
			}
		}
	}
	return findFriendResponseProjection(friendUIN, profile, status, roomID, roomName), nil
}

func findFriendResponseProjection(friendUIN uint32, profile game.PlayerProfile, status game.FindFriendStatus, roomID uint16, roomName string) game.FindFriendResponse {
	normalized := profile.ToClientLoginConfig()
	return game.FindFriendResponse{
		FriendUIN: friendUIN, PlayerName: profile.Nickname, PlayerID: profile.PlayerID,
		Gender: profile.Gender, IconID: profile.IconID, Identity: profile.Identity,
		ServerID: localLobbyServerID, DialogID: localLobbyDialogID,
		SectionID: profile.SectionID, RoomID: roomID, RoomName: roomDisplayNameGBK(roomID, roomName),
		Status: status, GameInfo: normalized.GameInfo,
		Items: normalized.Items, KinIndex: profile.KinIndex, KinName: profile.KinName,
		KinFlagID: game.KinFlagIDForWire(profile.KinIndex, profile.KinFlagID), Honor: profile.Honor,
		PatternPoints: append([]game.PatternPoint(nil), profile.PatternPoints...),
	}
}

// isLiveLobbyPlayer keeps protocol-independent lobby state honest at its
// network boundary. A nil live-session map is accepted only by focused state
// tests; every production Server created by New has the map initialized.
func (server *Server) isLiveLobbyPlayer(_ *connectionSession, uin uint32, sectionID uint16) bool {
	if uin == 0 || sectionID == 0 {
		return false
	}
	server.liveMu.RLock()
	live := server.isLiveLobbyPlayerLocked(uin, sectionID)
	server.liveMu.RUnlock()
	return live
}

// isLiveLobbyPlayerLocked must be called with liveMu held. Keeping the
// compare and stale-presence deletion under the same ownership lock prevents
// an old list snapshot from deleting a newly claimed login.
func (server *Server) isLiveLobbyPlayerLocked(uin uint32, sectionID uint16) bool {
	if server.liveSessions == nil {
		return true
	}
	for _, active := range server.liveSessions {
		// Auxiliary shop sessions never publish liveUIN. Routing identity is an
		// immutable/atomic projection, so two simultaneous player-list requests
		// cannot cross-lock their connection actors.
		if active != nil && active.liveUIN.Load() == uin && active.routingSectionID() == sectionID {
			return true
		}
	}
	return false
}
