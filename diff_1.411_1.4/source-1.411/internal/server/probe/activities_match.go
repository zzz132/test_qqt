package probe

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/game/petegg"
	"qqtang/internal/protocol/game"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	errActivityPickupNotLanded = errors.New("活动道具尚未在你的客户端确认落地，请稍后重试。")
	errActivityPickupPending   = errors.New("活动道具拾取尚未确认，请稍后重试。")
	errActivityPickupDestroyed = fmt.Errorf("活动道具已被炸毁：%w", activities.ErrPickupClaimed)
)

type activitySceneKey struct {
	ItemID   uint32
	Row, Col byte
}
type activitySceneItem struct {
	EggReward               petegg.Reward
	ConfigID, Source, Token string
	Item                    game.GameItem
	ClaimedBy               uint32
	Destroyed               bool
	DispatchTime            uint32
	NotBefore               time.Time
	Landed                  map[uint32]bool
	Candidates              map[uint16]activityPickupCandidate
}
type activityPosition struct {
	X, Y, EndX, EndY uint16
	Time             uint32
	Sequence         uint16
	ObservedAt       time.Time
}
type activityRound struct {
	petEggPlans      map[uint16]uint16
	adventurePetEggs bool
	nativePetEggUsed map[string]uint32
	petEggClaims     map[uint32]string // keyed by account for the entire match, across adventure stages
	mu               sync.Mutex
	capNotices       pickupNoticeLimiter
	pickupFailures   pickupNoticeLimiter
	blastWaves       map[uint16]byte
	petSnapshots     []matchPetSnapshot
	battle           *match.CompetitiveBattle
	adventure        *match.AdventureBattle
	adventureRoute   activities.AdventureRouteInfo
	matchID          uint32
	stageID          uint32
	roomID           uint16
	nonce            string
	started          bool
	rolled           map[string]bool
	humans           map[uint16]uint32
	positions        map[uint16]activityPosition
	items            map[activitySceneKey]*activitySceneItem
	occupied         map[[2]byte]bool
	nativeCellItems  map[[2]byte]map[uint32]uint32
	lastDispatchTime uint32
}

