package match

import "sync"

// This is an UNCONNECTED prototype. No production dispatcher supplies these
// facts. HostPort must be retained exclusively by a future independent server
// simulation/rule adapter. Authenticated client reports, mirror/replay events,
// and a caller's assertion that something was "verified" are NOT such an adapter.
// The ledger proves consistency conditional on that adapter's complete facts;
// it does not prove geometry, collision, damage rules, or physical client state.

type WebAnticheatFVerdict uint8

const (
	WebAnticheatFUnknown WebAnticheatFVerdict = iota
	WebAnticheatFConfirmed
	WebAnticheatFDuplicate
	WebAnticheatFProvenViolation
)

type WebAnticheatFResult struct {
	Verdict    WebAnticheatFVerdict
	Historical bool // retained old-stage evidence; never affects the current stage
}

// Limits are conservative prototype budgets, not native protocol limits. There
// is no eviction of live reservations. Exhaustion fails closed to Unknown.
const (
	WebAnticheatFMaxMatches = 4
	WebAnticheatFMaxActors  = 8
	WebAnticheatFMaxNPCs    = 64
	WebAnticheatFMaxBombs   = 64
	WebAnticheatFMaxCauses  = 256
	WebAnticheatFMaxGrants  = 16
)

type WebAnticheatFScope struct {
	Room  uint16
	Match uint64 // host-assigned strictly increasing registry epoch, not native GameID
}

type WebAnticheatFKey struct {
	Entity uint64 // independently allocated instance, never type/style/player ID
	Life   uint32 // spawn/revival generation; zero means unavailable
}

type WebAnticheatFClaimKind uint8

const (
	WebAnticheatFNPCDeath WebAnticheatFClaimKind = iota + 1
	WebAnticheatFNPCSpawn
	WebAnticheatFNPCTransform
	WebAnticheatFNPCDespawn
	WebAnticheatFBombPlace
	WebAnticheatFBombKick
	WebAnticheatFBombExplode
	WebAnticheatFBombDestroy
)

type WebAnticheatFClaim struct {
	Scope      WebAnticheatFScope
	Stage      uint64
	Key        WebAnticheatFKey
	Kind       WebAnticheatFClaimKind
	Cause      uint64
	Step       uint64
	Owner      uint16
	Appearance uint32 // type/style is compared as content; it is never an identity
	Report     uint64 // correlation only; deliberately unused for deduplication
}

// Reporter is an in-process connection binding, minted by HostPort. It must not
// be decoded from the wire. Its fields are private and confer no fact authority.
type WebAnticheatFReporter struct {
	scope      WebAnticheatFScope
	actor      uint16
	connection uint64
	authority  uint64
	registry   *WebAnticheatFRegistry // bind this in-process handle to its issuer
}

type WebAnticheatFClaimPort interface {
	Evaluate(WebAnticheatFReporter, WebAnticheatFClaim) WebAnticheatFResult
	Snapshot() WebAnticheatFSnapshot
}

type WebAnticheatFHostPort interface {
	Record(WebAnticheatFFact) WebAnticheatFFactResult
	CloseStep(stage, step, sequence uint64) WebAnticheatFFactResult
	Reporter(actor uint16) (WebAnticheatFReporter, bool)
	CloseMatch()
}

type WebAnticheatFFactResult uint8

const (
	WebAnticheatFApplied WebAnticheatFFactResult = iota
	WebAnticheatFAlreadyApplied
	WebAnticheatFNeedDependency
	WebAnticheatFInvalidFact
	WebAnticheatFResourceLimited
	WebAnticheatFStaleFact
)

type WebAnticheatFFactKind uint8

const (
	WebAnticheatFBeginStage WebAnticheatFFactKind = iota + 1
	WebAnticheatFSealStage
	WebAnticheatFRegisterCause
	WebAnticheatFApplyCause
	WebAnticheatFSetCapacity
	WebAnticheatFGrantCapacity
	WebAnticheatFExpireCapacity
	WebAnticheatFReconnect
	WebAnticheatFHandoff
)

type WebAnticheatFCauseKind uint8

