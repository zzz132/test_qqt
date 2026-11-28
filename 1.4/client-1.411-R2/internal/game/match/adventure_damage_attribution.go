package match

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/bits"
	"sort"
	"time"

	"qqtang/internal/protocol/game"
)

const (
	AdventureDamageHeaderBytes      = 39
	AdventureThreatHeaderBytes      = 41
	AdventureDamageContributorBytes = 19
	AdventureDamageMaxContributors  = 64
	AdventureDamageMaxBytes         = AdventureThreatHeaderBytes + AdventureDamageMaxContributors*AdventureDamageContributorBytes
	damageEvidenceLimit             = 4096
	damageHPLimit                   = 256
	damageEvidenceTTL               = 30 * time.Second
)

type AdventureDamageContribution struct {
	game.ExplodedBomb
	Raw          uint32
	Multiplicity uint16
}

type AdventureDamageHit struct {
	Version                           byte
	ThreatPlayer                      uint16
	Sequence, WireGameID, MapID, Tick uint32
	Victim, X, Y                      uint16
	IsAvatar                          byte
	Before, After, NativeRaw          uint16
	FullRaw, Flags                    uint32
	Contributors                      []AdventureDamageContribution
}

func DecodeAdventureDamageHit(body []byte) (AdventureDamageHit, error) {
	var h AdventureDamageHit
	if len(body) < AdventureDamageHeaderBytes || len(body) > AdventureDamageMaxBytes || (body[0] != 1 && body[0] != 2) {
		return h, fmt.Errorf("damage report length/version")
	}
	header := AdventureDamageHeaderBytes
	if body[0] == 2 {
		header = AdventureThreatHeaderBytes
	}
	if len(body) < header || int(body[38]) > 64 || len(body) != header+int(body[38])*AdventureDamageContributorBytes {
		return h, fmt.Errorf("damage report length/version")
	}
	h = AdventureDamageHit{Sequence: binary.BigEndian.Uint32(body[1:5]), WireGameID: binary.BigEndian.Uint32(body[5:9]), MapID: binary.BigEndian.Uint32(body[9:13]), Tick: binary.BigEndian.Uint32(body[13:17]), Victim: binary.BigEndian.Uint16(body[17:19]), X: binary.BigEndian.Uint16(body[19:21]), Y: binary.BigEndian.Uint16(body[21:23]), IsAvatar: body[23], Before: binary.BigEndian.Uint16(body[24:26]), After: binary.BigEndian.Uint16(body[26:28]), NativeRaw: binary.BigEndian.Uint16(body[28:30]), FullRaw: binary.BigEndian.Uint32(body[30:34]), Flags: binary.BigEndian.Uint32(body[34:38])}
	h.Version = body[0]
	if h.Version == 2 {
		h.ThreatPlayer = binary.BigEndian.Uint16(body[39:41])
	}
	if h.Sequence == 0 || h.IsAvatar > 1 {
		return AdventureDamageHit{}, fmt.Errorf("damage report identity")
	}
	for i := header; i < len(body); i += 19 {
		b := body[i : i+19]
		h.Contributors = append(h.Contributors, AdventureDamageContribution{ExplodedBomb: game.ExplodedBomb{PlayerID: binary.BigEndian.Uint16(b[0:2]), ClientTime: binary.BigEndian.Uint32(b[2:6]), BombID: b[6], Row: b[7], Column: b[8], RowMin: b[9], RowMax: b[10], ColumnMin: b[11], ColumnMax: b[12]}, Raw: binary.BigEndian.Uint32(b[13:17]), Multiplicity: binary.BigEndian.Uint16(b[17:19])})
	}
	return h, nil
}