func newActivityRound(b *match.CompetitiveBattle) *activityRound {
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		panic("activity round nonce: " + err.Error())
	}
	r := &activityRound{battle: b, matchID: b.GameID(), stageID: b.GameID(), nonce: hex.EncodeToString(token), rolled: map[string]bool{}, humans: map[uint16]uint32{}, positions: map[uint16]activityPosition{}, items: map[activitySceneKey]*activitySceneItem{}, occupied: map[[2]byte]bool{}, nativeCellItems: map[[2]byte]map[uint32]uint32{}}
	for _, p := range b.Participants() {
		if p.Source == match.CompetitiveParticipantHuman && p.UIN != 0 {
			r.humans[p.PlayerID] = p.UIN
		}
	}
	return r
}
func (s *Server) activityRound(gameID uint32) *activityRound {
	v, ok := s.activityRounds.Load(gameID)
	if !ok {
		return nil
	}
	return v.(*activityRound)
}
func activityRandom(n uint32) uint32 {
	if n < 2 {
		return 0
	}
	v, err := rand.Int(rand.Reader, new(big.Int).SetUint64(uint64(n)))
	if err != nil {
		panic("activity random: " + err.Error())
	}
	return uint32(v.Uint64())
}
func activitySceneID(id uint32) bool {
	return moneyreward.IsGroundCoin(id) || id == petegg.SceneID || id <= 65535 && activities.IsBuiltInMaterial(uint16(id)) || id >= 33000 && id <= 33999
}
func (s *Server) startActivityRound(roomID uint16, gameID uint32) {
	r := s.activityRound(gameID)
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return
	}
	r.started = true
	r.roomID = roomID
	r.mu.Unlock()
	if r.adventure != nil {
		return
	}
	if r.battle.Objective() == match.CompetitiveObjectiveBoss || len(r.humans) == 0 {
		return
	}
	players, err := s.players()
	if err != nil {
		return
	}
	cfgs, err := players.ListActivityConfigs(context.Background())
	if err != nil {
		return
	}
	for _, cfg := range cfgs {
		d, ok := cfg.Drop(activities.SourceCompetitive)
		if !ok || !cfg.DropOpen(time.Now()) || !cfg.CarrierSourceEnabled(activities.SourceCompetitive) || len(r.humans) < int(d.MinRealPlayers) {
			continue
		}
		delay := cfg.CarrierSettings().CompetitiveDelaySeconds
		id := cfg.ID
		s.runAfter(time.Duration(delay)*time.Second, func() { s.dropActivity(r, id, activities.SourceCompetitive, 0) })
	}
}
func (s *Server) activityMembers(r *activityRound) []*connectionSession {
	// The room actor owns match transitions. Atomic room/UIN bindings let this
	// check run while the requesting player's dispatcher is already locked.
	state, ok := s.worldState().Room(r.roomID)
	if !ok || state.Snapshot().ActiveGameID != r.matchID {
		return nil
	}
	s.liveMu.RLock()
	defer s.liveMu.RUnlock()
	out := []*connectionSession{}
	seen := map[uint32]bool{}
	for _, session := range s.liveSessions {
		uin := session.liveUIN.Load()
		if uin == 0 || seen[uin] || session.liveRoomID.Load() != uint32(r.roomID) {
			continue
		}
		if r.humans[session.routingPlayerID()] != uin {
			continue
		}
		seen[uin] = true
		out = append(out, session)
	}
	return out
}
func (s *Server) dropBossActivity(roomID uint16, gameID uint32, death game.PlayerDeathEvent) {
	r := s.activityRound(gameID)
	if r == nil || r.adventure != nil || r.roomID != roomID || r.battle.Objective() != match.CompetitiveObjectiveBoss {
		return
	}
	r.mu.Lock()
	for _, item := range death.Items {
		r.reserveNativeDrop(item, 0)
	}
	r.mu.Unlock()
	players, err := s.players()
	if err != nil {
		return
	}
	cfgs, err := players.ListActivityConfigs(context.Background())
	if err != nil {
		return
	}
	for _, cfg := range cfgs {
		for _, source := range cfg.BossSourcesForMap(r.battle.BossID(), r.mapID()) {
			s.dropActivity(r, cfg.ID, source, death.PlayerID)
		}
	}
}
func (s *Server) dropActivity(r *activityRound, id, source string, bossID uint16) {
	s.dropActivityAt(r, id, source, bossID, time.Now())
}