const (
	WebAnticheatFSpawn WebAnticheatFCauseKind = iota + 1
	WebAnticheatFDamage
	WebAnticheatFScriptDeath
	WebAnticheatFTransform
	WebAnticheatFDespawn
	WebAnticheatFPlace
	WebAnticheatFKick
	WebAnticheatFNatural
	WebAnticheatFChain
	WebAnticheatFDestroy
)

// Cause is an independent host model action, not a claim or a proof token.
// Parent identifies a summoned NPC's parent or a chain explosion's source.
// Spawn Value is initial HP; Damage Value is rule-computed damage. Transform
// preserves HP in this small model. Until is the bomb's absolute fuse step;
// Kick Until is the independently computed landing step (zero means grounded).
// Actor is the legitimate action reporter (zero for an environmental action).
// ScriptDeath assumes a separately validated script transition in the missing
// adapter; this ledger cannot turn an arbitrary script name into evidence.
type WebAnticheatFCause struct {
	ID         uint64
	Kind       WebAnticheatFCauseKind
	Key        WebAnticheatFKey
	Parent     WebAnticheatFKey
	Actor      uint16
	Owner      uint16
	Appearance uint32
	Value      uint32
	Until      uint64
}

// Record is a sequenced HOST stream. Every game transition needs a registered
// cause and a subsequent ApplyCause reference. There is no claim-supplied proof
// boolean. Sequence continuity does not prove the adapter observed every real
// event: that completeness obligation remains outside this prototype.
type WebAnticheatFFact struct {
	Sequence  uint64
	Stage     uint64
	Step      uint64
	Kind      WebAnticheatFFactKind
	Cause     WebAnticheatFCause
	Reference uint64 // cause ID or capacity grant ID
	Actor     uint16
	Value     uint32
	Until     uint64
}

type WebAnticheatFSnapshot struct {
	Available    bool
	Stage        uint64
	Sealed       bool
	ClosedStep   uint64
	NPCDeaths    uint32
	NPCRecords   int
	BombRecords  int
	ActiveBombs  int
	CauseRecords int
	GrantRecords int
	Sequence     uint64
}

type webAnticheatFActor struct {
	id         uint16
	connection uint64
}
type webAnticheatFCapacity struct {
	known bool
	base  uint32
}
type webAnticheatFGrant struct {
	id      uint64
	actor   uint16
	value   uint32
	until   uint64
	expired bool
}
type webAnticheatFNPC struct {
	key        WebAnticheatFKey
	appearance uint32
	hp         uint32
	terminal   bool
	death      uint64
	reported   bool
}
type webAnticheatFBomb struct {
	key        WebAnticheatFKey
	owner      uint16
	appearance uint32
	fuse       uint64
	landing    uint64
	terminal   uint64
	exploded   bool
	reported   bool
}
type webAnticheatFCauseRecord struct {
	cause    WebAnticheatFCause
	step     uint64
	applied  uint64
	outcome  WebAnticheatFClaimKind // zero means a closed negative result
	reported bool
	negative bool // only explicit nonlethal damage or full-capacity placement
}
type webAnticheatFStage struct {
	epoch          uint64
	sealed         bool
	closedStep     uint64
	closedSequence uint64
	deaths         uint32
	npcs           [WebAnticheatFMaxNPCs]webAnticheatFNPC
	npcCount       int
	bombs          [WebAnticheatFMaxBombs]webAnticheatFBomb
	bombCount      int
	causes         [WebAnticheatFMaxCauses]webAnticheatFCauseRecord
	causeCount     int
	grants         [WebAnticheatFMaxGrants]webAnticheatFGrant
	grantCount     int
	capacity       [WebAnticheatFMaxActors]webAnticheatFCapacity
}
type webAnticheatFMatch struct {
	active     bool
	scope      WebAnticheatFScope
	actors     [WebAnticheatFMaxActors]webAnticheatFActor
	actorCount int
	arbitrator uint16
	authority  uint64
	stages     [2]webAnticheatFStage
	current    int
	last       uint64
	observed   uint64
	step       uint64
	receipts   [16]WebAnticheatFFact
}

