package probe

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/game/petegg"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

var errPetEggAlreadyCollected = errors.New("pet egg already collected in this match")

func (s *Server) roomSupportsPetEggs(snapshot roomstate.Snapshot) bool {
	ready := make(map[uint16]bool, len(snapshot.Members))
	for _, peer := range s.liveRoomRoutingSessions(snapshot.RoomID) {
		if !peer.auxiliary && !peer.transportClosed.Load() && !peer.moderationKicked.Load() && peer.petEggsReady.Load() {
			ready[peer.routingPlayerID()] = true
		}
	}
	for _, member := range snapshot.Members {
		if !ready[member.PlayerID] {
			return false
		}
	}
	return len(snapshot.Members) > 0
}

func (r *activityRound) isPetEggItem(id uint32) bool {
	return id == petegg.SceneID || r.adventurePetEggs && petegg.IsCard(id)
}

// Transfer the selected card from the native inventory to a single egg plan.
func prepareBossPetEggs(data *game.CreateNPCBoss) map[uint16]uint16 {
	plans := map[uint16]uint16{}
	if data == nil {
		return plans
	}
	for i := range data.Bosses {
		boss := &data.Bosses[i]
		index, count := -1, 0
		for j, item := range boss.OutfitItems {
			if petegg.IsCard(item.ItemID) {
				index = j
				count += int(item.ItemCount)
			}
		}
		if count != 1 || index < 0 {
			continue
		}
		plans[boss.BossID] = uint16(boss.OutfitItems[index].ItemID)
		boss.OutfitItems = append(boss.OutfitItems[:index:index], boss.OutfitItems[index+1:]...)
	}
	return plans
}

func (s *Server) dropBossPetEggs(r *activityRound, death game.PlayerDeathEvent, princeLoot ...game.GameItem) {
	if r.adventure != nil {
		return
	}
	r.mu.Lock()
	card := r.petEggPlans[death.PlayerID]
	r.mu.Unlock()
	if card == 0 {
		return
	}
	s.dropPetEggBatch(r, petEggBatchRequest{key: fmt.Sprintf("pet-eggs:%d", death.PlayerID), wireID: r.wireID(), card: card, x: death.PosX, y: death.PosY, princeLoot: princeLoot})
}

type petEggBatchRequest struct {
	key    string
	wireID uint32
	card   uint16
	x, y   uint16
	// The adventure primary already exists in the native scene. Register it
	// for the same server pickup flow and create only its N-1 companions.
	nativePet    bool
	nativeBudget string
	nativeLimit  uint32
	occupied     []game.GameItem
	princeLoot   []game.GameItem
}