func (s *Server) dropActivityAt(r *activityRound, id, source string, bossID uint16, at time.Time) {
	if s.activityRound(r.matchID) != r {
		return
	}
	if r.concluded() {
		if bossID == 0 || r.adventure != nil {
			return
		}
		// A delayed Boss drop must not reopen the scene after normal GAME_OVER.
		if _, collecting := r.battle.BossVictoryGraceSignal(); !collecting {
			return
		}
	}
	r.mu.Lock()
	key := fmt.Sprintf("%d:%s:%s", len(id), id, source)
	if r.rolled[key] {
		r.mu.Unlock()
		return
	}
	r.rolled[key] = true
	r.mu.Unlock()
	players, err := s.players()
	if err != nil {
		return
	}
	cfg, err := players.GetActivityConfig(context.Background(), id)
	ground := bossID != 0 && cfg.BossDrops != nil && cfg.BossDrops.Ground
	if err != nil || !cfg.DropOpen(at) || !ground && !cfg.CarrierSourceEnabled(source) {
		return
	}
	d, ok := cfg.Drop(source)
	if r.adventure != nil {
		d, ok = cfg.AdventureDrop(r.adventureRoute.ID, source)
	}
	if !ok || d.MapID != 0 && d.MapID != r.mapID() || !(activities.IsBuiltInMaterial(d.ItemID) || s.activityContent != nil && s.activityContent.IsMaterial(d.ItemID)) {
		return
	}
	quantity := int(d.QuantityAt(at))
	if quantity == 0 {
		return
	}
	// Competitive duration comes from the server clock, frozen at victory.
	// Never use death.ClientTime; delayed delivery cannot turn a short kill eligible.
	if r.battle != nil && !d.AllowsElapsedMilliseconds(r.battle.ElapsedMilliseconds()) {
		return
	}
	members := s.activityMembers(r)
	if len(r.humans) < int(d.MinRealPlayers) || len(members) < int(d.MinRealPlayers) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.syncStageLocked()
	if r.adventure != nil && d.ItemID == activities.StarfleeceStarID {
		// Each connected surviving original human gets an independent roll.
		// The resulting objects remain shared; the round/source key above
		// still makes the entire award idempotent.
		eligible := 0
		for _, member := range members {
			if r.canCollect(member.routingPlayerID(), member.liveUIN.Load()) {
				eligible++
			}
		}
		quantity = adventureStarDropQuantity(eligible, d.ChanceBPS, quantity, activityRandom)
		if quantity == 0 {
			return
		}
	} else if activityRandom(10000) >= d.ChanceBPS {
		return
	}
	if s.mapCatalog == nil {
		return
	}
	field, candidates, ok := s.mapCatalog.ActivityGeometry(r.mapID())
	if !ok {
		return
	}
	cells := shuffledCompetitiveCells(candidates, activityRandom(^uint32(0)))
	if r.adventure != nil {
		// Concentrate final loot around the surviving party. Randomly spreading
		// it across a 40x40 route would put it far from the party at completion.
		distance := func(cell mapdata.CompetitiveCell) int {
			best := int(^uint(0) >> 1)
			for id, p := range r.positions {
				if !r.canCollect(id, r.humans[id]) {
					continue
				}
				dx, dy := int(cell.Col)*40+20-int(p.X), int(cell.Row)*40+20-int(p.Y)
				if d := dx*dx + dy*dy; d < best {
					best = d
				}
			}
			return best
		}
		sort.SliceStable(cells, func(i, j int) bool { return distance(cells[i]) < distance(cells[j]) })
	}
	items := make([]game.GameItem, 0, quantity)
	var shared []game.GameItem
	protected := make(map[[2]byte]bool, len(r.items))
	for key, item := range r.items {
		if item.ClaimedBy == 0 && !item.Destroyed {
			protected[[2]byte{key.Row, key.Col}] = true
		}
	}
	timeMS := r.elapsed()
	for _, cell := range cells {
		// Do not reuse an activity identity within a stage: late native FADs
		// identify an item by ID/cell, not by its carrier's dispatch instance.
		if r.items[activitySceneKey{uint32(d.ItemID), cell.Row, cell.Col}] != nil {
			continue
		}
		if c, valid := field.Cell(int(cell.Row), int(cell.Col)); !valid || c.Collision != mapdata.CompetitiveCellOpen || c.MapElementOccupied {
			continue
		}
		item := game.GameItem{ItemID: uint32(d.ItemID), Row: cell.Row, Col: cell.Col}
		key := [2]byte{cell.Row, cell.Col}
		if protected[key] {
			continue
		}
		if r.occupied[key] {
			if r.canStackActivity(key, timeMS) {
				shared = append(shared, item)
			}
			continue
		}
		items = append(items, item)
		if len(items) == quantity {
			break
		}
	}
	items = append(items, shared[:min(len(shared), quantity-len(items))]...)
	if len(items) == 0 {
		return
	}
	if timeMS <= r.lastDispatchTime {
		timeMS = r.lastDispatchTime + 1
	}
	r.lastDispatchTime = timeMS
	var body []byte
	var schema uint16
	body, err = (game.DispatchItemData{Time: timeMS, Items: items}).MarshalNetworkBinary()
	schema = game.NotifyDispatchItem
	if err != nil {
		return
	}
	parts := []string{}
	for i, item := range items {
		cell := activitySceneKey{item.ItemID, item.Row, item.Col}
		r.items[cell] = &activitySceneItem{ConfigID: id, Source: source, Token: fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", r.nonce, key, i)))), Item: item, DispatchTime: timeMS, NotBefore: time.Now().Add(400 * time.Millisecond), Landed: map[uint32]bool{}}
		r.occupied[[2]byte{item.Row, item.Col}] = true
		parts = append(parts, fmt.Sprintf("%d,%d,%d", item.ItemID, item.Row, item.Col))
	}
	flight := "short"
	if source == activities.SourceCompetitive {
		flight = "long"
	}
	authorization := fmt.Sprintf("QQTACTDROP3|%d|%d|%s|%s", r.wireID(), timeMS, flight, strings.Join(parts, ";"))
	if ground {
		authorization = fmt.Sprintf("QQTACTDROP2|%d|%d|%s", r.wireID(), timeMS, strings.Join(parts, ";"))
	}
	// Same TCP sender queues the authorization before its matching scene batch.
	for _, member := range members {
		template := member.packetTemplate()
		if len(template) == 0 {
			continue
		}
		notice, e := game.BuildLocalRawSectionChatNotification(template, authorization)
		if e != nil {
			continue
		}
		packet, e := game.BuildLocalGameEventPushForRecipient(template, r.roomID, s.nextGameDataSequence(), schema, body)
		if e != nil {
			continue
		}
		s.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, notice, "qqt_activity_drop_authority")
		s.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, packet, "qqt_activity_drop")
	}
}