// Registry bounds all retained matches as well as their internal ledgers. A
// monotonically increasing host epoch prevents ABA after a slot is reclaimed.
// Callers must also bound the number of handles they retain; a registry cannot
// bound arbitrary caller-owned references. There are no maps, bodies or logs.
type WebAnticheatFRegistry struct {
	mu      sync.Mutex
	highest uint64
	matches [WebAnticheatFMaxMatches]webAnticheatFMatch
}
type webAnticheatFClaimHandle struct {
	registry *WebAnticheatFRegistry
	slot     int
	epoch    uint64
}
type webAnticheatFHostHandle struct {
	registry *WebAnticheatFRegistry
	slot     int
	epoch    uint64
}

func (r *WebAnticheatFRegistry) Open(scope WebAnticheatFScope, actors []uint16, arbitrator uint16) (WebAnticheatFClaimPort, WebAnticheatFHostPort, WebAnticheatFFactResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if scope.Room == 0 || scope.Match == 0 || scope.Match <= r.highest || len(actors) == 0 || len(actors) > WebAnticheatFMaxActors {
		return nil, nil, WebAnticheatFInvalidFact
	}
	m := webAnticheatFMatch{active: true, scope: scope, actorCount: len(actors), arbitrator: arbitrator, authority: 1}
	for i, actor := range actors {
		if actor == 0 {
			return nil, nil, WebAnticheatFInvalidFact
		}
		for j := 0; j < i; j++ {
			if actors[j] == actor {
				return nil, nil, WebAnticheatFInvalidFact
			}
		}
		m.actors[i] = webAnticheatFActor{id: actor, connection: 1}
	}
	if m.actor(arbitrator) < 0 {
		return nil, nil, WebAnticheatFInvalidFact
	}
	for i := range r.matches {
		if !r.matches[i].active {
			r.matches[i] = m
			r.highest = scope.Match
			return &webAnticheatFClaimHandle{r, i, scope.Match}, &webAnticheatFHostHandle{r, i, scope.Match}, WebAnticheatFApplied
		}
	}
	return nil, nil, WebAnticheatFResourceLimited
}

func (m *webAnticheatFMatch) actor(id uint16) int {
	for i := 0; i < m.actorCount; i++ {
		if m.actors[i].id == id {
			return i
		}
	}
	return -1
}
func (m *webAnticheatFMatch) stage(epoch uint64) *webAnticheatFStage {
	for i := range m.stages {
		if epoch != 0 && m.stages[i].epoch == epoch {
			return &m.stages[i]
		}
	}
	return nil
}
func (s *webAnticheatFStage) cause(id uint64) *webAnticheatFCauseRecord {
	for i := 0; i < s.causeCount; i++ {
		if s.causes[i].cause.ID == id {
			return &s.causes[i]
		}
	}
	return nil
}
func (s *webAnticheatFStage) npc(key WebAnticheatFKey) *webAnticheatFNPC {
	for i := 0; i < s.npcCount; i++ {
		if s.npcs[i].key == key {
			return &s.npcs[i]
		}
	}
	return nil
}
func (s *webAnticheatFStage) bomb(key WebAnticheatFKey) *webAnticheatFBomb {
	for i := 0; i < s.bombCount; i++ {
		if s.bombs[i].key == key {
			return &s.bombs[i]
		}
	}
	return nil
}
func (s *webAnticheatFStage) active(owner uint16) uint32 {
	var n uint32
	for i := 0; i < s.bombCount; i++ {
		if s.bombs[i].terminal == 0 && s.bombs[i].owner == owner {
			n++
		}
	}
	return n
}
func (s *webAnticheatFStage) missingTerminal(step uint64) bool {
	for i := 0; i < s.bombCount; i++ {
		b := &s.bombs[i]
		if b.terminal == 0 && step >= b.fuse && step >= b.landing {
			return true
		}
	}
	return false
}
func (h *webAnticheatFHostHandle) match() *webAnticheatFMatch {
	m := &h.registry.matches[h.slot]
	if !m.active || m.scope.Match != h.epoch {
		return nil
	}
	return m
}
func (h *webAnticheatFClaimHandle) match() *webAnticheatFMatch {
	m := &h.registry.matches[h.slot]
	if !m.active || m.scope.Match != h.epoch {
		return nil
	}
	return m
}