func (s *Server) dropPetEggBatch(r *activityRound, request petEggBatchRequest) bool {
	if s.activityRound(r.matchID) != r || request.wireID != r.wireID() {
		return false
	}
	if r.adventure != nil {
		if !r.adventurePetEggs || r.adventure.ReplaySnapshot().Concluded {
			return false
		}
	} else if r.concluded() {
		if _, collecting := r.battle.BossVictoryGraceSignal(); !collecting {
			return false
		}
	}
	members := s.activityMembers(r)
	if r.adventure != nil {
		present := members[:0]
		for _, member := range members {
			if r.adventure.HasParticipant(member.routingPlayerID()) {
				present = append(present, member)
			}
		}
		members = present
	}
	if len(members) == 0 || s.mapCatalog == nil {
		return false
	}
	field, cells, ok := s.mapCatalog.ActivityGeometry(r.mapID())
	if !ok {
		return false
	}
	if request.nativePet && (uint32(request.x) >= uint32(field.Width)*40 || uint32(request.y) >= uint32(field.Height)*40) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if request.wireID != r.wireID() {
		return false
	}
	r.syncStageLocked()
	if r.rolled[request.key] || request.nativePet && r.nativePetEggUsed[request.nativeBudget] >= request.nativeLimit {
		return false
	}
	count := len(members)
	primary := game.GameItem{ItemID: uint32(request.card), Row: byte(request.y / 40), Col: byte(request.x / 40)}
	if request.nativePet {
		if old := r.items[activitySceneKey{primary.ItemID, primary.Row, primary.Col}]; old != nil && old.ClaimedBy == 0 {
			return false
		}
		count--
	}
	for _, item := range request.occupied {
		r.reserveNativeDrop(item, 0)
	}
	princeCells := make(map[[2]byte]bool, len(request.princeLoot))
	for _, item := range request.princeLoot {
		cell := [2]byte{item.Row, item.Col}
		if authoreditems.IsTigerArmor(item.ItemID) {
			// Keep the original equipment placeholders available for the
			// native placement request following this batch.
			princeCells[cell] = false
			continue
		}
		reward, known := sceneelement.NativeReward(sceneelement.ID(item.ItemID))
		princeCells[cell] = !r.occupied[cell] && known &&
			(reward.Kind == sceneelement.RewardCompetitiveExperience || reward.Kind == sceneelement.RewardMatchSugar)
		r.reserveNativeDrop(item, 0)
	}
	cells = shuffledCompetitiveCells(cells, activityRandom(^uint32(0)))
	distance := func(row, col byte) int {
		dx, dy := int(col)*40+20-int(request.x), int(row)*40+20-int(request.y)
		return dx*dx + dy*dy
	}
	sort.SliceStable(cells, func(i, j int) bool {
		return distance(cells[i].Row, cells[i].Col) < distance(cells[j].Row, cells[j].Col)
	})
	items := []game.GameItem{}
	var shared []game.GameItem
	for _, cell := range cells {
		if len(items) == count {
			break
		}
		if egg := r.items[activitySceneKey{petegg.SceneID, cell.Row, cell.Col}]; egg != nil && egg.ClaimedBy == 0 {
			continue
		}
		c, valid := field.Cell(int(cell.Row), int(cell.Col))
		if !valid || c.Collision != mapdata.CompetitiveCellOpen || c.MapElementOccupied {
			continue
		}
		item := game.GameItem{ItemID: petegg.SceneID, Row: cell.Row, Col: cell.Col}
		key := [2]byte{cell.Row, cell.Col}
		if share, prince := princeCells[key]; prince {
			if share {
				shared = append(shared, item)
			}
			continue
		}
		if r.occupied[key] {
			shared = append(shared, item)
		} else {
			items = append(items, item)
		}
	}
	// Prefer open, empty cells. The native cell object list can also hold
	// an egg alongside another drop when the arena is crowded. Prince
	// equipment placeholders were excluded above.
	items = append(items, shared[:min(len(shared), count-len(items))]...)
	if len(items) != count {
		return false
	}
	stamp := r.elapsed()
	if stamp <= r.lastDispatchTime {
		stamp = r.lastDispatchTime + 1
	}
	var body []byte
	if len(items) > 0 {
		var err error
		body, err = (game.DispatchItemData{Time: stamp, Items: items}).MarshalNetworkBinary()
		if err != nil {
			return false
		}
	}
	r.lastDispatchTime = stamp
	r.rolled[request.key] = true
	if request.nativePet {
		if r.nativePetEggUsed == nil {
			r.nativePetEggUsed = map[string]uint32{}
		}
		r.nativePetEggUsed[request.nativeBudget]++
	}
	petIndex := -1
	if !request.nativePet {
		petIndex = int(activityRandom(uint32(count)))
	}
	readyAt := time.Now().Add(400 * time.Millisecond)
	register := func(i int, item game.GameItem, reward petegg.Reward) {
		token := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", r.nonce, request.key, i))))
		r.items[activitySceneKey{item.ItemID, item.Row, item.Col}] = &activitySceneItem{Token: token, Item: item, DispatchTime: stamp, NotBefore: readyAt, Landed: map[uint32]bool{}, EggReward: reward}
		r.occupied[[2]byte{item.Row, item.Col}] = true
	}
	if request.nativePet {
		register(-1, primary, petegg.Reward{ItemID: request.card, Quantity: 1})
	}
	parts := make([]string, 0, len(items))
	for i, item := range items {
		reward := petegg.Supplement(activityRandom(100))
		if i == petIndex {
			reward = petegg.Reward{ItemID: request.card, Quantity: 1}
		}
		register(i, item, reward)
		parts = append(parts, fmt.Sprintf("%d,%d,%d", item.ItemID, item.Row, item.Col))
	}
	authorization := fmt.Sprintf("QQTACTDROP2|%d|%d|%s", r.wireID(), stamp, strings.Join(parts, ";"))
	for _, member := range members {
		template := member.packetTemplate()
		if len(template) == 0 {
			continue
		}
		if request.nativePet {
			nativeAuth := fmt.Sprintf("QQTACTDROP4|%d|%d|%d,%d,%d", request.wireID, stamp, primary.ItemID, primary.Row, primary.Col)
			if wire, err := game.BuildLocalRawSectionChatNotification(template, nativeAuth); err == nil {
				s.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, wire, "qqt_pet_egg_native_authority")
			}
		}
		if len(body) == 0 {
			continue
		}
		notice, e := game.BuildLocalRawSectionChatNotification(template, authorization)
		if e != nil {
			continue
		}
		packet, e := game.BuildLocalGameEventPushForRecipient(template, r.roomID, s.nextGameDataSequence(), game.NotifyDispatchItem, body)
		if e != nil {
			continue
		}
		s.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, notice, "qqt_pet_egg_authority")
		s.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, packet, "qqt_pet_egg_drop")
	}
	return true
}

