package probe

import (
	"crypto/rand"
	"encoding/hex"
	"qqtang/internal/disconnectconfirm"
	"qqtang/internal/protocol/game"
	"time"
)

const disconnectTTL = 24 * time.Hour
const disconnectMaxEntries = 4096
const disconnectTombstoneSeconds = int64(10 * 60)

func disconnectExpired(v *disconnectState, now int64) bool {
	closed := v.session.disconnectClosedUnix.Load()
	return v.arm.Expires <= now || closed > 0 && now-closed >= disconnectTombstoneSeconds
}

type disconnectState struct {
	key      []byte
	arm      disconnectconfirm.Arm
	session  *connectionSession
	security *adventureLoginSecurity
}

func isDisconnectQuery(b []byte) bool { return disconnectconfirm.IsFrame(b) }

// Arm is opt-in, private and tied to this exact owning transport. The challenge
// binds delayed delivery to the client's current entry attempt.
func (s *Server) handleDisconnectReady(c *connectionSession, response []byte, args []string) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "disconnect_arm_rejected"}
	if c == nil || c.auxiliary || len(args) != 3 || args[1] != "ready" || c.liveUIN.Load() == 0 || c.transportClosed.Load() || c.moderationKicked.Load() {
		return result
	}
	challenge, err := hex.DecodeString(args[2])
	if err != nil || len(challenge) != 16 {
		return result
	}
	s.authMu.Lock()
	sec := c.adventureSecurity.Load()
	if sec == nil || sec.closed || len(sec.disconnectKey) != 32 {
		s.authMu.Unlock()
		return result
	}
	key := append([]byte(nil), sec.disconnectKey...)
	identity := sec.identity
	s.authMu.Unlock()
	now := time.Now()
	section := c.liveSectionID.Load()
	if section == 0 {
		section = uint32(c.Profile.SectionID)
	}
	a := disconnectconfirm.Arm{Identity: identity, UIN: c.liveUIN.Load(), Section: section, Expires: now.Add(disconnectTTL).Unix()}
	copy(a.Challenge[:], challenge)
	if a.Challenge == ([16]byte{}) {
		clear(key)
		return result
	}
	s.disconnectMu.Lock()
	defer s.disconnectMu.Unlock()
	if s.disconnectStates == nil {
		s.disconnectStates = make(map[[16]byte]*disconnectState)
	}
	for id, v := range s.disconnectStates {
		if disconnectExpired(v, now.Unix()) {
			clear(v.key)
			delete(s.disconnectStates, id)
		}
	}
	// Repeated ready on one connection reuses its generation even if a client
	// rotates its challenge; one transport cannot consume the whole registry.
	for _, v := range s.disconnectStates {
		if v.session == c && v.security == sec {
			a.Generation = v.arm.Generation
			a.Expires = v.arm.Expires
			v.arm = a
			clear(key)
			key = append([]byte(nil), v.key...)
			break
		}
	}
	if a.Generation == ([16]byte{}) {
		if len(s.disconnectStates) >= disconnectMaxEntries {
			clear(key)
			return result
		}
		if _, err = rand.Read(a.Generation[:]); err != nil {
			clear(key)
			return result
		}
		s.disconnectStates[a.Generation] = &disconnectState{key: append([]byte(nil), key...), arm: a, session: c, security: sec}
	}
	text := disconnectconfirm.ArmText(key, a)
	clear(key)
	result.result = "disconnect_armed"
	result.postResponse = func() {
		if c.liveUIN.Load() != a.UIN || c.adventureSecurity.Load() != sec || c.transportClosed.Load() {
			return
		}
		s.sendChatNotifications([]*connectionSession{c}, "disconnect_arm", func(template []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(template, text)
		})
	}
	return result
}

// No UIN/IP fallback and no observable status for an invalid credential. The
// retained derived key only authorizes this random generation, for <=24 hours.
func (s *Server) disconnectQuery(frame []byte) []byte {
	r, err := disconnectconfirm.ParseRequest(frame)
	if err != nil {
		return nil
	}
	s.disconnectMu.Lock()
	v := s.disconnectStates[r.Generation]
	if v == nil || v.arm.Identity != r.Identity || v.arm.UIN != r.UIN {
		s.disconnectMu.Unlock()
		return nil
	}
	if disconnectExpired(v, time.Now().Unix()) {
		clear(v.key)
		delete(s.disconnectStates, r.Generation)
		s.disconnectMu.Unlock()
		return nil
	}
	key := append([]byte(nil), v.key...)
	s.disconnectMu.Unlock()
	defer clear(key)
	if !disconnectconfirm.VerifyRequest(key, frame) {
		return nil
	}
	state := disconnectconfirm.Unknown
	s.authMu.Lock()
	s.disconnectMu.Lock()
	if s.disconnectStates[r.Generation] != v || disconnectExpired(v, time.Now().Unix()) {
		s.disconnectMu.Unlock()
		s.authMu.Unlock()
		return nil
	}
	c, sec := v.session, v.security
	if c.moderationKicked.Load() || sec.closed {
		state = disconnectconfirm.Closed
	} else if c.transportClosed.Load() {
		// A closed transport is still eligible for the existing authenticated
		// navigation/continuation handoff until its departure cleanup commits.
		if c.cleanupDone != nil {
			select {
			case <-c.cleanupDone:
				state = disconnectconfirm.Closed
			default:
			}
		}
	} else if c.liveUIN.Load() == r.UIN && c.adventureSecurity.Load() == sec {
		state = disconnectconfirm.Alive
	}
	s.disconnectMu.Unlock()
	s.authMu.Unlock()
	b, _ := disconnectconfirm.EncodeResponse(key, disconnectconfirm.Response{State: state, Identity: r.Identity, Generation: r.Generation, Nonce: r.Nonce, ServerTime: time.Now().Unix()})
	return b
}

// Called only after the real authenticated promotion has transferred ownership.
// A fresh password login or arbitrary same-UIN socket cannot move this token.
func (s *Server) transferDisconnectGeneration(old, next *connectionSession) {
	sec := old.adventureSecurity.Load()
	if sec == nil || next.adventureSecurity.Load() != sec || next.liveUIN.Load() == 0 {
		return
	}
	s.disconnectMu.Lock()
	defer s.disconnectMu.Unlock()
	for _, v := range s.disconnectStates {
		if v.session == old && v.security == sec && v.arm.UIN == next.liveUIN.Load() && v.arm.Section == next.liveSectionID.Load() {
			v.session = next
		}
	}
}

// The existing authenticated lease commit has already established one owner
// with the same password-login security object, not just a matching IP/UIN.
func (s *Server) transferDisconnectLease(next *connectionSession, sec *adventureLoginSecurity) {
	if sec == nil || next.adventureSecurity.Load() != sec {
		return
	}
	s.disconnectMu.Lock()
	defer s.disconnectMu.Unlock()
	for _, v := range s.disconnectStates {
		if v.security == sec && v.arm.UIN == next.liveUIN.Load() && v.session.transportClosed.Load() && !v.session.moderationKicked.Load() && v.arm.Section == next.liveSectionID.Load() {
			v.session = next
		}
	}
}
