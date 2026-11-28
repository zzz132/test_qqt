package probe

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"qqtang/internal/game/match"
	"qqtang/internal/server/persistence"
)

// One small state per room, replaced at the actual next GAME_BEGIN. Old jobs
// retain their old state, but cannot claim or deliver into the replacement.
type roomCoinPublication struct {
	mu      sync.Mutex
	work    sync.WaitGroup
	gameID  uint32
	rows    []roomCoinNoticeRow
	sent    map[uint32]bool
	warned  bool
	roster  atomic.Pointer[roomCoinRoster]
	pending atomic.Pointer[roomCoinPending]
}
type roomCoinRoster struct{ rows []match.DirectCoinRecipient }
type roomCoinWeakRecipient struct {
	session   weak.Pointer[connectionSession]
	recipient completedRoomRecipient
}
type roomCoinPending struct{ recipients []roomCoinWeakRecipient }
type roomCoinProof struct {
	nickname string
	credit   *persistence.MoneyCredit
}

func (s *Server) competitiveCoinRosterForSession(session *connectionSession) []match.DirectCoinRecipient {
	if b, err := s.competitiveRewardBattle(session); err == nil {
		return b.DirectCoinRoster()
	}
	return nil
}

func (s *Server) startRoomCoinNotices(roomID uint16, gameID uint32) {
	if existing, ok := s.roomCoinNotices.Load(roomID); ok {
		old := existing.(*roomCoinPublication)
		if old.gameID == gameID {
			return
		}
		old.pending.Store(nil)
		s.roomCoinPendingRooms.Delete(old.gameID)
	}
	s.roomCoinNotices.Store(roomID, &roomCoinPublication{gameID: gameID, sent: make(map[uint32]bool)})
}

func (s *Server) cacheRoomCoinRoster(roomID uint16, gameID uint32, roster []match.DirectCoinRecipient) {
	if len(roster) == 0 {
		return
	}
	v, ok := s.roomCoinNotices.Load(roomID)
	if !ok {
		s.startRoomCoinNotices(roomID, gameID)
		v, _ = s.roomCoinNotices.Load(roomID)
	}
	state := v.(*roomCoinPublication)
	if state.gameID == gameID {
		state.roster.CompareAndSwap(nil, &roomCoinRoster{append([]match.DirectCoinRecipient(nil), roster...)})
	}
}

func (s *Server) publishCachedRoomCoins(roomID uint16, gameID uint32, proof map[uint32]roomCoinProof, targets []*connectionSession) {
	v, ok := s.roomCoinNotices.Load(roomID)
	if !ok {
		return
	}
	state := v.(*roomCoinPublication)
	if state.gameID != gameID {
		return
	}
	roster := state.roster.Load()
	if roster != nil {
		s.publishRoomCoins(roomID, gameID, roster.rows, proof, targets)
	}
}

func (s *Server) retryCommittedRoomCoinProof(gameID uint32, proof map[uint32]roomCoinProof) {
	if len(proof) == 0 {
		return
	}
	roomAny, ok := s.roomCoinPendingRooms.Load(gameID)
	if !ok {
		return
	}
	roomID := roomAny.(uint16)
	v, ok := s.roomCoinNotices.Load(roomID)
	if !ok {
		return
	}
	state := v.(*roomCoinPublication)
	if state.gameID != gameID {
		return
	}
	roster, pending := state.roster.Load(), state.pending.Load()
	if roster == nil || pending == nil {
		return
	}
	var recipients []completedRoomRecipient
	for _, w := range pending.recipients {
		if session := w.session.Value(); session != nil {
			r := w.recipient
			r.session = session
			recipients = append(recipients, r)
		}
	}
	state.work.Add(1)
	if !s.runBackground(func() {
		defer state.work.Done()
		s.deliverRoomCoinsRetry(state, roomID, gameID, roster.rows, proof, recipients)
	}) {
		state.work.Done()
	}
}
func (s *Server) publishCompetitiveRoomCoins(roomID uint16, gameID uint32, b *match.CompetitiveBattle, proof map[uint32]roomCoinProof, targets []*connectionSession) {
	if b != nil {
		s.publishRoomCoins(roomID, gameID, b.DirectCoinRoster(), proof, targets)
	}
}
func (s *Server) publishAdventureRoomCoins(roomID uint16, gameID uint32, b *match.AdventureBattle, proof map[uint32]roomCoinProof, targets []*connectionSession) {
	if b == nil || s.contest(gameID) != nil || s.contestPlanForRoom(roomID) != nil {
		return
	}
	s.publishRoomCoins(roomID, gameID, b.DirectCoinRoster(), proof, targets)
}
func competitiveCoinProof(prepared []preparedCompetitiveRoomSettlement) (map[uint32]roomCoinProof, []*connectionSession) {
	proof := make(map[uint32]roomCoinProof, len(prepared))
	targets := make([]*connectionSession, 0, len(prepared))
	for _, item := range prepared {
		p := roomCoinProof{nickname: item.profile.Nickname}
		if item.moneyReceipt != nil {
			credit := item.moneyReceipt.MoneyCredit
			p.credit = &credit
		}
		proof[item.uin] = p
		targets = append(targets, item.session)
	}
	return proof, targets
}