// Caller holds r.mu after the authenticated native confirmation and landing.
func (s *Server) commitPetEggLocked(r *activityRound, session *connectionSession, item *activitySceneItem, event game.PlayerItemEvent, members []*connectionSession) ([]uint16, error) {
	uin := session.liveUIN.Load()
	if uin == 0 || (item.ClaimedBy != 0 && item.ClaimedBy != uin) {
		return nil, activities.ErrPickupClaimed
	}
	if prior := r.petEggClaims[uin]; prior != "" && prior != item.Token {
		return nil, errPetEggAlreadyCollected
	}
	present := false
	for _, m := range members {
		if m == session {
			present = true
		}
	}
	if !present || !s.matchRewardAvailability(r.matchID, event.PlayerID).Allows(time.Now()) {
		return nil, activities.ErrInvalid
	}
	players, err := s.players()
	if err != nil {
		return nil, err
	}
	profile, err := players.ClaimPetEgg(context.Background(), uin, item.Token, item.EggReward)
	if err != nil {
		return nil, err
	}
	fresh := item.ClaimedBy == 0
	if r.petEggClaims == nil {
		r.petEggClaims = make(map[uint32]string)
	}
	r.petEggClaims[uin] = item.Token
	item.ClaimedBy = uin
	r.releaseActivityCell([2]byte{item.Item.Row, item.Item.Col})
	s.syncPrimarySessionProfile(nil, uin, profile)
	s.sendActivityNativeEvent(members, r.roomID, game.NotifyPlayerGetItem, event, "qqt_pet_egg_pickup")
	if fresh {
		if r.adventure != nil && petegg.IsCard(item.Item.ItemID) {
			if _, err := r.adventure.RecordClaimedPetCardPickup(match.AdventureItemPickup{
				PlayerID: event.PlayerID, ClientTime: event.ClientTime, ItemID: event.ItemID, PosX: event.PosX, PosY: event.PosY,
			}, s.config.AdventureRewards.ItemPickupScore); err != nil {
				s.log(logEvent{Level: "warn", Event: "adventure_pet_egg_pickup_statistics_failed", GameID: r.matchID, ErrorContext: err.Error()})
			}
		}
		s.sendPetEggContents(session, event.PlayerID, item.EggReward)
	}
	if item.EggReward.ItemID == 0 {
		return nil, nil
	}
	return []uint16{item.EggReward.ItemID}, nil
}

func (s *Server) sendPetEggContents(collector *connectionSession, playerID uint16, reward petegg.Reward) {
	message := "打开宠物蛋：空空如也。"
	if reward.ItemID != 0 {
		message = fmt.Sprintf("打开宠物蛋：获得%s×%d。", s.activityItemName(reward.ItemID), reward.Quantity)
	}
	s.sendChatNotifications([]*connectionSession{collector}, "qqt_pet_egg_result", func(template []byte) ([]byte, error) {
		return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: playerID, Content: message})
	})
}

// Native pet cards still settle through the original inventory path. Announce
// the egg contents once when the shared pickup ledger accepts its scene event.
func (s *Server) announceNativePetPickup(gameID uint32, roomID, playerID uint16, itemID uint32) {
	if !petegg.IsCard(itemID) || !s.matchRewardAvailability(gameID, playerID).Allows(time.Now()) {
		return
	}
	for _, member := range s.liveRoomRoutingSessions(roomID) {
		if member.routingPlayerID() == playerID {
			s.sendPetEggContents(member, playerID, petegg.Reward{ItemID: uint16(itemID), Quantity: 1})
			return
		}
	}
}