func (h AdventureDamageHit) MarshalBinary() ([]byte, error) {
	version := h.Version
	if version == 0 {
		version = 1
	}
	if len(h.Contributors) > 64 || h.Sequence == 0 || h.IsAvatar > 1 || (version != 1 && version != 2) || version == 1 && h.ThreatPlayer != 0 {
		return nil, fmt.Errorf("invalid damage report")
	}
	header := AdventureDamageHeaderBytes
	if version == 2 {
		header = AdventureThreatHeaderBytes
	}
	b := make([]byte, header, header+19*len(h.Contributors))
	b[0] = version
	binary.BigEndian.PutUint32(b[1:5], h.Sequence)
	binary.BigEndian.PutUint32(b[5:9], h.WireGameID)
	binary.BigEndian.PutUint32(b[9:13], h.MapID)
	binary.BigEndian.PutUint32(b[13:17], h.Tick)
	binary.BigEndian.PutUint16(b[17:19], h.Victim)
	binary.BigEndian.PutUint16(b[19:21], h.X)
	binary.BigEndian.PutUint16(b[21:23], h.Y)
	b[23] = h.IsAvatar
	binary.BigEndian.PutUint16(b[24:26], h.Before)
	binary.BigEndian.PutUint16(b[26:28], h.After)
	binary.BigEndian.PutUint16(b[28:30], h.NativeRaw)
	binary.BigEndian.PutUint32(b[30:34], h.FullRaw)
	binary.BigEndian.PutUint32(b[34:38], h.Flags)
	b[38] = byte(len(h.Contributors))
	if version == 2 {
		binary.BigEndian.PutUint16(b[39:41], h.ThreatPlayer)
	}
	for _, c := range h.Contributors {
		b = binary.BigEndian.AppendUint16(b, c.PlayerID)
		b = binary.BigEndian.AppendUint32(b, c.ClientTime)
		b = append(b, c.BombID, c.Row, c.Column, c.RowMin, c.RowMax, c.ColumnMin, c.ColumnMax)
		b = binary.BigEndian.AppendUint32(b, c.Raw)
		b = binary.BigEndian.AppendUint16(b, c.Multiplicity)
	}
	return b, nil
}

type AdventureDamageBinding struct {
	Version           byte
	Token             string
	WireGameID, MapID uint32
	Arbitrator        uint16
	UIN               uint32
	NPCCount          int
	Owners            []uint16
}

type damageBombKey struct {
	owner uint16
	tick  uint32
}
type damagePlacement struct {
	event game.PlayerUseBombEvent
	at    time.Time
}
type damageHPKey struct {
	victim uint16
	tick   uint32
	x, y   uint16
	avatar byte
	after  uint16
}
type damageHP struct {
	before   uint16
	consumed bool
}
type damagePendingHit struct {
	hit  AdventureDamageHit
	hash [32]byte
	body []byte
}
type damageFragmentReceipt struct {
	length int
	parts  [7][32]byte
}
type adventureDamageStage struct {
	binding                         AdventureDamageBinding
	armed, requested, clear, sealed bool
	flags                           uint32
	hp                              []uint16
	placements                      map[damageBombKey]damagePlacement
	explosions                      map[game.ExplodedBomb]time.Time
	explosionIndex                  map[damageBombKey]game.ExplodedBomb
	harms                           map[damageHPKey]damageHP
	harmOrder                       []damageHPKey
	last                            uint32
	digests                         map[uint32][32]byte
	pending                         *damagePendingHit
	fragments                       *damageFragments
	fragmentReceipts                map[uint32]damageFragmentReceipt
	prunedAt                        time.Time
}
type damageFragments struct {
	sequence uint32
	total    int
	parts    [7][]byte
}
type adventureDamageAudit struct {
	current, closing *adventureDamageStage
	unknown          bool
	totals           map[uint16]uint64
	finishing        bool
	threatComplete   bool
}

func validDamageToken(token string) bool {
	b, e := hex.DecodeString(token)
	return e == nil && len(b) == 16 && hex.EncodeToString(b) == token
}

// ConfigureAdventureDamageStage freezes a trusted, ordered HP snapshot. Only
// two stages may be outstanding; a third cannot silently discard an audit tail.
func (b *AdventureBattle) ConfigureAdventureDamageStage(token string, wire, mapID uint32, hp []uint16) error {
	return b.configureAdventureDamageStage(token, wire, mapID, hp, 1)
}

// ConfigureAdventureThreatStage requires v2 evidence for every hit in this
// stage. A legacy report must not be interpreted as a measured zero target.
func (b *AdventureBattle) ConfigureAdventureThreatStage(token string, wire, mapID uint32, hp []uint16) error {
	return b.configureAdventureDamageStage(token, wire, mapID, hp, 2)
}