func (h *webAnticheatFHostHandle) Reporter(actor uint16) (WebAnticheatFReporter, bool) {
	h.registry.mu.Lock()
	defer h.registry.mu.Unlock()
	m := h.match()
	if m == nil {
		return WebAnticheatFReporter{}, false
	}
	i := m.actor(actor)
	if i < 0 {
		return WebAnticheatFReporter{}, false
	}
	return WebAnticheatFReporter{m.scope, actor, m.actors[i].connection, m.authority, h.registry}, true
}

func (h *webAnticheatFHostHandle) CloseMatch() {
	h.registry.mu.Lock()
	defer h.registry.mu.Unlock()
	if m := h.match(); m != nil {
		*m = webAnticheatFMatch{}
	}
}

func (h *webAnticheatFHostHandle) CloseStep(stage, step, sequence uint64) WebAnticheatFFactResult {
	h.registry.mu.Lock()
	defer h.registry.mu.Unlock()
	m := h.match()
	if m == nil {
		return WebAnticheatFStaleFact
	}
	s := &m.stages[m.current]
	if s.epoch != stage || stage == 0 || step == 0 || step < m.step || step < s.closedStep || sequence != m.last || m.observed != m.last {
		return WebAnticheatFNeedDependency
	}
	// A registered action without its application is a known incomplete input.
	for i := 0; i < s.causeCount; i++ {
		if s.causes[i].applied == 0 {
			return WebAnticheatFNeedDependency
		}
	}
	if !s.sealed && s.missingTerminal(step) {
		return WebAnticheatFNeedDependency
	}
	s.closedStep, s.closedSequence, m.step = step, sequence, step
	return WebAnticheatFApplied
}

func (h *webAnticheatFHostHandle) Record(f WebAnticheatFFact) WebAnticheatFFactResult {
	h.registry.mu.Lock()
	defer h.registry.mu.Unlock()
	m := h.match()
	if m == nil {
		return WebAnticheatFStaleFact
	}
	if f.Sequence == 0 || f.Step == 0 {
		return WebAnticheatFInvalidFact
	}
	if f.Sequence <= m.last {
		old := m.receipts[f.Sequence%uint64(len(m.receipts))]
		if old.Sequence != f.Sequence {
			return WebAnticheatFStaleFact
		}
		if old != f {
			return WebAnticheatFInvalidFact
		}
		return WebAnticheatFAlreadyApplied
	}
	if f.Sequence > m.observed {
		m.observed = f.Sequence
	}
	if f.Sequence != m.last+1 {
		return WebAnticheatFNeedDependency
	}
	if f.Step < m.step {
		return WebAnticheatFInvalidFact
	}
	result := m.apply(f)
	if result == WebAnticheatFApplied {
		m.last, m.step = f.Sequence, f.Step
		m.receipts[f.Sequence%uint64(len(m.receipts))] = f
	}
	return result
}