// commitActivityPickup is called only after the current native arbitrator has
// confirmed a server-routed candidate. Never expose it as a client command.
func (s *Server) commitActivityPickup(r *activityRound, session *connectionSession, candidate activityPickupCandidate, wire uint32, at time.Time) (_ []uint16, pickupErr error) {
	e := candidate.Event
	uin := r.humans[e.PlayerID]
	defer func() {
		if pickupErr != nil {
			s.notifyActivityPickupFailureInRound(session, r, pickupErr, at, "native_confirm")
		}
	}()
	if session == nil || uin == 0 || session.liveUIN.Load() != uin || session.liveRoomID.Load() != uint32(r.roomID) ||
		session.routingPlayerID() != e.PlayerID || r.wireID() != wire || !r.canCollectItem(e.PlayerID, uin, e.ItemID) {
		return nil, activities.ErrInvalid
	}
	if s.mapCatalog == nil {
		return nil, activities.ErrInvalid
	}
	field, _, validMap := s.mapCatalog.ActivityGeometry(r.mapID())
	if !validMap || uint32(e.PosX) >= uint32(field.Width)*40 || uint32(e.PosY) >= uint32(field.Height)*40 {
		return nil, activities.ErrInvalid
	}
	members := s.activityMembers(r)
	r.mu.Lock()
	defer r.mu.Unlock()
	key := activitySceneKey{e.ItemID, byte(e.PosY / 40), byte(e.PosX / 40)}
	item := r.items[key]
	if item == nil || item.DispatchTime != candidate.Instance {
		return nil, activities.ErrPickupClaimed
	}
	if item.Destroyed {
		return nil, errActivityPickupDestroyed
	}
	if item.ClaimedBy != 0 && item.ClaimedBy != uin {
		return nil, activities.ErrPickupClaimed
	}
	// Only the collector must have observed this authorized batch landing.
	// A stalled peer must not prevent another player's confirmed pickup.
	if at.Before(item.NotBefore) || !item.Landed[uin] {
		return nil, errActivityPickupNotLanded
	}
	// All three payment branches below are room-match rewards. Hold this game's
	// shared settlement gate until their transaction returns, so a concurrent
	// commit/abandon cannot land between the eligibility check and the write.
	// Only an unclaimed game is open; a claimed or terminal game denies every
	// new activity reward, including pet eggs and ground coins.
	settlementGate, gateErr := s.beginRoomSettlementRead(r.matchID, nil)
	if gateErr != nil {
		return nil, gateErr
	}
	defer releaseRoomSettlementRead(settlementGate)
	if r.isPetEggItem(item.Item.ItemID) {
		return s.commitPetEggLocked(r, session, item, e, members)
	}
	if moneyreward.IsGroundCoin(item.Item.ItemID) {
		return s.commitAdventureCoinLocked(r, session, item, e, members, at)
	}
	// Collision/action eligibility was decided by the native game. Solo play
	// need not produce a peer movement packet before this durable transaction.
	players, err := s.players()
	if err != nil {
		return nil, err
	}
	cfg, err := players.GetActivityConfig(context.Background(), item.ConfigID)
	if err != nil {
		return nil, err
	}
	d, ok := cfg.Drop(item.Source)
	if !ok || d.MapID != 0 && d.MapID != r.mapID() || uint32(d.ItemID) != item.Item.ItemID {
		return nil, activities.ErrInvalid
	}
	// Presence is gated at generation; later departures do not destroy an item
	// already earned by the room. The recipient must still be present and alive.
	found := false
	for _, member := range members {
		if member == session {
			found = true
		}
	}
	if !found {
		return nil, activities.ErrInvalid
	}
	req := activities.Request{ActivityID: item.ConfigID, RequestID: candidate.RequestID, Action: "pickup", Quantity: 1, Source: item.Source, PickupID: item.Token, ConfigRevision: cfg.Revision, ExpectedItemID: d.ItemID}
	err = players.CommitSceneActivityPickup(context.Background(), uin, req, at)
	if err != nil {
		if errors.Is(err, activities.ErrDailyLimit) {
			kind := s.activityItemName(d.ItemID)
			if d.ItemID == 32005 && kind == "物品32005" {
				kind = "万圣节糖果"
			} else if d.ItemID == 32006 && kind == "物品32006" {
				kind = "万圣南瓜礼盒"
			}
			s.notifyActivityNativeCap(r, uin, candidate.Nickname, kind, at)
		}
		return nil, err
	}
	item.ClaimedBy = uin
	r.releaseActivityCell([2]byte{key.Row, key.Col})
	// The collector consumes the invalidation under its own dispatcher lock.
	// The mailbox reloads the durable profile and does not need a snapshot here.
	session.pendingProfile.CompareAndSwap(nil, &game.PlayerProfile{})
	body, err := (game.PlayerItemEvent{PlayerID: e.PlayerID, ClientTime: e.ClientTime, ItemID: item.Item.ItemID, PosX: uint16(key.Col)*40 + 20, PosY: uint16(key.Row)*40 + 20}).MarshalNetworkBinary()
	if err != nil {
		return nil, err
	}
	for _, member := range members {
		template := member.packetTemplate()
		packet, e := game.BuildLocalGameEventPushForRecipient(template, r.roomID, s.nextGameDataSequence(), game.NotifyPlayerGetItem, body)
		if e == nil {
			s.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, packet, "qqt_activity_pickup")
		}
	}
	return []uint16{d.ItemID}, nil
}