func (b *AdventureBattle) configureAdventureDamageStage(token string, wire, mapID uint32, hp []uint16, version byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !validDamageToken(token) || wire == 0 || wire != b.wireStageGameID || mapID != b.mapID || len(hp) == 0 || len(hp) > 256 || uint32(len(hp)) != b.expectedNPCDeaths {
		return fmt.Errorf("damage stage binding")
	}
	for _, v := range hp {
		if v == 0 {
			return fmt.Errorf("zero initial damage HP")
		}
	}
	if b.damageAudit == nil {
		b.damageAudit = &adventureDamageAudit{totals: make(map[uint16]uint64), unknown: b.stageClockGeneration != 1, threatComplete: version == 2}
	}
	a := b.damageAudit
	if version != 2 {
		a.threatComplete = false
	}
	if a.current != nil && a.current.binding.Version != version {
		a.unknown = true
	}
	if a.current != nil && a.current.binding.Token == token {
		return fmt.Errorf("damage stage already frozen")
	}
	if a.closing != nil && !a.closing.sealed {
		a.unknown = true
	}
	a.closing = a.current
	if a.closing != nil && !a.closing.requested {
		a.unknown = true
	}
	if a.closing != nil && a.closing.sealed {
		a.closing = nil
	}
	owners := make([]uint16, 0, len(b.initialRewardParticipants))
	for owner, uin := range b.initialRewardParticipants {
		if _, live := b.participants[owner]; live && uin != 0 {
			owners = append(owners, owner)
		}
	}
	sort.Slice(owners, func(i, j int) bool { return owners[i] < owners[j] })
	if len(owners) == 0 || b.initialRewardParticipants[b.arbitratorID] == 0 {
		a.unknown = true
	}
	a.current = &adventureDamageStage{binding: AdventureDamageBinding{Version: version, Token: token, WireGameID: wire, MapID: mapID, Arbitrator: b.arbitratorID, UIN: b.initialRewardParticipants[b.arbitratorID], NPCCount: len(hp), Owners: owners}, hp: append([]uint16(nil), hp...), placements: make(map[damageBombKey]damagePlacement), explosions: make(map[game.ExplodedBomb]time.Time), explosionIndex: make(map[damageBombKey]game.ExplodedBomb), harms: make(map[damageHPKey]damageHP), digests: make(map[uint32][32]byte), fragmentReceipts: make(map[uint32]damageFragmentReceipt)}
	return nil
}

func (b *AdventureBattle) DamageBinding() (AdventureDamageBinding, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.damageAudit == nil || b.damageAudit.current == nil {
		return AdventureDamageBinding{}, false
	}
	x := b.damageAudit.current.binding
	x.Owners = append([]uint16(nil), x.Owners...)
	return x, true
}
func (b *AdventureBattle) MarkDamageStageArmed(token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.damageStageLocked(token); s != nil {
		s.armed = true
	}
}
func (b *AdventureBattle) damageStageLocked(token string) *adventureDamageStage {
	if b.damageAudit == nil {
		return nil
	}
	for _, s := range []*adventureDamageStage{b.damageAudit.current, b.damageAudit.closing} {
		if s != nil && s.binding.Token == token {
			return s
		}
	}
	return nil
}
func (b *AdventureBattle) DamageTokenAuthority(token string, player uint16, uin uint32) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.damageStageLocked(token)
	return s != nil && (s != b.damageAudit.current || s.binding.Arbitrator == b.arbitratorID) && s.binding.Arbitrator == player && s.binding.UIN == uin && uin != 0
}
func (b *AdventureBattle) InvalidateAdventureDamage() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.damageAudit == nil {
		b.damageAudit = &adventureDamageAudit{totals: make(map[uint16]uint64)}
	}
	b.damageAudit.unknown = true
}
func (b *AdventureBattle) failDamageLocked(s *adventureDamageStage, reason uint32) uint32 {
	b.damageAudit.unknown = true
	s.flags |= reason
	return reason
}