func (m *webAnticheatFMatch) apply(f WebAnticheatFFact) WebAnticheatFFactResult {
	s := &m.stages[m.current]
	if f.Kind == WebAnticheatFBeginStage {
		if f.Stage == 0 || f.Stage <= s.epoch || (s.epoch != 0 && !s.sealed) {
			return WebAnticheatFInvalidFact
		}
		if s.epoch != 0 {
			m.current = 1 - m.current
		}
		m.stages[m.current] = webAnticheatFStage{epoch: f.Stage}
		return WebAnticheatFApplied
	}
	if f.Stage == 0 || f.Stage != s.epoch {
		return WebAnticheatFStaleFact
	}
	if f.Kind == WebAnticheatFReconnect || f.Kind == WebAnticheatFHandoff {
		i := m.actor(f.Actor)
		if i < 0 {
			return WebAnticheatFInvalidFact
		}
		if f.Kind == WebAnticheatFReconnect {
			if m.actors[i].connection == ^uint64(0) {
				return WebAnticheatFResourceLimited
			}
			m.actors[i].connection++
		} else {
			if m.authority == ^uint64(0) {
				return WebAnticheatFResourceLimited
			}
			m.arbitrator, m.authority = f.Actor, m.authority+1
		}
		return WebAnticheatFApplied
	}
	if s.sealed {
		return WebAnticheatFStaleFact
	}
	// Once a step is closed, later facts must be strictly newer. Otherwise a
	// previous ProvenViolation could be invalidated by a retroactive grant/hit.
	if f.Step <= s.closedStep {
		return WebAnticheatFInvalidFact
	}
	switch f.Kind {
	case WebAnticheatFSealStage:
		for i := 0; i < s.causeCount; i++ {
			if s.causes[i].applied == 0 {
				return WebAnticheatFNeedDependency
			}
		}
		s.sealed = true // match/stage teardown releases the scene, not a player claim
		return WebAnticheatFApplied
	case WebAnticheatFRegisterCause:
		c := f.Cause
		if c.ID == 0 || c.Key.Entity == 0 || c.Key.Life == 0 || (c.Parent.Entity == 0) != (c.Parent.Life == 0) || c.Kind < WebAnticheatFSpawn || c.Kind > WebAnticheatFDestroy || (c.Actor != 0 && m.actor(c.Actor) < 0) {
			return WebAnticheatFInvalidFact
		}
		if s.cause(c.ID) != nil {
			return WebAnticheatFInvalidFact
		}
		if s.causeCount == len(s.causes) {
			return WebAnticheatFResourceLimited
		}
		s.causes[s.causeCount] = webAnticheatFCauseRecord{cause: c, step: f.Step}
		s.causeCount++
		return WebAnticheatFApplied
	case WebAnticheatFApplyCause:
		c := s.cause(f.Reference)
		if c == nil {
			return WebAnticheatFNeedDependency
		}
		if c.applied != 0 || f.Step != c.step {
			return WebAnticheatFInvalidFact
		}
		result := m.applyCause(s, c)
		if result == WebAnticheatFApplied {
			c.applied = f.Sequence
		}
		return result
	case WebAnticheatFSetCapacity:
		i := m.actor(f.Actor)
		if i < 0 || f.Value > WebAnticheatFMaxBombs {
			return WebAnticheatFInvalidFact
		}
		s.capacity[i] = webAnticheatFCapacity{known: true, base: f.Value}
		return WebAnticheatFApplied
	case WebAnticheatFGrantCapacity:
		if m.actor(f.Actor) < 0 || f.Reference == 0 || f.Value == 0 || f.Value > WebAnticheatFMaxBombs || f.Until <= f.Step {
			return WebAnticheatFInvalidFact
		}
		for i := 0; i < s.grantCount; i++ {
			if s.grants[i].id == f.Reference {
				return WebAnticheatFInvalidFact
			}
		}
		if s.grantCount == len(s.grants) {
			return WebAnticheatFResourceLimited
		}
		s.grants[s.grantCount] = webAnticheatFGrant{f.Reference, f.Actor, f.Value, f.Until, false}
		s.grantCount++
		return WebAnticheatFApplied
	case WebAnticheatFExpireCapacity:
		for i := 0; i < s.grantCount; i++ {
			g := &s.grants[i]
			if g.id == f.Reference {
				if f.Step < g.until {
					return WebAnticheatFInvalidFact
				}
				g.expired = true
				return WebAnticheatFApplied
			}
		}
		return WebAnticheatFNeedDependency
	}
	return WebAnticheatFInvalidFact
}