func (s *Server) recordActivityLanding(session *connectionSession, args []string, at time.Time) error {
	if session == nil {
		return activities.ErrInvalid
	}
	var receipt [5]uint64
	var rejectReason string
	reject := func(reason string) error {
		rejectReason = reason
		return activities.ErrInvalid
	}
	defer func() {
		if rejectReason == "" || !session.activityLandingRejects.allow(rejectReason, at) {
			return
		}
		s.log(logEvent{
			Level: "warn", Event: "activity_landing_rejected", RejectReason: rejectReason,
			ConnectionID: session.connectionID, AccountID: fmt.Sprint(session.UIN),
			RoomID: fmt.Sprint(session.RoomID), GameID: session.CurrentGameID,
			Result: fmt.Sprintf("stage_%d_item_%d_row_%d_col_%d_dispatch_%d",
				receipt[0], receipt[1], receipt[2], receipt[3], receipt[4]),
		})
	}()

	if len(args) != len(receipt) {
		return reject("invalid_shape")
	}
	for i, arg := range args {
		value, err := strconv.ParseUint(arg, 10, 32)
		if err != nil {
			return reject("invalid_field")
		}
		receipt[i] = value
	}
	stage, itemID, row, col, dispatch := receipt[0], receipt[1], receipt[2], receipt[3], receipt[4]
	if stage == 0 || stage != uint64(session.gameplayGameID()) {
		return reject("stage_mismatch")
	}
	if itemID > 65535 || row > 255 || col > 255 {
		return reject("item_or_cell_out_of_range")
	}
	r := s.activityRound(session.CurrentGameID)
	if r == nil {
		return reject("round_missing")
	}
	if r.roomID != session.RoomID {
		return reject("room_mismatch")
	}
	if r.humans[session.Profile.PlayerID] != session.UIN {
		return reject("not_participant")
	}
	present := false
	for _, member := range s.activityMembers(r) {
		if member == session {
			present = true
			break
		}
	}
	if !present {
		return reject("not_present")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stageID != uint32(stage) || r.wireID() != uint32(stage) {
		return reject("round_stage_mismatch")
	}
	item := r.items[activitySceneKey{uint32(itemID), byte(row), byte(col)}]
	if item == nil {
		return reject("item_missing")
	}
	if item.Destroyed {
		return reject("item_destroyed")
	}
	if item.DispatchTime != uint32(dispatch) {
		return reject("dispatch_mismatch")
	}
	// Retain a verified early receipt. Both pickup hops still enforce NotBefore.
	item.Landed[session.UIN] = true
	return nil
}

func (s *Server) initializeActivitySpawnPositions(data game.GameBeginData, m mapdata.CompetitiveMap, free bool) {
	r := s.activityRound(data.GameID)
	if r == nil {
		return
	}
	players := make([]battleengine.Participant, len(data.Players))
	for i, p := range data.Players {
		players[i] = battleengine.Participant{PlayerID: p.PlayerID, TeamID: p.TeamID}
	}
	cells := func(in []mapdata.CompetitiveCell) []battleengine.Cell {
		out := make([]battleengine.Cell, len(in))
		for i, c := range in {
			out[i] = battleengine.Cell{Row: int16(c.Row), Col: int16(c.Col)}
		}
		return out
	}
	// Cooperative BOSS uses the native free player initializer (rule-1
	// 0x5F49DD -> 0x5B653F), not the equal-camp initializer. A map such as
	// mine11 still has both A/B vectors; interpreting them as opposed teams
	// silently left every human without an initial pickup position.
	mode := battleengine.NativeSpawnModeForMap(m, free)
	if r.battle != nil && r.battle.Objective() == match.CompetitiveObjectiveBoss {
		mode = battleengine.NativeSpawnFree
	}
	spawned := players
	if points := data.SeatSpawns(); points != nil {
		groups := [2][]mapdata.CompetitiveCell{m.SpawnGroupA, m.SpawnGroupB}
		for i, point := range points {
			index := point - 1
			cell := groups[index/8][index%8]
			spawned[i].Spawn = battleengine.Cell{Row: int16(cell.Row), Col: int16(cell.Col)}
		}
	} else {
		var err error
		spawned, err = battleengine.PlaceNativeSpawns(data.SpawnSeed, mode, cells(m.SpawnGroupA), cells(m.SpawnGroupB), players)
		if err != nil {
			return
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range spawned {
		if r.humans[p.PlayerID] == 0 {
			continue
		}
		x, y := uint16(p.Spawn.Col)*40+20, uint16(p.Spawn.Row)*40+20
		r.positions[p.PlayerID] = activityPosition{X: x, Y: y, EndX: x, EndY: y}
	}
}

func (s *Server) startActivityCleanup() {
	if s.playerStore == nil {
		return
	}
	s.runBackground(func() {
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-s.done:
				return
			case <-timer.C:
				players, err := s.players()
				if err == nil {
					var cleaned activities.CleanupResult
					cleaned, err = players.CleanupExpiredActivities(context.Background(), time.Now())
					if err == nil && len(cleaned.Accounts) > 0 {
						for _, uin := range cleaned.Accounts {
							s.refreshActivityInventory(uin, cleaned.ItemIDs)
						}
					}
				}
				if err != nil {
					s.log(logEvent{Level: "error", Event: "activity_cleanup_failed", ErrorContext: err.Error()})
				}
				timer.Reset(time.Second)
			}
		}
	})
}