// ObserveAdventureDamageEvent sees only an independently accepted original
// event. It neither changes the event nor supplies HP to the native game.
func (b *AdventureBattle) ObserveAdventureDamageEvent(player uint16, uin, wire uint32, event game.GameEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.damageAudit == nil {
		return
	}
	var s *adventureDamageStage
	for _, candidate := range []*adventureDamageStage{b.damageAudit.current, b.damageAudit.closing} {
		if candidate != nil && candidate.binding.WireGameID == wire {
			s = candidate
			break
		}
	}
	if s == nil || uin == 0 || b.initialRewardParticipants[player] != uin {
		return
	}
	if s == b.damageAudit.current && s.binding.Arbitrator != b.arbitratorID {
		b.failDamageLocked(s, 3)
		return
	}
	strict := player == s.binding.Arbitrator && uin == s.binding.UIN
	if event.Schema == game.NotifyPlayerUseBomb {
		event.Schema = game.PlayerUseBomb
	}
	switch event.Schema {
	case game.PlayerUseBomb:
		x, e := game.ParsePlayerUseBombEvent(event)
		if e != nil || (!strict && x.PlayerID != player) {
			return
		}
		key := damageBombKey{x.PlayerID, x.ClientTime}
		if old, ok := s.placements[key]; ok {
			if old.event != x {
				b.failDamageLocked(s, 3)
			}
			return
		}
		if s.sealed {
			b.failDamageLocked(s, 6)
			return
		}
		b.pruneDamageEvidenceLocked(s)
		if len(s.placements) >= damageEvidenceLimit {
			b.failDamageLocked(s, 5)
			return
		}
		s.placements[key] = damagePlacement{x, time.Now()}
	case game.NotifyBombExplode:
		if !strict {
			return
		}
		x, e := game.ParseBombExplodeEvent(event)
		if e != nil {
			return
		}
		b.pruneDamageEvidenceLocked(s)
		for _, bomb := range x.Bombs {
			if _, ok := s.explosions[bomb]; ok {
				continue
			}
			if s.sealed {
				b.failDamageLocked(s, 6)
				return
			}
			if len(s.explosions) >= damageEvidenceLimit {
				b.failDamageLocked(s, 5)
				return
			}
			key := damageBombKey{bomb.PlayerID, bomb.ClientTime}
			if previous, exists := s.explosionIndex[key]; exists && previous != bomb {
				b.failDamageLocked(s, 3)
				return
			}
			s.explosions[bomb] = time.Now()
			s.explosionIndex[key] = bomb
		}
	case game.PlayerBeHarmed:
		if !strict {
			return
		}
		x, e := game.ParseEntityHarmedEvent(event)
		if e != nil || x.ObjectID < 30000 {
			return
		}
		if x.ObjectID < 30300 || int(x.ObjectID-30300) >= len(s.hp) {
			b.failDamageLocked(s, 3)
			return
		}
		avatar := byte(0)
		if x.IsAvatar {
			avatar = 1
		}
		k := damageHPKey{x.ObjectID, x.Time, x.PosX, x.PosY, avatar, x.LossHP}
		if _, duplicate := s.harms[k]; duplicate {
			return
		}
		if s.sealed || !s.armed {
			b.failDamageLocked(s, 6)
			return
		}
		idx := int(x.ObjectID - 30300)
		before := s.hp[idx]
		if x.LossHP > before {
			b.failDamageLocked(s, 2)
			return
		}
		if len(s.harmOrder) >= damageHPLimit {
			old := s.harmOrder[0]
			if !s.harms[old].consumed {
				b.failDamageLocked(s, 5)
				return
			}
			delete(s.harms, old)
			s.harmOrder = s.harmOrder[1:]
		}
		s.hp[idx] = x.LossHP
		s.harms[k] = damageHP{before: before}
		s.harmOrder = append(s.harmOrder, k)
	}
	if s.pending != nil {
		_, _ = b.resolveDamageHitLocked(s)
	}
}
func (b *AdventureBattle) pruneDamageEvidenceLocked(s *adventureDamageStage) {
	now := time.Now()
	if !s.prunedAt.IsZero() && now.Sub(s.prunedAt) < time.Second {
		return
	}
	s.prunedAt = now
	cutoff := now.Add(-damageEvidenceTTL)
	for k, v := range s.placements {
		if v.at.Before(cutoff) {
			delete(s.placements, k)
		}
	}
	for k, v := range s.explosions {
		if v.Before(cutoff) {
			delete(s.explosions, k)
			delete(s.explosionIndex, damageBombKey{k.PlayerID, k.ClientTime})
		}
	}
}