func (m *webAnticheatFMatch) applyCause(s *webAnticheatFStage, record *webAnticheatFCauseRecord) WebAnticheatFFactResult {
	c := record.cause
	if c.Kind <= WebAnticheatFDespawn {
		n := s.npc(c.Key)
		if c.Kind == WebAnticheatFSpawn {
			if n != nil || c.Value == 0 || c.Appearance == 0 {
				return WebAnticheatFInvalidFact
			}
			if c.Parent.Entity != 0 {
				parent := s.npc(c.Parent)
				if parent == nil || parent.terminal {
					return WebAnticheatFNeedDependency
				}
			}
			for i := 0; i < s.npcCount; i++ {
				previous := &s.npcs[i]
				if previous.key.Entity == c.Key.Entity && (!previous.terminal || previous.key.Life >= c.Key.Life) {
					return WebAnticheatFInvalidFact
				}
			}
			if s.npcCount == len(s.npcs) {
				return WebAnticheatFResourceLimited
			}
			s.npcs[s.npcCount] = webAnticheatFNPC{key: c.Key, appearance: c.Appearance, hp: c.Value}
			s.npcCount++
			record.outcome = WebAnticheatFNPCSpawn
			return WebAnticheatFApplied
		}
		if n == nil {
			return WebAnticheatFNeedDependency
		}
		if n.terminal {
			return WebAnticheatFInvalidFact
		}
		if c.Kind != WebAnticheatFTransform {
			if c.Appearance != 0 && c.Appearance != n.appearance {
				return WebAnticheatFInvalidFact
			}
			record.cause.Appearance = n.appearance // capture, never trust an inconsistent type
		}
		switch c.Kind {
		case WebAnticheatFDamage:
			if c.Value == 0 {
				return WebAnticheatFInvalidFact
			}
			if c.Value < n.hp {
				n.hp -= c.Value
				record.negative = true
				return WebAnticheatFApplied
			}
			n.hp = 0
		case WebAnticheatFScriptDeath:
			n.hp = 0
		case WebAnticheatFTransform:
			if c.Appearance == 0 {
				return WebAnticheatFInvalidFact
			}
			n.appearance, record.outcome = c.Appearance, WebAnticheatFNPCTransform
			return WebAnticheatFApplied
		case WebAnticheatFDespawn:
			n.terminal, record.outcome = true, WebAnticheatFNPCDespawn
			return WebAnticheatFApplied
		}
		n.terminal, n.death = true, c.ID
		s.deaths++ // bounded by retained NPC records; a report never increments this
		record.outcome = WebAnticheatFNPCDeath
		return WebAnticheatFApplied
	}
	b := s.bomb(c.Key)
	if c.Kind == WebAnticheatFPlace {
		owner := m.actor(c.Owner)
		if owner < 0 || c.Appearance == 0 || c.Until <= record.step || b != nil {
			return WebAnticheatFInvalidFact
		}
		for i := 0; i < s.bombCount; i++ {
			previous := &s.bombs[i]
			if previous.key.Entity == c.Key.Entity && (previous.terminal == 0 || previous.key.Life >= c.Key.Life) {
				return WebAnticheatFInvalidFact
			}
		}
		if !s.capacity[owner].known {
			return WebAnticheatFNeedDependency
		}
		// An expired grounded bomb proves that the supplied terminal stream is
		// incomplete. Keep its reservation, but do not turn that missing fact
		// into a full-capacity accusation against a later placement.
		if s.missingTerminal(record.step) {
			return WebAnticheatFNeedDependency
		}
		capacity := uint64(s.capacity[owner].base)
		for i := 0; i < s.grantCount; i++ {
			g := s.grants[i]
			if g.actor == c.Owner && !g.expired && record.step < g.until {
				capacity += uint64(g.value)
			}
		}
		if uint64(s.active(c.Owner)) >= capacity {
			record.negative = true
			return WebAnticheatFApplied
		}
		if s.bombCount == len(s.bombs) {
			return WebAnticheatFResourceLimited
		}
		s.bombs[s.bombCount] = webAnticheatFBomb{key: c.Key, owner: c.Owner, appearance: c.Appearance, fuse: c.Until}
		s.bombCount++
		record.outcome = WebAnticheatFBombPlace
		return WebAnticheatFApplied
	}
	if b == nil {
		return WebAnticheatFNeedDependency
	}
	if b.terminal != 0 {
		return WebAnticheatFInvalidFact
	}
	if c.Owner != b.owner {
		return WebAnticheatFInvalidFact
	}
	if c.Appearance != 0 && c.Appearance != b.appearance {
		return WebAnticheatFInvalidFact
	}
	record.cause.Appearance = b.appearance
	if c.Kind == WebAnticheatFKick {
		if c.Until != 0 && c.Until < record.step {
			return WebAnticheatFInvalidFact
		}
		b.landing, record.outcome = c.Until, WebAnticheatFBombKick
		return WebAnticheatFApplied
	}
	if c.Kind == WebAnticheatFNatural {
		if record.step < b.fuse || record.step < b.landing {
			return WebAnticheatFInvalidFact
		}
	} else if c.Kind == WebAnticheatFChain {
		parent := s.bomb(c.Parent)
		if parent == nil || parent.terminal == 0 || !parent.exploded {
			return WebAnticheatFNeedDependency
		}
		if record.step < b.landing {
			return WebAnticheatFInvalidFact
		}
	} else if c.Kind != WebAnticheatFDestroy {
		return WebAnticheatFInvalidFact
	}
	b.terminal, b.exploded = c.ID, c.Kind != WebAnticheatFDestroy
	record.outcome = WebAnticheatFBombDestroy
	if b.exploded {
		record.outcome = WebAnticheatFBombExplode
	}
	return WebAnticheatFApplied // one terminal transition removes one reservation
}