// Called only after durable commit. Capture transport generations now, then do
// optional receipt/profile reads outside the room actor and session locks.
func (s *Server) publishRoomCoins(roomID uint16, gameID uint32, roster []match.DirectCoinRecipient, proof map[uint32]roomCoinProof, targets []*connectionSession) {
	if len(roster) == 0 || roomID == 0 || gameID == 0 {
		return
	}
	current, exists := s.worldState().Room(roomID)
	if !exists {
		return
	}
	active := current.Snapshot().ActiveGameID
	if active != 0 && active != gameID {
		return
	}
	value, ok := s.roomCoinNotices.Load(roomID)
	if !ok {
		s.startRoomCoinNotices(roomID, gameID)
		value, _ = s.roomCoinNotices.Load(roomID)
	}
	state := value.(*roomCoinPublication)
	if state.gameID != gameID {
		return
	}
	state.roster.CompareAndSwap(nil, &roomCoinRoster{append([]match.DirectCoinRecipient(nil), roster...)})
	eligible := make(map[uint32]uint16, len(roster))
	for _, p := range roster {
		eligible[p.UIN] = p.PlayerID
	}
	recipients := make([]completedRoomRecipient, 0, len(targets))
	for _, session := range targets {
		if session == nil {
			continue
		}
		uin := session.liveUIN.Load()
		id, ok := eligible[uin]
		if !ok || session.liveRoomID.Load() != uint32(roomID) || session.livePlayerID.Load() != uint32(id) || session.spectatingRoomID.Load() != 0 {
			continue
		}
		r := completedRoomRecipient{session: session, uin: uin, playerID: uint32(id), roomID: uint32(roomID), roomEpoch: session.udpRendezvousRoomEpoch.Load()}
		r.extraCurrent = func() bool {
			latest, ok := s.roomCoinNotices.Load(roomID)
			if !ok || latest != state {
				return false
			}
			room, ok := s.worldState().Room(roomID)
			if !ok || room != current {
				return false
			}
			active := room.Snapshot().ActiveGameID
			return active == 0 || active == gameID
		}
		recipients = append(recipients, r)
	}
	weakRecipients := make([]roomCoinWeakRecipient, 0, len(recipients))
	for _, r := range recipients {
		session := r.session
		r.session = nil
		weakRecipients = append(weakRecipients, roomCoinWeakRecipient{weak.Make(session), r})
	}
	state.pending.Store(&roomCoinPending{weakRecipients})
	s.roomCoinPendingRooms.Store(gameID, roomID)
	frozenProof := make(map[uint32]roomCoinProof, len(proof))
	for uin, p := range proof {
		if p.credit != nil {
			c := *p.credit
			p.credit = &c
		}
		frozenProof[uin] = p
	}
	state.work.Add(1)
	if !s.runBackground(func() {
		defer state.work.Done()
		s.deliverRoomCoinsRetry(state, roomID, gameID, roster, frozenProof, recipients)
	}) {
		state.work.Done()
	}
}

func (s *Server) deliverRoomCoinsRetry(state *roomCoinPublication, roomID uint16, gameID uint32, roster []match.DirectCoinRecipient, proof map[uint32]roomCoinProof, recipients []completedRoomRecipient) {
	for attempt := 0; attempt < 3; attempt++ {
		if !s.deliverRoomCoins(state, roomID, gameID, roster, proof, recipients) {
			return
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 50 * time.Millisecond)
		select {
		case <-s.done:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
	state.pending.Store(nil)
	s.roomCoinPendingRooms.Delete(gameID)
}

func (s *Server) deliverRoomCoins(state *roomCoinPublication, roomID uint16, gameID uint32, roster []match.DirectCoinRecipient, proof map[uint32]roomCoinProof, recipients []completedRoomRecipient) bool {
	state.mu.Lock()
	defer state.mu.Unlock()
	latest, ok := s.roomCoinNotices.Load(roomID)
	if !ok || latest != state {
		state.pending.Store(nil)
		s.roomCoinPendingRooms.Delete(gameID)
		return false
	}
	if state.rows == nil {
		players, err := s.players()
		if err != nil {
			return false
		}
		rows := make([]roomCoinNoticeRow, 0, len(roster))
		for _, p := range roster {
			evidence, have := proof[p.UIN]
			var amount uint32
			if have && evidence.credit != nil {
				amount = evidence.credit.DirectAwarded
			} else {
				receipt, found, err := players.MatchDirectMoneyReceipt(context.Background(), p.UIN, p.EventGameID)
				// Expanded adventure departure escrow has no live PetRound stage;
				// persistence uses the original stable GameID for that exact row.
				if err == nil && !found && p.EventGameID != gameID {
					receipt, found, err = players.MatchDirectMoneyReceipt(context.Background(), p.UIN, gameID)
				}
				if err != nil || !found {
					if !state.warned {
						s.log(logEvent{Level: "warn", Event: "room_coin_notice_receipt_unavailable", RoomID: fmt.Sprint(roomID), GameID: gameID, Result: "summary_not_fabricated"})
						state.warned = true
					}
					return false
				}
				amount = receipt.Awarded
			}
			nickname := evidence.nickname
			if !have {
				profile, err := players.Load(context.Background(), p.UIN)
				if err != nil {
					return false
				}
				nickname = profile.Nickname
			}
			nickname = strings.TrimSpace(nickname)
			if nickname == "" {
				nickname = fmt.Sprintf("玩家%d", p.PlayerID)
			}
			rows = append(rows, roomCoinNoticeRow{Nickname: nickname, Amount: amount})
		}
		state.rows = rows
	}
	for _, r := range recipients {
		if state.sent[r.uin] || !r.current() {
			continue
		}
		queue := s.queueRoomCoinNotice
		if s.roomCoinQueueTestHook != nil {
			queue = s.roomCoinQueueTestHook
		}
		if queue(r, gameID, append([]roomCoinNoticeRow(nil), state.rows...)) {
			state.sent[r.uin] = true
		}
	}
	remaining := false
	for _, r := range recipients {
		if !state.sent[r.uin] && r.current() {
			remaining = true
		}
	}
	if !remaining {
		state.pending.Store(nil)
		s.roomCoinPendingRooms.Delete(gameID)
	}
	return remaining
}