// SubmitAdventureDamageHit returns ACK only after all independent originals
// match. Pending reports remain bounded to the native stop-and-wait head.
func (b *AdventureBattle) SubmitAdventureDamageHit(token string, body []byte) (ack bool, reason uint32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.submitAdventureDamageHitLocked(token, body)
}

func (b *AdventureBattle) SubmitAdventureDamageFragment(token string, sequence uint32, part, total int, raw []byte) (ack bool, reason uint32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.damageStageLocked(token)
	if s == nil {
		return false, 4
	}
	if sequence == 0 || total < 1 || total > 7 || part < 0 || part >= total || len(raw) == 0 || len(raw) > 192 || (part < total-1 && len(raw) != 192) {
		return false, b.failDamageLocked(s, 4)
	}
	// A late retry fragment from the previous, fully verified report must not
	// occupy the new head's assembler. Compare it against its accepted proof.
	if sequence <= s.last {
		receipt, ok := s.fragmentReceipts[sequence]
		if !ok || total != (receipt.length+191)/192 || len(raw) != min(192, receipt.length-part*192) || sha256.Sum256(raw) != receipt.parts[part] {
			return false, b.failDamageLocked(s, 4)
		}
		if s.flags != 0 {
			return false, 3
		}
		return true, 0
	}
	if s.fragments == nil {
		s.fragments = &damageFragments{sequence: sequence, total: total}
	}
	f := s.fragments
	if f.sequence != sequence || f.total != total {
		return false, b.failDamageLocked(s, 4)
	}
	if old := f.parts[part]; old != nil && string(old) != string(raw) {
		return false, b.failDamageLocked(s, 4)
	}
	f.parts[part] = append([]byte(nil), raw...)
	var body []byte
	for i := 0; i < total; i++ {
		if f.parts[i] == nil {
			return false, 0
		}
		body = append(body, f.parts[i]...)
	}
	s.fragments = nil
	if len(body) < 5 || binary.BigEndian.Uint32(body[1:5]) != sequence {
		return false, b.failDamageLocked(s, 4)
	}
	return b.submitAdventureDamageHitLocked(token, body)
}