func (h *webAnticheatFClaimHandle) Snapshot() WebAnticheatFSnapshot {
	h.registry.mu.Lock()
	defer h.registry.mu.Unlock()
	m := h.match()
	if m == nil {
		return WebAnticheatFSnapshot{}
	}
	s := &m.stages[m.current]
	active := 0
	if !s.sealed {
		for i := 0; i < s.bombCount; i++ {
			if s.bombs[i].terminal == 0 {
				active++
			}
		}
	}
	return WebAnticheatFSnapshot{true, s.epoch, s.sealed, s.closedStep, s.deaths, s.npcCount, s.bombCount, active, s.causeCount, s.grantCount, m.last}
}

func (h *webAnticheatFClaimHandle) Evaluate(reporter WebAnticheatFReporter, claim WebAnticheatFClaim) WebAnticheatFResult {
	h.registry.mu.Lock()
	defer h.registry.mu.Unlock()
	unknown := WebAnticheatFResult{Verdict: WebAnticheatFUnknown}
	m := h.match()
	if m == nil || reporter.registry != h.registry || reporter.scope != m.scope || claim.Scope != m.scope {
		return unknown
	}
	i := m.actor(reporter.actor)
	if i < 0 || reporter.connection != m.actors[i].connection || reporter.authority != m.authority {
		return unknown
	}
	if claim.Key.Entity == 0 || claim.Key.Life == 0 || claim.Cause == 0 || claim.Step == 0 || claim.Appearance == 0 || claim.Kind < WebAnticheatFNPCDeath || claim.Kind > WebAnticheatFBombDestroy {
		return unknown
	}
	if claim.Kind >= WebAnticheatFBombPlace && claim.Owner == 0 {
		return unknown
	}
	s := m.stage(claim.Stage)
	if s == nil {
		return unknown
	}
	c := s.cause(claim.Cause)
	if c == nil || c.applied == 0 || c.applied > s.closedSequence || c.step > s.closedStep {
		return unknown
	}
	// The whole proof must identify this action, not merely a coincidentally
	// similar type/body. Old fields that cannot name it remain Unknown above.
	result := WebAnticheatFResult{Verdict: WebAnticheatFProvenViolation, Historical: s.epoch != m.stages[m.current].epoch || s.sealed}
	// No production transport adapter preserves historical actor/authority
	// leases here. An old proxy retransmission cannot be convicted by attaching
	// today's lease to it. Production source guards remain a separate requirement.
	if reporter.actor != c.cause.Actor && reporter.actor != m.arbitrator {
		return unknown
	}
	if claim.Key != c.cause.Key || claim.Step != c.step || claim.Owner != c.cause.Owner || claim.Appearance != c.cause.Appearance {
		return result
	}
	if c.negative {
		if (c.cause.Kind == WebAnticheatFDamage && claim.Kind == WebAnticheatFNPCDeath) || (c.cause.Kind == WebAnticheatFPlace && claim.Kind == WebAnticheatFBombPlace) {
			return result
		}
		return unknown
	}
	if c.outcome != claim.Kind {
		return unknown
	}
	reported := &c.reported
	if c.outcome == WebAnticheatFNPCDeath {
		n := s.npc(claim.Key)
		if n == nil || n.death != c.cause.ID {
			return unknown
		}
		reported = &n.reported
	} else if c.outcome == WebAnticheatFBombExplode || c.outcome == WebAnticheatFBombDestroy {
		b := s.bomb(claim.Key)
		if b == nil || b.terminal != c.cause.ID {
			return unknown
		}
		reported = &b.reported
	}
	result.Verdict = WebAnticheatFConfirmed
	if *reported {
		result.Verdict = WebAnticheatFDuplicate
	} else {
		*reported = true
	}
	return result
}
