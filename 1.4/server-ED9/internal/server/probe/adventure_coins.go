package probe

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
)

// Called once by final-objective acceptance, before the ten-second loot timer.
// Native death inventories are left intact. Private authorization precedes
// each matching scene batch, sharing the durable activity pickup handshake.
func (s *Server) dropAdventureCoins(schedule adventureFinalVictorySchedule) {
	r := s.activityRound(schedule.gameID)
	if r == nil || r.adventure != schedule.battle || r.roomID != schedule.roomID || s.contest(schedule.gameID) != nil || s.contestPlanForRoom(r.roomID) != nil || s.mapCatalog == nil {
		return
	}
	p, ok := r.adventure.MoneyPolicy()
	if !ok || !p.Ground || !p.ValidCoinValue() || p.N == 0 || p.N > moneyreward.MaxGroundN || p.DailyLimit == 0 || p.RoundLimit == 0 {
		return
	}
	m, _, loot := r.adventure.AdventureActivityState()
	if !loot || m != r.adventureRoute.LastMap || r.adventure.ClearTimeViolated() {
		return
	}
	humans, _ := r.adventure.PartyRewardSnapshot()
	count := int(humans * p.N)
	if count == 0 || count > 64 {
		return
	}
	members := s.activityMembers(r)
	if len(members) == 0 {
		return
	}
	field, cells, ok := s.mapCatalog.ActivityGeometry(m)
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.syncStageLocked()
	const trigger = "adventure-final-coins"
	if r.rolled[trigger] {
		return
	}
	occupied := map[[2]byte]bool{}
	for _, item := range schedule.deathItems {
		occupied[[2]byte{item.Row, item.Col}] = true
	}
	cells = shuffledCompetitiveCells(cells, activityRandom(^uint32(0)))
	distance := func(c mapdata.CompetitiveCell) int {
		dx, dy := int(c.Col)*40+20-int(schedule.x), int(c.Row)*40+20-int(schedule.y)
		return dx*dx + dy*dy
	}
	sort.SliceStable(cells, func(i, j int) bool { return distance(cells[i]) < distance(cells[j]) })
	items := []game.GameItem{}
	for _, cell := range cells {
		if r.occupied[[2]byte{cell.Row, cell.Col}] || occupied[[2]byte{cell.Row, cell.Col}] {
			continue
		}
		if c, valid := field.Cell(int(cell.Row), int(cell.Col)); !valid || c.Collision != mapdata.CompetitiveCellOpen || c.MapElementOccupied {
			continue
		}
		items = append(items, game.GameItem{ItemID: p.CoinSceneID(), Row: cell.Row, Col: cell.Col})
		if len(items) == count {
			break
		}
	}
	if len(items) != count {
		s.log(logEvent{Level: "error", Event: "adventure_coin_space_insufficient", GameID: r.matchID, Result: fmt.Sprintf("need_%d_found_%d", count, len(items))})
		return
	}
	r.rolled[trigger] = true
	// Bound both the native 32-item batch and its 500-byte authorization.
	for start := 0; start < len(items); start += 24 {
		batch := items[start:min(start+24, len(items))]
		stamp := r.elapsed()
		if stamp <= r.lastDispatchTime {
			stamp = r.lastDispatchTime + 1
		}
		r.lastDispatchTime = stamp
		body, err := (game.DispatchItemData{Time: stamp, Items: batch}).MarshalNetworkBinary()
		if err != nil {
			return
		}
		parts := []string{}
		for i, item := range batch {
			token := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:coins:%d", r.nonce, start+i))))
			r.items[activitySceneKey{item.ItemID, item.Row, item.Col}] = &activitySceneItem{Token: token, Item: item, DispatchTime: stamp, NotBefore: time.Now().Add(400 * time.Millisecond), Landed: map[uint32]bool{}}
			r.occupied[[2]byte{item.Row, item.Col}] = true
			parts = append(parts, fmt.Sprintf("%d,%d,%d", item.ItemID, item.Row, item.Col))
		}
		auth := fmt.Sprintf("QQTACTDROP2|%d|%d|%s", r.wireID(), stamp, strings.Join(parts, ";"))
		for _, member := range members {
			template := member.packetTemplate()
			if len(template) == 0 {
				continue
			}
			notice, e := game.BuildLocalRawSectionChatNotification(template, auth)
			if e != nil {
				continue
			}
			packet, e := game.BuildLocalGameEventPushForRecipient(template, r.roomID, s.nextGameDataSequence(), game.NotifyDispatchItem, body)
			if e != nil {
				continue
			}
			s.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, notice, "qqt_adventure_coin_authority")
			s.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, packet, "qqt_adventure_coin_drop")
		}
	}
}

// Caller holds the scene ledger lock. Confirmation is from the current native
// arbitrator, after the collector has acknowledged this exact instance landing.
func (s *Server) commitAdventureCoinLocked(r *activityRound, session *connectionSession, item *activitySceneItem, event game.PlayerItemEvent, members []*connectionSession, at time.Time) ([]uint16, error) {
	if r.adventure == nil {
		return nil, fmt.Errorf("adventure coin outside adventure")
	}
	policy, ok := r.adventure.MoneyPolicy()
	if !ok || !policy.Ground || !policy.ValidCoinValue() || item.Item.ItemID != policy.CoinSceneID() {
		return nil, fmt.Errorf("adventure coin policy unavailable")
	}
	found := false
	for _, m := range members {
		if m == session {
			found = true
		}
	}
	if !found {
		return nil, fmt.Errorf("adventure coin collector departed")
	}
	players, err := s.players()
	if err != nil {
		return nil, err
	}
	profile, credit, err := players.ClaimAdventureCoin(context.Background(), session.liveUIN.Load(), item.Token, r.nonce, policy, at)
	if err != nil {
		return nil, err
	}
	fresh := item.ClaimedBy == 0
	item.ClaimedBy = session.liveUIN.Load()
	// Keep the cell reserved until scene teardown so another batch cannot overlap.
	s.syncPrimarySessionProfile(nil, item.ClaimedBy, profile)
	s.sendActivityNativeEvent(members, r.roomID, game.NotifyPlayerGetItem, event, "qqt_adventure_coin_pickup")
	s.scheduleCommittedAdventureBalanceRefresh(item.ClaimedBy)
	if fresh {
		text := fmt.Sprintf("拾取糖币 +%d（今日 %d/%d）", credit.Awarded, credit.DailyTotal, policy.DailyLimit)
		s.sendChatNotifications([]*connectionSession{session}, "qqt_adventure_coin_credit", func(template []byte) ([]byte, error) {
			return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: event.PlayerID, Content: text})
		})
	}
	return nil, nil
}

func (s *Server) writeAdventureCoinSummary(session *connectionSession, roomID uint16, gameID uint32) bool {
	r := s.activityRound(gameID)
	if r == nil || r.adventure == nil || s.playerStore == nil {
		return false
	}
	p, ok := r.adventure.MoneyPolicy()
	if !ok || !p.Ground {
		return false
	}
	n, err := s.playerStore.AdventureCoinTotal(context.Background(), session.UIN, r.nonce)
	if err != nil {
		s.log(logEvent{Level: "error", Event: "adventure_coin_summary_failed", ErrorContext: err.Error()})
		return true
	}
	s.sendChatNotifications([]*connectionSession{session}, "qqt_adventure_coin_summary", func(template []byte) ([]byte, error) {
		return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: session.Profile.PlayerID, Content: fmt.Sprintf("本次探险拾取糖币 +%d（已到账）", n)})
	})
	return true
}