func (b *AdventureBattle) submitAdventureDamageHitLocked(token string, body []byte) (ack bool, reason uint32) {
	s := b.damageStageLocked(token)
	if s == nil {
		return false, 4
	}
	h, e := DecodeAdventureDamageHit(body)
	if e != nil {
		return false, b.failDamageLocked(s, 4)
	}
	digest := sha256.Sum256(body)
	if h.WireGameID != s.binding.WireGameID || h.MapID != s.binding.MapID {
		return false, b.failDamageLocked(s, 4)
	}
	if s.flags != 0 {
		return false, 3
	}
	if h.Sequence <= s.last {
		if old, ok := s.digests[h.Sequence]; ok && old == digest {
			return true, 0
		}
		return false, b.failDamageLocked(s, 4)
	}
	if s.flags != 0 {
		return false, 3
	}
	if s.sealed {
		return false, b.failDamageLocked(s, 6)
	}
	if h.Sequence != s.last+1 {
		return false, b.failDamageLocked(s, 3)
	}
	if s.pending != nil && s.pending.hash != digest {
		return false, b.failDamageLocked(s, 4)
	}
	s.pending = &damagePendingHit{h, digest, append([]byte(nil), body...)}
	return b.resolveDamageHitLocked(s)
}
func (b *AdventureBattle) resolveDamageHitLocked(s *adventureDamageStage) (bool, uint32) {
	if s.pending == nil {
		return false, 0
	}
	h := s.pending.hit
	if h.Version != s.binding.Version {
		return false, b.failDamageLocked(s, 4)
	}
	if h.ThreatPlayer != 0 {
		eligible := false
		for _, owner := range s.binding.Owners {
			eligible = eligible || owner == h.ThreatPlayer
		}
		if !eligible || b.initialRewardParticipants[h.ThreatPlayer] == 0 {
			return false, b.failDamageLocked(s, 3)
		}
	}
	if h.Flags != 0 || h.FullRaw > 65535 || uint32(h.NativeRaw) != h.FullRaw || h.IsAvatar > 1 || h.After > h.Before || h.Victim < 30300 || int(h.Victim-30300) >= len(s.hp) {
		return false, b.failDamageLocked(s, 2)
	}
	k := damageHPKey{h.Victim, h.Tick, h.X, h.Y, h.IsAvatar, h.After}
	hp, ok := s.harms[k]
	if !ok {
		return false, 0
	}
	if hp.before != h.Before || hp.consumed {
		return false, b.failDamageLocked(s, 2)
	}
	weights := make(map[uint16]uint64)
	var full, flames uint64
	type contributionKey struct {
		bomb game.ExplodedBomb
		raw  uint32
	}
	seen := make(map[contributionKey]bool)
	for _, c := range h.Contributors {
		ck := contributionKey{c.ExplodedBomb, c.Raw}
		if c.Raw == 0 || c.Multiplicity == 0 || c.Multiplicity > 576 || c.Raw > 65535 || seen[ck] {
			return false, b.failDamageLocked(s, 4)
		}
		seen[ck] = true
		flames += uint64(c.Multiplicity)
		if flames > 576 {
			return false, b.failDamageLocked(s, 4)
		}
		eligible := false
		for _, owner := range s.binding.Owners {
			if owner == c.PlayerID {
				eligible = true
				break
			}
		}
		if b.initialRewardParticipants[c.PlayerID] == 0 || !eligible {
			return false, b.failDamageLocked(s, 3)
		}
		if _, ok := s.placements[damageBombKey{c.PlayerID, c.ClientTime}]; !ok {
			return false, 0
		}
		if _, ok := s.explosions[c.ExplodedBomb]; !ok {
			return false, 0
		}
		// Native 0x607b20/0x607b29 queries GetCell(Y/40, X/40).
		// Merely naming an observed but distant bubble is not attribution.
		row, column := h.Y/40, h.X/40
		if c.RowMin > c.Row || c.RowMax < c.Row || c.ColumnMin > c.Column || c.ColumnMax < c.Column {
			return false, b.failDamageLocked(s, 4)
		}
		onHorizontal := row == uint16(c.Row) && column >= uint16(c.ColumnMin) && column <= uint16(c.ColumnMax)
		onVertical := column == uint16(c.Column) && row >= uint16(c.RowMin) && row <= uint16(c.RowMax)
		if !onHorizontal && !onVertical {
			return false, b.failDamageLocked(s, 3)
		}
		w := uint64(c.Raw) * uint64(c.Multiplicity)
		weights[c.PlayerID] += w
		full += w
	}
	if full != uint64(h.FullRaw) || (h.Before > h.After && full == 0) {
		return false, b.failDamageLocked(s, 4)
	}
	loss := uint64(h.Before - h.After)
	if h.Version == 2 && h.ThreatPlayer != 0 && loss > 0 {
		// Preserve every original FA3/FA4/HP and flame-range check above.
		// Only the contribution recipient changes; native damage does not.
		b.damageAudit.totals[h.ThreatPlayer] += loss
		loss = 0
	}
	if loss > 0 {
		type remainder struct {
			owner uint16
			value uint64
		}
		var remainders []remainder
		var allocated uint64
		for owner, w := range weights {
			share := loss * w / full
			b.damageAudit.totals[owner] += share
			allocated += share
			remainders = append(remainders, remainder{owner, loss * w % full})
		}
		sort.Slice(remainders, func(i, j int) bool {
			if remainders[i].value != remainders[j].value {
				return remainders[i].value > remainders[j].value
			}
			return remainders[i].owner < remainders[j].owner
		})
		for i := uint64(0); i < loss-allocated; i++ {
			b.damageAudit.totals[remainders[i].owner]++
		}
	}
	hp.consumed = true
	s.harms[k] = hp
	s.last = h.Sequence
	s.digests[s.last] = s.pending.hash
	receipt := damageFragmentReceipt{length: len(s.pending.body)}
	for part, start := 0, 0; start < len(s.pending.body); part, start = part+1, start+192 {
		receipt.parts[part] = sha256.Sum256(s.pending.body[start:min(start+192, len(s.pending.body))])
	}
	s.fragmentReceipts[s.last] = receipt
	if s.last > 256 {
		delete(s.digests, s.last-256)
		delete(s.fragmentReceipts, s.last-256)
	}
	s.pending = nil
	return true, 0
}

