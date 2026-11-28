package probe

import (
	"fmt"
	"strconv"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

// Two reliable hops replace the peer-only native FAC/FAD transport for activity
// items. Native collision creates FAC; the current native arbitrator validates
// it without consuming the object. Only the database commit emits final FAD.
type activityPickupCandidate struct {
	RequestID        string
	Nickname         string
	Event            game.PlayerItemEvent
	Instance         uint32
	First, Forwarded time.Time
}

func parseActivityPickup(args []string) (wire, instance uint32, event game.PlayerItemEvent, err error) {
	if len(args) != 6 {
		err = activities.ErrInvalid
		return
	}
	var v [6]uint64
	for i, a := range args {
		v[i], err = strconv.ParseUint(a, 10, 32)
		if err != nil {
			err = activities.ErrInvalid
			return
		}
	}
	if v[0] == 0 || v[1] > 65535 || v[2] > 65535 || v[3] > 65535 {
		err = activities.ErrInvalid
		return
	}
	wire, instance = uint32(v[0]), uint32(v[5])
	event = game.PlayerItemEvent{ItemID: uint32(v[1]), PosX: uint16(v[2]), PosY: uint16(v[3]), ClientTime: uint32(v[4])}
	return
}

func (s *Server) requestActivityPickup(session *connectionSession, rid string, args []string, at time.Time) (err error) {
	wire, instance, e, err := parseActivityPickup(args)
	diagnostic := fmt.Sprintf("native_candidate item=%d x=%d y=%d instance=%d", e.ItemID, e.PosX, e.PosY, instance)
	defer func() {
		if err != nil {
			s.notifyActivityPickupFailure(session, err, at, diagnostic)
		}
	}()
	if err != nil || session == nil {
		return activities.ErrInvalid
	}
	r := s.activityRound(session.CurrentGameID)
	if r == nil || wire != session.gameplayGameID() || r.wireID() != wire || r.roomID != session.RoomID || !r.canCollectItem(session.Profile.PlayerID, session.UIN, e.ItemID) {
		return activities.ErrInvalid
	}
	members := s.activityMembers(r)
	var arb *connectionSession
	present := false
	for _, m := range members {
		if m == session {
			present = true
		}
		if r.isArbitrator(m.routingPlayerID()) {
			arb = m
		}
	}
	if !present {
		return activities.ErrInvalid
	}
	if arb == nil {
		return errActivityPickupPending
	}
	e.PlayerID = session.Profile.PlayerID
	r.mu.Lock()
	r.syncStageLocked()
	key := activitySceneKey{e.ItemID, byte(e.PosY / 40), byte(e.PosX / 40)}
	item := r.items[key]
	// Bounds precede the byte conversion, so wrapped coordinates cannot select
	// another cell. The authorized cell itself already passed map geometry.
	if e.PosX/40 > 255 || e.PosY/40 > 255 || item == nil || item.DispatchTime != instance {
		r.mu.Unlock()
		return activities.ErrPickupClaimed
	}
	if item.Destroyed {
		r.mu.Unlock()
		return errActivityPickupDestroyed
	}
	if item.ClaimedBy != 0 && item.ClaimedBy != session.UIN {
		r.mu.Unlock()
		return activities.ErrPickupClaimed
	}
	if at.Before(item.NotBefore) || !item.Landed[session.UIN] {
		diagnostic += fmt.Sprintf(" landing_recorded=%t wait_ms=%d", item.Landed[session.UIN], max(0, item.NotBefore.Sub(at).Milliseconds()))
		r.mu.Unlock()
		return errActivityPickupNotLanded
	}
	if r.isPetEggItem(e.ItemID) && r.petEggClaims[session.UIN] != "" && r.petEggClaims[session.UIN] != item.Token {
		r.mu.Unlock()
		return errPetEggAlreadyCollected
	}
	if item.ClaimedBy == session.UIN {
		// Lost final notification: replay removal only, never award again or
		// ask an arbitrator to find an already-consumed scene object.
		r.mu.Unlock()
		s.sendActivityNativeEvent(members, r.roomID, game.NotifyPlayerGetItem, e, "qqt_activity_pickup_replay")
		return nil
	}
	if item.Candidates == nil {
		item.Candidates = map[uint16]activityPickupCandidate{}
	}
	previous := item.Candidates[e.PlayerID]
	if previous.RequestID == rid && at.Sub(previous.Forwarded) < 750*time.Millisecond {
		r.mu.Unlock()
		return nil
	}
	first := previous.First
	if previous.RequestID != rid {
		first = at
	}
	item.Candidates[e.PlayerID] = activityPickupCandidate{RequestID: rid, Nickname: session.Profile.Nickname, Event: e, Instance: instance, First: first, Forwarded: at}
	r.mu.Unlock()
	if !s.sendActivityNativeEvent([]*connectionSession{arb}, r.roomID, game.RequestGetItem, e, "qqt_activity_native_candidate") {
		return errActivityPickupPending
	}
	if at.Sub(first) >= 3*time.Second {
		s.notifyActivityPickupFailure(session, errActivityPickupPending, at, "native_arbitrator_pending")
	}
	return nil
}

func (s *Server) sendActivityNativeEvent(members []*connectionSession, room uint16, schema uint16, e game.PlayerItemEvent, label string) bool {
	body, err := e.MarshalNetworkBinary()
	if err != nil {
		return false
	}
	sent := false
	for _, member := range members {
		template := member.packetTemplate()
		if len(template) == 0 {
			continue
		}
		packet, err := game.BuildLocalGameEventPushForRecipient(template, room, s.nextGameDataSequence(), schema, body)
		if err == nil {
			sent = s.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, packet, label) || sent
		}
	}
	return sent
}

func (s *Server) confirmActivityPickup(arb *connectionSession, args []string, at time.Time) (uint32, []uint16, error) {
	if arb == nil || len(args) != 7 {
		return 0, nil, activities.ErrInvalid
	}
	wire, instance, e, err := parseActivityPickup(args[:6])
	player, parseErr := strconv.ParseUint(args[6], 10, 16)
	if err != nil || parseErr != nil || !game.IsHumanPlayerID(uint16(player)) {
		return 0, nil, activities.ErrInvalid
	}
	r := s.activityRound(arb.CurrentGameID)
	if r == nil || r.roomID != arb.RoomID || r.wireID() != wire || arb.gameplayGameID() != wire || !r.isArbitrator(arb.Profile.PlayerID) {
		return 0, nil, activities.ErrInvalid
	}
	e.PlayerID = uint16(player)
	var collector *connectionSession
	arbPresent := false
	for _, m := range s.activityMembers(r) {
		if m == arb {
			arbPresent = true
		}
		if m.routingPlayerID() == e.PlayerID {
			collector = m
		}
	}
	if collector == nil || !arbPresent {
		return 0, nil, activities.ErrInvalid
	}
	r.mu.Lock()
	item := r.items[activitySceneKey{e.ItemID, byte(e.PosY / 40), byte(e.PosX / 40)}]
	var candidate activityPickupCandidate
	if item != nil && item.DispatchTime == instance {
		candidate = item.Candidates[e.PlayerID]
	}
	r.mu.Unlock()
	if candidate.RequestID == "" || candidate.Event != e {
		return 0, nil, activities.ErrInvalid
	}
	changed, err := s.commitActivityPickup(r, collector, candidate, wire, at)
	if err != nil {
		r.mu.Lock()
		if item.Candidates[e.PlayerID].RequestID == candidate.RequestID {
			delete(item.Candidates, e.PlayerID)
		}
		r.mu.Unlock()
	}
	return r.humans[e.PlayerID], changed, err
}