func (b *AdventureBattle) RequestAdventureDamageSeal(clear bool) (AdventureDamageBinding, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.damageAudit == nil || b.damageAudit.current == nil {
		return AdventureDamageBinding{}, false
	}
	s := b.damageAudit.current
	s.requested = true
	s.clear = s.clear || clear
	return s.binding, true
}
func (b *AdventureBattle) SealAdventureDamage(token string, last, flags uint32) (known bool, reason uint32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.damageStageLocked(token)
	if s == nil {
		return false, 4
	}
	if s.sealed {
		if last != s.last || flags != 0 {
			return false, b.failDamageLocked(s, 6)
		}
		return s.flags == 0 && !b.damageAudit.unknown, 0
	}
	if !s.armed || !s.requested || last != s.last || s.pending != nil || s.fragments != nil || flags != 0 {
		return false, b.failDamageLocked(s, 3)
	}
	for _, hp := range s.harms {
		if !hp.consumed {
			return false, b.failDamageLocked(s, 3)
		}
	}
	if s.clear {
		for _, hp := range s.hp {
			if hp != 0 {
				return false, b.failDamageLocked(s, 2)
			}
		}
	}
	s.sealed = true
	return s.flags == 0 && !b.damageAudit.unknown, 0
}

// HighestAdventureDamage distinguishes unavailable from measured zero. It is
// never enabled merely because a client submitted a plausible numeric total.
func (b *AdventureBattle) HighestAdventureDamage(player uint16, uin uint32) (highest, known bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.damageAudit
	if !b.adventureDamageKnownLocked(player, uin) {
		return false, false
	}
	var maximum uint64
	for _, v := range a.totals {
		if v > maximum {
			maximum = v
		}
	}
	return maximum > 0 && a.totals[player] == maximum, true
}

func (b *AdventureBattle) adventureDamageKnownLocked(player uint16, uin uint32) bool {
	a := b.damageAudit
	return a != nil && !a.unknown && uin != 0 && b.initialRewardParticipants[player] == uin &&
		a.current != nil && a.current.binding.Arbitrator == b.arbitratorID &&
		a.current.binding.WireGameID == b.wireStageGameID && a.current.binding.MapID == b.mapID &&
		a.current.sealed && a.current.flags == 0 &&
		(a.closing == nil || a.closing.sealed && a.closing.flags == 0)
}

// AdventureContribution exposes sealed v2 attribution only. Legacy or missing
// reports, account/scene changes and an all-zero ledger are unavailable, not
// measured zero contribution. Reward tiers are selected only at settlement.
func (b *AdventureBattle) AdventureContribution(player uint16, uin uint32) (damage, total uint64, known bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.adventureContributionLocked(player, uin)
}

func (b *AdventureBattle) adventureContributionLocked(player uint16, uin uint32) (damage, total uint64, known bool) {
	if !b.adventureDamageKnownLocked(player, uin) || !b.damageAudit.threatComplete {
		return 0, 0, false
	}
	for _, value := range b.damageAudit.totals {
		var carry uint64
		total, carry = bits.Add64(total, value, 0)
		if carry != 0 {
			return 0, 0, false
		}
	}
	if total == 0 {
		return 0, 0, false
	}
	return b.damageAudit.totals[player], total, true
}

func (b *AdventureBattle) AdventureDamagePending() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.damageAudit
	if a == nil || a.unknown {
		return false
	}
	return a.current != nil && (!a.current.sealed || (a.closing != nil && !a.closing.sealed))
}

func (b *AdventureBattle) BeginAdventureDamageFinish() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.damageAudit
	if a == nil || a.current == nil || !a.current.armed || a.unknown {
		return false
	}
	a.finishing = true
	return true
}
func (b *AdventureBattle) AdventureDamageFinishing() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.damageAudit != nil && b.damageAudit.finishing
}

func (b *AdventureBattle) EndAdventureDamageFinish() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.damageAudit != nil {
		b.damageAudit.finishing = false
	}
}

func (b *AdventureBattle) AdventureDamageLastSequence(token string) (uint32, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.damageStageLocked(token)
	if s == nil {
		return 0, false
	}
	return s.last, true
}
