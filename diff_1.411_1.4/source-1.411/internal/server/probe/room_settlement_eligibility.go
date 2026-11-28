package probe

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Sentinel decisions. Callers compare with errors.Is so a retried settlement
// can distinguish "another decision already owns this game" from a transient
// database failure without inspecting message text.
var (
	errRoomSettlementCommitted  = errors.New("room settlement already committed")
	errRoomSettlementAbandoned  = errors.New("room settlement abandoned")
	errRoomSettlementInProgress = errors.New("room settlement is owned by another attempt")
	errRoomSettlementUnresolved = errors.New("room settlement outcome is unresolved")
)

// roomSettlementGate serializes the reward lifetime of exactly one game.
// A room-wide settlement holds the write side from its first eligibility check
// until its database transaction returns; per-player departure settlements use
// the read side. The abandon/commit decision therefore cannot land between a
// check and its write. The gate deliberately stores no battle pointer, so a
// finished game leaves only a small decision record.
type roomSettlementGate struct {
	mu     sync.RWMutex
	state  roomstate.MatchSettlementState
	roomID uint16
	owner  string
	reason string
	// departures holds the server-issued frozen contexts that were captured
	// while this game was still Pending. A claimed game accepts only one of
	// these exact tokens for an individual settlement; a context built later
	// (or a look-alike with the same game/UIN/battle) must not authorize a new
	// transaction after the room-wide claim exists.
	departures map[*departureRewardContext]struct{}
}

// roomSettlementLease owns the write side of one game's gate. The caller must
// finish it exactly once, after the database transaction returned.
type roomSettlementLease struct {
	server *Server
	gate   *roomSettlementGate
	owner  string
	room   *roomstate.State
	gameID uint32
	done   bool
	// recovering marks a lease taken only from the sealed Unresolved state by
	// the exact original owner. Keep restores that seal instead of leaving an
	// open claim behind.
	recovering bool
	// cleanupOnly serializes a void-only recovery of an Abandoned game. It
	// never changes the decision.
	cleanupOnly bool
}

// roomSettlementRecipient is the frozen identity of one reward recipient: the
// account and the exact per-stage event its settlement transaction claimed.
type roomSettlementRecipient struct {
	UIN    uint32
	Stage  uint32
	Player uint16
}

const roomSettlementGateLimit = 65536

func (gate *roomSettlementGate) eligibilityLocked() error {
	switch gate.state {
	case roomstate.MatchSettlementPending:
		return nil
	case roomstate.MatchSettlementClaimed:
		return errRoomSettlementInProgress
	case roomstate.MatchSettlementCommitted:
		return errRoomSettlementCommitted
	case roomstate.MatchSettlementAbandoned:
		return errRoomSettlementAbandoned
	case roomstate.MatchSettlementUnresolved:
		return errRoomSettlementUnresolved
	default:
		// Reserved records exist only between the capacity reservation and the
		// completed StartMatch. They authorize nothing.
		return fmt.Errorf("match settlement is not authorized before the authoritative start")
	}
}

// settlementGate returns the gate created by the authoritative match start.
// It never creates a missing gate: a late reward entry cannot authorize itself.
func (server *Server) settlementGate(gameID uint32) *roomSettlementGate {
	if server == nil || gameID == 0 {
		return nil
	}
	server.settlementMu.Lock()
	defer server.settlementMu.Unlock()
	return server.settlementGates[gameID]
}

// reserveRoomSettlementGate runs before the real StartMatch transition. It
// reserves the bounded capacity and a decision record, but the record stays
// Reserved until the room transition actually completed, so a failed start can
// never leave an authorizing gate behind.
func (server *Server) reserveRoomSettlementGate(roomID uint16, gameID uint32) error {
	if server == nil || gameID == 0 {
		return fmt.Errorf("match settlement gate requires an authoritative game ID")
	}
	server.settlementMu.Lock()
	defer server.settlementMu.Unlock()
	if server.settlementGates == nil {
		server.settlementGates = make(map[uint32]*roomSettlementGate)
	}
	if server.settlementGates[gameID] != nil {
		return fmt.Errorf("game %d already has a settlement record", gameID)
	}
	if !server.pruneSettlementGatesLocked() {
		return fmt.Errorf("game %d settlement gate capacity exhausted", gameID)
	}
	server.settlementGates[gameID] = &roomSettlementGate{state: roomstate.MatchSettlementReserved, roomID: roomID}
	return nil
}

// activateRoomSettlementGate runs only after the real StartMatch returned
// successfully. Every other transition into an authorizing state is refused.
func (server *Server) activateRoomSettlementGate(gameID uint32) error {
	gate := server.settlementGate(gameID)
	if gate == nil {
		return fmt.Errorf("game %d has no reserved settlement gate", gameID)
	}
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if gate.state != roomstate.MatchSettlementReserved {
		return fmt.Errorf("game %d settlement gate is not a reserved start", gameID)
	}
	gate.state = roomstate.MatchSettlementPending
	return nil
}

// discardRoomSettlementGate releases only an unactivated reservation. It is
// used when the real StartMatch failed, so no reward entry may claim it.
func (server *Server) discardRoomSettlementGate(gameID uint32) {
	if server == nil || gameID == 0 {
		return
	}
	server.settlementMu.Lock()
	defer server.settlementMu.Unlock()
	gate := server.settlementGates[gameID]
	if gate == nil {
		return
	}
	gate.mu.Lock()
	reserved := gate.state == roomstate.MatchSettlementReserved
	gate.mu.Unlock()
	if reserved {
		delete(server.settlementGates, gameID)
	}
}

// ensureRoomSettlementGate materializes an already-started game's gate for
// fixtures that drive World.StartMatch directly. Production starts reserve
// before the transition and activate after it; it never materializes a gate.
func (server *Server) ensureRoomSettlementGate(gameID uint32) error {
	if server == nil || gameID == 0 {
		return fmt.Errorf("match settlement gate requires an authoritative game ID")
	}
	if server.settlementGate(gameID) != nil {
		return nil
	}
	if err := server.reserveRoomSettlementGate(0, gameID); err != nil {
		return err
	}
	return server.activateRoomSettlementGate(gameID)
}

// pruneSettlementGatesLocked removes only records that cannot authorize or
// still describe a live game, and reports whether one more gate may be
// created. The liveness checks run without the gate mutex, then the decision
// is re-verified under the same lock a writer must hold to claim the record.
// TryLock never waits for a writer that is inside its database transaction, so
// this cannot turn the map lock into a database wait. A pending record is
// closed before its entry is dropped, so a caller that already holds the
// object sees a terminal decision instead of an open write.
func (server *Server) pruneSettlementGatesLocked() bool {
	if len(server.settlementGates) < roomSettlementGateLimit {
		return true
	}
	for gameID, gate := range server.settlementGates {
		if !server.settlementGateReclaimable(gameID, gate) {
			continue
		}
		if hook := server.settlementPruneHook; hook != nil {
			hook(gameID)
		}
		if !gate.mu.TryLock() {
			// A writer holds the gate: it is an active claim, not a candidate.
			continue
		}
		reclaim := false
		if server.settlementGates[gameID] == gate {
			switch gate.state {
			case roomstate.MatchSettlementCommitted, roomstate.MatchSettlementAbandoned:
				reclaim = true
			case roomstate.MatchSettlementPending:
				// Still Pending under the final lock: no writer claimed it in
				// the decision window, so closing it cannot cancel a live write.
				gate.state = roomstate.MatchSettlementAbandoned
				gate.owner = ""
				gate.reason = "reclaimed_inactive_game"
				reclaim = true
			}
		}
		gate.mu.Unlock()
		if !reclaim {
			continue
		}
		delete(server.settlementGates, gameID)
		delete(server.settlementCommitted, gameID)
		delete(server.settlementRecoveries, gameID)
		if len(server.settlementGates) < roomSettlementGateLimit {
			return true
		}
	}
	return len(server.settlementGates) < roomSettlementGateLimit
}

func (server *Server) settlementGateReclaimable(gameID uint32, gate *roomSettlementGate) bool {
	// This runs while the global settlement map lock is held. TryRLock keeps a
	// writer that is inside its database transaction from turning that map lock
	// into a database wait; a gate that cannot be read here is an active claim
	// and is therefore not reclaimable.
	if !gate.mu.TryRLock() {
		return false
	}
	state, roomID := gate.state, gate.roomID
	gate.mu.RUnlock()
	if _, err := server.competitiveBattle(gameID); err == nil {
		return false
	}
	if _, err := server.adventureBattle(gameID); err == nil {
		return false
	}
	if record := server.settlementRecoveries[gameID]; record != nil && record.Reason == "void_pending" {
		// Keep both the authoritative gate and the small cleanup evidence until
		// the unpaid escrow is actually voided.
		return false
	}
	switch state {
	case roomstate.MatchSettlementCommitted, roomstate.MatchSettlementAbandoned:
		return true
	case roomstate.MatchSettlementPending:
		// An unknown room identity is never reclaimable: it may still be an
		// active game whose room record has not been captured.
		if roomID == 0 {
			return false
		}
		if _, running := server.competitiveCompletions.Load(gameID); running {
			return false
		}
		state, exists := server.worldState().Room(roomID)
		if !exists {
			return true
		}
		return state.Snapshot().ActiveGameID != gameID
	default:
		// Claimed is an owner's live/unknown retry; Reserved is a start in
		// flight. Neither may be evicted.
		return false
	}
}

func (server *Server) newRoomSettlementOwner(roomID uint16, gameID uint32) string {
	return fmt.Sprintf("room-%d-game-%d-attempt-%d", roomID, gameID, server.settlementOwners.Add(1))
}

// beginRoomSettlementWrite is the only way to authorize a room-wide reward
// write. It holds the exclusive gate until the caller reports the transaction
// outcome, so a concurrent departure or a second terminal cannot interleave.
// A missing gate is never rebuilt: it fails closed.
func (server *Server) beginRoomSettlementWrite(gameID uint32, owner string, room *roomstate.State) (*roomSettlementLease, error) {
	if gameID == 0 || owner == "" {
		return nil, fmt.Errorf("game %d settlement requires an owner token", gameID)
	}
	gate := server.settlementGate(gameID)
	if gate == nil {
		return nil, fmt.Errorf("game %d has no authoritative settlement gate", gameID)
	}
	gate.mu.Lock()
	switch gate.state {
	case roomstate.MatchSettlementPending:
		gate.state = roomstate.MatchSettlementClaimed
		gate.owner = owner
	case roomstate.MatchSettlementClaimed:
		if gate.owner != owner {
			gate.mu.Unlock()
			return nil, fmt.Errorf("game %d %w", gameID, errRoomSettlementInProgress)
		}
	default:
		err := gate.eligibilityLocked()
		gate.mu.Unlock()
		return nil, fmt.Errorf("game %d %w", gameID, err)
	}
	return &roomSettlementLease{server: server, gate: gate, owner: owner, room: room, gameID: gameID}, nil
}

// beginRoomSettlementRead authorizes one per-player settlement or activity
// pickup. A Pending game is open: before any room-wide terminal claim, the
// ordinary Boss/adventure drop and departure window stays legal. Under a claim,
// only a session carrying its real pre-frozen departure context may finish that
// same player's settlement; an unrelated individual writer (or an activity
// pickup) is refused. Terminal and reserved games never authorize a write.
func (server *Server) beginRoomSettlementRead(gameID uint32, frozen *departureRewardContext) (*roomSettlementGate, error) {
	if gameID == 0 {
		return nil, fmt.Errorf("match reward requires an authoritative game ID")
	}
	gate := server.settlementGate(gameID)
	if gate == nil {
		return nil, fmt.Errorf("game %d has no authoritative settlement gate", gameID)
	}
	gate.mu.RLock()
	switch gate.state {
	case roomstate.MatchSettlementPending:
		return gate, nil
	case roomstate.MatchSettlementClaimed:
		if server.frozenDepartureScoped(gameID, frozen, gate) {
			return gate, nil
		}
	}
	err := gate.eligibilityLocked()
	gate.mu.RUnlock()
	return nil, fmt.Errorf("game %d %w", gameID, err)
}

// registerFrozenDeparture records a departure token only while the game has no
// room-wide claim. A departure that freezes after the claim must not open a new
// independent payment; the claimed room-wide plan is the only payer then.
func (server *Server) registerFrozenDeparture(gameID uint32, frozen *departureRewardContext) bool {
	if server == nil || gameID == 0 || frozen == nil || !frozen.captured {
		return false
	}
	gate := server.settlementGate(gameID)
	if gate == nil {
		return false
	}
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if gate.state != roomstate.MatchSettlementPending {
		return false
	}
	if gate.departures == nil {
		gate.departures = make(map[*departureRewardContext]struct{})
	}
	gate.departures[frozen] = struct{}{}
	return true
}

// registeredFrozenDepartureLocked reports whether this exact frozen token was
// registered before any room-wide claim. The caller holds at least gate.mu's
// read lock.
func registeredFrozenDepartureLocked(gate *roomSettlementGate, frozen *departureRewardContext) bool {
	if gate == nil || frozen == nil {
		return false
	}
	_, ok := gate.departures[frozen]
	return ok
}

// beginRoomSettlementEscrowFinalize authorizes finishing the pre-frozen
// deferred ledger of the original adventure battle. It is not a new per-player
// reward entry: the captured battle object owns the escrow clocks, and the
// rows were frozen while the game was still open. Only an open (no room-wide
// terminal yet) or an already committed game finishes that escrow. A claimed
// game is owned by a writer whose transaction may still be in flight, and an
// unresolved or abandoned game may never pay: both fail closed.
func (server *Server) beginRoomSettlementEscrowFinalize(gameID uint32, captured *match.AdventureBattle) (*roomSettlementGate, error) {
	if gameID == 0 || captured == nil {
		return nil, fmt.Errorf("deferred adventure escrow requires the original battle")
	}
	registered, err := server.adventureBattle(gameID)
	if err != nil || registered != captured {
		return nil, fmt.Errorf("game %d deferred escrow requires the original registered battle", gameID)
	}
	gate := server.settlementGate(gameID)
	if gate == nil {
		return nil, fmt.Errorf("game %d has no authoritative settlement gate", gameID)
	}
	gate.mu.RLock()
	switch gate.state {
	case roomstate.MatchSettlementPending, roomstate.MatchSettlementCommitted:
		return gate, nil
	default:
		state := gate.eligibilityLocked()
		gate.mu.RUnlock()
		return nil, fmt.Errorf("game %d %w", gameID, state)
	}
}

// beginRoomSettlementCleanupRecovery serializes a void-only recovery of an
// Abandoned game whose earlier cleanup failed. It never changes the decision
// and can neither pay nor reopen the game; only a successful unpaid-escrow void
// lets the caller drop the retained evidence.
func (server *Server) beginRoomSettlementCleanupRecovery(gameID uint32, owner string) (*roomSettlementLease, error) {
	if server == nil || gameID == 0 || owner == "" {
		return nil, fmt.Errorf("game %d cleanup recovery requires the original owner token", gameID)
	}
	gate := server.settlementGate(gameID)
	if gate == nil {
		return nil, fmt.Errorf("game %d has no authoritative settlement gate", gameID)
	}
	gate.mu.Lock()
	if gate.state != roomstate.MatchSettlementAbandoned {
		state := gate.state
		gate.mu.Unlock()
		return nil, fmt.Errorf("game %d settlement is not abandoned (state %d)", gameID, state)
	}
	if gate.owner != owner {
		gate.mu.Unlock()
		return nil, fmt.Errorf("game %d %w", gameID, errRoomSettlementInProgress)
	}
	return &roomSettlementLease{server: server, gate: gate, owner: owner, room: server.currentSettlementRoom(0), gameID: gameID, cleanupOnly: true}, nil
}

func releaseRoomSettlementRead(gate *roomSettlementGate) {
	if gate != nil {
		gate.mu.RUnlock()
	}
}

// beginRoomSettlementRecovery takes a recovery-only claim on a sealed
// Unresolved record. It exists for the exact owner captured at seal time and
// only supports probing the same frozen evidence and finalizing an already
// committed (or proven-none) outcome. beginRoomSettlementWrite keeps refusing
// Unresolved, so an ordinary reward writer can never reopen such a game.
func (server *Server) beginRoomSettlementRecovery(gameID uint32, owner string, room *roomstate.State) (*roomSettlementLease, error) {
	if server == nil || gameID == 0 || owner == "" {
		return nil, fmt.Errorf("game %d recovery requires the original owner token", gameID)
	}
	gate := server.settlementGate(gameID)
	if gate == nil {
		return nil, fmt.Errorf("game %d has no authoritative settlement gate", gameID)
	}
	gate.mu.Lock()
	if gate.state != roomstate.MatchSettlementUnresolved {
		state := gate.state
		gate.mu.Unlock()
		if state == roomstate.MatchSettlementClaimed {
			return nil, fmt.Errorf("game %d %w", gameID, errRoomSettlementInProgress)
		}
		return nil, fmt.Errorf("game %d settlement is not sealed unresolved (state %d)", gameID, state)
	}
	if gate.owner != owner {
		gate.mu.Unlock()
		return nil, fmt.Errorf("game %d %w", gameID, errRoomSettlementInProgress)
	}
	gate.state = roomstate.MatchSettlementClaimed
	return &roomSettlementLease{server: server, gate: gate, owner: owner, room: room, gameID: gameID, recovering: true}, nil
}

func (server *Server) markRoomSettlementCommitted(gameID uint32) {
	if server == nil || gameID == 0 {
		return
	}
	server.settlementMu.Lock()
	if server.settlementCommitted == nil {
		server.settlementCommitted = make(map[uint32]time.Time)
	}
	server.settlementCommitted[gameID] = time.Now()
	server.settlementMu.Unlock()
}

func (server *Server) roomSettlementCommittedMarked(gameID uint32) bool {
	if server == nil || gameID == 0 {
		return false
	}
	server.settlementMu.Lock()
	_, ok := server.settlementCommitted[gameID]
	server.settlementMu.Unlock()
	return ok
}

func (server *Server) dropRoomSettlementCommittedMark(gameID uint32) {
	if server == nil || gameID == 0 {
		return
	}
	server.settlementMu.Lock()
	delete(server.settlementCommitted, gameID)
	server.settlementMu.Unlock()
}

func (lease *roomSettlementLease) Commit(room *roomstate.State) {
	if lease == nil || lease.done {
		return
	}
	lease.done = true
	if lease.gate.state == roomstate.MatchSettlementClaimed && lease.gate.owner == lease.owner {
		lease.gate.state = roomstate.MatchSettlementCommitted
		lease.gate.owner = ""
		lease.gate.reason = ""
		lease.gate.departures = nil
	}
	// Record the durable success of this game's room-wide transaction before
	// releasing the gate. An exhausted continuation needs this proof: a
	// per-stage receipt may belong to an earlier departure instead.
	if lease.server != nil {
		lease.server.markRoomSettlementCommitted(lease.gameID)
	}
	// Stamp the captured room before releasing the gate, so an eviction of the
	// gate cannot leave that room record Pending.
	if lease.room != nil {
		_ = lease.room.MarkMatchSettlementCommitted(lease.gameID)
	}
	if room != nil && room != lease.room {
		_ = room.MarkMatchSettlementCommitted(lease.gameID)
	}
	lease.gate.mu.Unlock()
}

// Keep leaves the game claimed by this owner so its own retries proceed while
// a new terminal is refused. Used whenever the durable outcome is unknown.
func (lease *roomSettlementLease) Keep() {
	if lease == nil || lease.done {
		return
	}
	lease.done = true
	if lease.recovering && !lease.cleanupOnly && lease.gate.state == roomstate.MatchSettlementClaimed && lease.gate.owner == lease.owner {
		// An inconclusive recovery probe never leaves an open claim: the
		// record returns to its sealed state with the same owner.
		lease.gate.state = roomstate.MatchSettlementUnresolved
	}
	lease.gate.mu.Unlock()
}

func (lease *roomSettlementLease) Abandon(room *roomstate.State, reason string) {
	if lease == nil || lease.done {
		return
	}
	lease.done = true
	if lease.gate.state == roomstate.MatchSettlementClaimed && lease.gate.owner == lease.owner {
		lease.gate.state = roomstate.MatchSettlementAbandoned
		lease.gate.reason = reason
		lease.gate.departures = nil
	}
	// Stamp the captured room inside the same protected boundary; a gate
	// eviction can then never leave that room record without the decision.
	if lease.room != nil {
		_ = lease.room.AbandonMatchSettlement(lease.gameID, reason)
	}
	if room != nil && room != lease.room {
		_ = room.AbandonMatchSettlement(lease.gameID, reason)
	}
	lease.gate.mu.Unlock()
}

// roomSettlementDecision exposes the terminal decision for one game. It is
// used by independent reward exits (deferred adventure ledgers) so they do not
// pay after an abandon and do not guess an unknown outcome.
func (server *Server) roomSettlementDecision(gameID uint32) (roomstate.MatchSettlementState, bool) {
	gate := server.settlementGate(gameID)
	if gate == nil {
		return roomstate.MatchSettlementPending, false
	}
	gate.mu.RLock()
	defer gate.mu.RUnlock()
	return gate.state, true
}

// currentSettlementRoom captures the authoritative room record for a departing
// session before World removes its membership.
func (server *Server) currentSettlementRoom(roomID uint16) *roomstate.State {
	if server == nil || roomID == 0 {
		return nil
	}
	if state, exists := server.worldState().Room(roomID); exists {
		return state
	}
	return nil
}

// roomSettlementReconcile describes one settlement attempt whose bounded write
// retries are exhausted. The attempt already returned from its last database
// transaction; only then may its durable outcome be inspected.
// roomSettlementClaim builds the server-owned identity of one room-wide
// transaction. A sync/Boss caller without a task key still gets a non-empty
// key derived from the original owner, so an empty or foreign key can never
// match. Individual departures and activities never build a claim.
func (server *Server) roomSettlementClaim(gameID uint32, owner, completionKey string, recipients []roomSettlementRecipient) *persistence.RoomSettlementClaim {
	if server == nil || gameID == 0 || owner == "" || len(recipients) == 0 {
		return nil
	}
	plan := make([]persistence.RoomSettlementRecipient, 0, len(recipients))
	for _, recipient := range recipients {
		if recipient.UIN == 0 || recipient.Stage == 0 {
			return nil
		}
		plan = append(plan, persistence.RoomSettlementRecipient{UIN: recipient.UIN, Stage: recipient.Stage})
	}
	return &persistence.RoomSettlementClaim{GameID: gameID, Owner: owner, CompletionKey: roomSettlementCompletionKey(gameID, owner, completionKey), Recipients: plan}
}

func roomSettlementCompletionKey(gameID uint32, owner, completionKey string) string {
	if completionKey != "" {
		return completionKey
	}
	return fmt.Sprintf("room-%d-owner-%s", gameID, owner)
}

// roomSettlementMarkerState reports whether a durable credential already
// exists for this owner/plan, and whether it is the exact same batch. It is
// used before replacing a failed attempt's frozen scope: only a definitively
// missing marker permits a new plan.
func (server *Server) roomSettlementMarkerState(gameID uint32, owner, completionKey string, recipients []roomSettlementRecipient) (exact, found bool, err error) {
	players, err := server.players()
	if err != nil {
		return false, false, err
	}
	claim := server.roomSettlementClaim(gameID, owner, completionKey, recipients)
	if claim == nil {
		return false, false, fmt.Errorf("cannot build the frozen room settlement plan")
	}
	batch, exists, err := players.RoomSettlementBatch(context.Background(), gameID)
	if err != nil {
		return false, false, err
	}
	if !exists {
		return false, false, nil
	}
	plan := make([]persistence.RoomSettlementRecipient, 0, len(claim.Recipients))
	for _, recipient := range claim.Recipients {
		plan = append(plan, persistence.RoomSettlementRecipient{UIN: recipient.UIN, Stage: recipient.Stage})
	}
	exact = batch.Owner == claim.Owner && batch.CompletionKey == claim.CompletionKey &&
		batch.PlanDigest == persistence.RoomSettlementPlanDigest(plan) && batch.Recipients == len(plan)
	return exact, true, nil
}

// roomSettlementBatchProof is the typed durable proof of THIS room-wide
// transaction. The credential row is written in the same SQL transaction as
// the profiles/stage events, so:
//   - an exact owner + recipient-plan digest + completion key match is All;
//   - a missing row is only None when no frozen recipient has any stage receipt
//     (a departure receipt could otherwise hide this batch's absence);
//   - a conflicting owner/plan/key or any prior receipt is Mixed/Unknown, never
//     All and never a denial;
//   - a read error is Unknown, never None.
func (server *Server) roomSettlementBatchProof(gameID uint32, owner, completionKey string, recipients []roomSettlementRecipient) func() (roomSettlementBatchProof, error) {
	return func() (roomSettlementBatchProof, error) {
		players, err := server.players()
		if err != nil {
			return roomSettlementProofUnknown, err
		}
		batch, found, batchErr := players.RoomSettlementBatch(context.Background(), gameID)
		if batchErr != nil {
			return roomSettlementProofUnknown, batchErr
		}
		expectedKey := roomSettlementCompletionKey(gameID, owner, completionKey)
		plan := make([]persistence.RoomSettlementRecipient, 0, len(recipients))
		for _, recipient := range recipients {
			if recipient.UIN == 0 || recipient.Stage == 0 {
				return roomSettlementProofUnknown, fmt.Errorf("frozen recipient lacks account or stage")
			}
			plan = append(plan, persistence.RoomSettlementRecipient{UIN: recipient.UIN, Stage: recipient.Stage})
		}
		if found {
			if batch.Owner == owner && batch.PlanDigest == persistence.RoomSettlementPlanDigest(plan) && batch.CompletionKey == expectedKey && batch.Recipients == len(plan) {
				return roomSettlementProofAll, nil
			}
			return roomSettlementProofMixed, nil
		}
		// No credential row: prove "none" only when no frozen recipient has a
		// stage receipt at all. A departure's earlier receipt must not be
		// reinterpreted as this batch's absence.
		for _, recipient := range recipients {
			applied, lookupErr := players.MatchRewardEventApplied(context.Background(), recipient.UIN, recipient.Stage)
			if lookupErr != nil {
				return roomSettlementProofUnknown, lookupErr
			}
			if applied {
				return roomSettlementProofMixed, nil
			}
		}
		return roomSettlementProofNone, nil
	}
}

// adventureLedgerProof judges an adventure room terminal from each frozen
// recipient's own finalized ledger row. The final room SQL writes those rows
// (finalized=1) for its live recipients in the same statement batch as the
// profiles; a departure's per-stage receipt is not that row. Adventure does not
// use the competitive batch claim because its final SQL can legitimately expand
// to previously frozen departed escrow rows.
func (server *Server) adventureLedgerProof(gameID uint32, recipients []roomSettlementRecipient) func() (roomSettlementBatchProof, error) {
	return func() (roomSettlementBatchProof, error) {
		players, err := server.players()
		if err != nil {
			return roomSettlementProofUnknown, err
		}
		uins := make([]uint32, 0, len(recipients))
		for _, recipient := range recipients {
			if recipient.UIN == 0 {
				return roomSettlementProofUnknown, fmt.Errorf("frozen adventure recipient lacks an account")
			}
			uins = append(uins, recipient.UIN)
		}
		states, err := players.AdventureRewardRecipientStates(context.Background(), gameID, uins)
		if err != nil {
			return roomSettlementProofUnknown, err
		}
		finalized := 0
		for _, uin := range uins {
			switch states[uin] {
			case persistence.AdventureRecipientFinalized:
				finalized++
			case persistence.AdventureRecipientAbsent, persistence.AdventureRecipientPending, persistence.AdventureRecipientVoided:
			default:
				return roomSettlementProofUnknown, fmt.Errorf("unexpected adventure ledger state %d", states[uin])
			}
		}
		return proofKindForCount(finalized, len(uins)), nil
	}
}

func proofKindForCount(present, total int) roomSettlementBatchProof {
	switch {
	case total == 0:
		return roomSettlementProofUnknown
	case present == total:
		return roomSettlementProofAll
	case present == 0:
		return roomSettlementProofNone
	default:
		return roomSettlementProofMixed
	}
}

type roomSettlementBatchProof int

const (
	roomSettlementProofUnknown roomSettlementBatchProof = iota
	roomSettlementProofAll
	roomSettlementProofNone
	roomSettlementProofMixed
)

type roomSettlementReconcile struct {
	roomID     uint16
	gameID     uint32
	owner      string
	recipients []roomSettlementRecipient
	attempt    int
	// restore loads the durable committed result (read-only) while the write
	// lease is still held. It must never write a reward.
	restore func() (map[uint32]game.PlayerProfile, error)
	// publish finalizes an all-committed game on the room actor. It must only
	// project the already durable result, never pay again.
	publish func(map[uint32]game.PlayerProfile) error
	// retire closes the original battles and room after a permanent reward
	// denial. It must not write a reward.
	retire func() error
	// sealUnresolved closes only the observable match for an inconclusive
	// receipt probe. It must not remove live membership or write a reward.
	sealUnresolved func() error
	// display is the exact result table the committed path would have shown.
	// It is retained (small, value-only) so a later finalize-only recovery can
	// publish the same outcome without the original battle.
	display     game.GameOverData
	competitive bool
	watchers    bool
	// completionKey is the room-wide competitive task completion identity of
	// this exact attempt. A durable receipt with another key cannot prove this
	// batch committed.
	completionKey string
	// cleanupAttempt bounds the retry of a dupably-recorded unpaid escrow void
	// whose first attempt failed after the game was already denied.
	cleanupAttempt int
	// roomBatchProof reports the durable proof of THIS room-wide transaction:
	// competitive settlement receipts bound to the same completion key, or the
	// per-recipient finalized adventure ledger rows written by the same SQL
	// batch as the profiles. A nil probe is Unknown and never authorizes a
	// denial.
	roomBatchProof func() (roomSettlementBatchProof, error)
}

const roomSettlementReconcileAttempts = 6

// reconcileExhaustedRoomSettlement runs only after the captured writer
// returned from its final failed attempt. The journal is probed for the exact
// frozen recipients and their own stage event IDs. All committed finalizes
// without paying again; none committed voids the game without rewards; mixed
// or unknown keeps the claim and retries, because a partial answer is not
// evidence of non-commitment.
func (server *Server) reconcileExhaustedRoomSettlement(plan *roomSettlementReconcile) {
	if server == nil || plan == nil || plan.gameID == 0 || len(plan.recipients) == 0 {
		return
	}
	if plan.attempt >= roomSettlementReconcileAttempts {
		server.sealUnresolvedRoomSettlement(plan, "receipt_probe_attempts_spent")
		return
	}
	// The exhausted hook may be invoked while its caller is already on the
	// room actor. Reconciliation probes the database and later re-enters the
	// actor, so it must never run in that same turn.
	server.runAfter(0, func() { server.reconcileExhaustedRoomSettlementNow(plan) })
}

func (server *Server) reconcileExhaustedRoomSettlementNow(plan *roomSettlementReconcile) {
	lease, err := server.beginRoomSettlementWrite(plan.gameID, plan.owner, server.currentSettlementRoom(plan.roomID))
	if err != nil {
		switch {
		case errors.Is(err, errRoomSettlementCommitted):
			// A previous reconciliation already committed the decision. Only
			// the observable finalization is left, and it never pays again.
			server.publishReconciledRoomSettlement(plan)
		case errors.Is(err, errRoomSettlementAbandoned):
			server.retireReconciledRoomSettlement(plan)
		case errors.Is(err, errRoomSettlementUnresolved):
			// Already sealed. Re-run only the display close; it never writes.
			server.sealUnresolvedRoomSettlement(plan, "already_unresolved")
		default:
			server.log(logEvent{Level: "error", Event: "room_settlement_reconcile_refused", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: err.Error()})
		}
		return
	}
	proof, proofErr := roomSettlementProofUnknown, error(nil)
	if plan.roomBatchProof != nil {
		proof, proofErr = plan.roomBatchProof()
	}
	if proofErr != nil {
		proof = roomSettlementProofUnknown
	}
	marked := server.roomSettlementCommittedMarked(plan.gameID)
	server.log(logEvent{Level: "info", Event: "room_settlement_reconcile_probe", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID,
		Result: fmt.Sprintf("proof_%d_proof_err_%t_mark_%t_recipients_%d", proof, proofErr != nil, marked, len(plan.recipients))})
	switch {
	case proof == roomSettlementProofAll || marked:
		// The room-wide batch is durably committed (or this process already
		// observed its commit). Only the projection is missing; never pay again.
		profiles, restoreErr := plan.restore()
		if restoreErr != nil {
			lease.Keep()
			server.log(logEvent{Level: "error", Event: "room_settlement_reconcile_restore_failed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: restoreErr.Error()})
			server.retryRoomSettlementReconcile(plan)
			return
		}
		lease.Commit(server.currentSettlementRoom(plan.roomID))
		plan.attempt++
		if publishErr := plan.publish(profiles); publishErr != nil {
			server.log(logEvent{Level: "error", Event: "room_settlement_reconcile_publish_failed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: publishErr.Error()})
			server.runAfter(roomSettlementReconcileDelay(plan.attempt), func() { server.reconcileExhaustedRoomSettlement(plan) })
			return
		}
		server.log(logEvent{Level: "info", Event: "room_settlement_reconciled_committed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID,
			Result: fmt.Sprintf("recipients_%d_finalize_only", len(plan.recipients))})
	case proof == roomSettlementProofNone:
		// Every frozen recipient's durable room-batch row is absent and there
		// is no commit mark: the final transaction provably did not commit.
		// Deny the whole game permanently, close unpaid escrow, keep all
		// previously committed stage/departure rewards.
		// Retain the void-only evidence while the gate lock is still held:
		// prune can otherwise reclaim the Abandoned gate/record in the window
		// between Abandon unlocking and a later cleanup store.
		server.storeRoomSettlementRecovery(plan, "void_pending")
		server.markRoomSettlementVoidPending(plan.gameID, plan.owner)
		lease.Abandon(server.currentSettlementRoom(plan.roomID), "settlement_write_not_committed")
		server.log(logEvent{Level: "error", Event: "room_settlement_abandoned", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, Result: "rewards_denied_no_durable_receipt"})
		server.finishDeniedRoomSettlementCleanup(plan)
	default:
		// Mixed or unknown evidence is never proof of non-commitment. Keep the
		// same owner and retry; exhausted attempts seal Unresolved with the
		// retained evidence instead of paying, voiding or evicting.
		lease.Keep()
		server.log(logEvent{Level: "error", Event: "room_settlement_reconcile_unknown", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID,
			Result: fmt.Sprintf("proof_%d_proof_err_%t_recipients_%d", proof, proofErr != nil, len(plan.recipients))})
		server.retryRoomSettlementReconcile(plan)
	}
}

func (server *Server) publishReconciledRoomSettlement(plan *roomSettlementReconcile) {
	profiles, err := plan.restore()
	if err != nil {
		plan.attempt++
		server.log(logEvent{Level: "error", Event: "room_settlement_reconcile_restore_failed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: err.Error()})
		server.runAfter(roomSettlementReconcileDelay(plan.attempt), func() { server.reconcileExhaustedRoomSettlement(plan) })
		return
	}
	if err = plan.publish(profiles); err != nil {
		plan.attempt++
		server.log(logEvent{Level: "error", Event: "room_settlement_reconcile_publish_failed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: err.Error()})
		server.runAfter(roomSettlementReconcileDelay(plan.attempt), func() { server.reconcileExhaustedRoomSettlement(plan) })
	}
}

func (server *Server) retireReconciledRoomSettlement(plan *roomSettlementReconcile) {
	if plan.retire == nil {
		return
	}
	if err := plan.retire(); err != nil {
		plan.attempt++
		server.log(logEvent{Level: "error", Event: "room_settlement_reconcile_retire_failed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: err.Error()})
		server.runAfter(roomSettlementReconcileDelay(plan.attempt), func() { server.reconcileExhaustedRoomSettlement(plan) })
	}
}

func (server *Server) retryRoomSettlementReconcile(plan *roomSettlementReconcile) {
	plan.attempt++
	if plan.attempt >= roomSettlementReconcileAttempts {
		server.sealUnresolvedRoomSettlement(plan, "receipt_probe_attempts_spent")
		return
	}
	server.runAfter(roomSettlementReconcileDelay(plan.attempt), func() { server.reconcileExhaustedRoomSettlement(plan) })
}

// markRoomSettlementVoidPending upgrades the retained evidence of the same
// game/owner to the explicit void-only state. It never changes ownership or
// creates a payable authorization.
func (server *Server) markRoomSettlementVoidPending(gameID uint32, owner string) bool {
	if server == nil || gameID == 0 || owner == "" {
		return false
	}
	server.settlementMu.Lock()
	defer server.settlementMu.Unlock()
	record := server.settlementRecoveries[gameID]
	if record == nil || record.GameID != gameID || record.Owner != owner {
		return false
	}
	record.Reason = "void_pending"
	return true
}

// finishDeniedRoomSettlementCleanup closes the unpaid escrow of a proven
// non-committed game and then retires it. A failed void is never dropped: the
// game already has a terminal denial, so the cleanup only retries its own
// durable write, and no payment path can reopen.
const roomSettlementCleanupAttempts = 12

func (server *Server) finishDeniedRoomSettlementCleanup(plan *roomSettlementReconcile) {
	// The denied game keeps a small void-only record from the first failed
	// cleanup attempt, so prune cannot drop its authoritative gate before the
	// unpaid escrow is actually voided.
	server.storeRoomSettlementRecovery(plan, "void_pending")
	server.markRoomSettlementVoidPending(plan.gameID, plan.owner)
	plan.cleanupAttempt++
	if voidErr := server.voidUnpaidRoomSettlement(plan.gameID); voidErr != nil {
		// A denied game must stop holding the room open even when the unpaid
		// escrow cannot be closed yet. After the first bounded window, close
		// only the observable match (no payment, no membership removal, no
		// escrow finalize) and keep the small cleanup evidence for the
		// remaining bounded void retries. Payments stay closed by the
		// Abandoned gate.
		if plan.cleanupAttempt == roomSettlementReconcileAttempts {
			if plan.sealUnresolved != nil {
				if sealErr := plan.sealUnresolved(); sealErr != nil {
					server.log(logEvent{Level: "error", Event: "room_settlement_denied_display_close_failed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: sealErr.Error()})
				}
			}
			server.log(logEvent{Level: "error", Event: "room_settlement_denied_cleanup_pending", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: voidErr.Error()})
		}
		if plan.cleanupAttempt >= roomSettlementCleanupAttempts {
			server.log(logEvent{Level: "error", Event: "room_settlement_escrow_void_unresolved", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: voidErr.Error()})
			return
		}
		server.log(logEvent{Level: "error", Event: "room_settlement_escrow_void_failed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: voidErr.Error()})
		server.runAfter(roomSettlementReconcileDelay(plan.cleanupAttempt), func() { server.finishDeniedRoomSettlementCleanup(plan) })
		return
	}
	server.dropRoomSettlementRecovery(plan.gameID)
	server.retireReconciledRoomSettlement(plan)
}

// sealUnresolvedRoomSettlement records that the durable outcome is unknown.
// The claim is converted to an explicit Unresolved decision (never Abandoned,
// never Committed), the captured room record is stamped, and only the
// observable match is closed so members keep their seats and can start a new
// game. No reward is written, removed or clawed back.
func (server *Server) sealUnresolvedRoomSettlement(plan *roomSettlementReconcile, reason string) {
	if server == nil || plan == nil || plan.gameID == 0 {
		return
	}
	gate := server.settlementGate(plan.gameID)
	if gate != nil {
		gate.mu.Lock()
		if gate.state == roomstate.MatchSettlementClaimed && (plan.owner == "" || gate.owner == plan.owner) {
			gate.state = roomstate.MatchSettlementUnresolved
			gate.reason = reason
		}
		gate.mu.Unlock()
	}
	if room := server.currentSettlementRoom(plan.roomID); room != nil {
		_ = room.MarkMatchSettlementUnresolved(plan.gameID, reason)
	}
	created := server.storeRoomSettlementRecovery(plan, reason)
	server.log(logEvent{Level: "error", Event: "room_settlement_unresolved_sealed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID,
		Result: fmt.Sprintf("reason_%s_owner_retained_%t_rewards_closed", reason, plan.owner != "")})
	if !created {
		return
	}
	if plan.sealUnresolved != nil {
		if err := plan.sealUnresolved(); err != nil {
			server.log(logEvent{Level: "error", Event: "room_settlement_unresolved_seal_failed", RoomID: fmt.Sprint(plan.roomID), GameID: plan.gameID, ErrorContext: err.Error()})
		}
	}
	// The sealed record has a real product recovery path: bounded, read-only
	// proof attempts by the original owner. Each attempt only finalizes an
	// already durable outcome, denies a proven-none one, or leaves the seal.
	server.runAfter(roomSettlementReconcileDelay(1), func() { server.resumeUnresolvedRoomSettlementBounded(plan.gameID, 1) })
}

func roomSettlementReconcileDelay(attempt int) time.Duration {
	if attempt <= 0 {
		return 0
	}
	return time.Duration(1<<min(attempt-1, 4)) * 500 * time.Millisecond
}

// voidUnpaidRoomSettlement closes the unpaid part of a denied game. It touches
// only unfinalized escrow, so rewards already committed earlier are never
// clawed back and a later cleanup cannot replay the unpaid ledger.
func (server *Server) voidUnpaidRoomSettlement(gameID uint32) error {
	if server == nil || gameID == 0 {
		return nil
	}
	players, err := server.players()
	if err != nil {
		return err
	}
	return players.VoidUnpaidAdventureRewards(context.Background(), gameID)
}

// roomSettlementRecipientProfile loads the committed profile of one frozen
// recipient for a finalize-only recovery.
func (server *Server) roomSettlementRecipientProfiles(recipients []roomSettlementRecipient) (map[uint32]game.PlayerProfile, error) {
	players, err := server.players()
	if err != nil {
		return nil, err
	}
	profiles := make(map[uint32]game.PlayerProfile, len(recipients))
	for _, recipient := range recipients {
		if recipient.UIN == 0 {
			return nil, fmt.Errorf("frozen settlement recipient has no UIN")
		}
		profile, loadErr := players.Load(context.Background(), recipient.UIN)
		if loadErr != nil {
			return nil, loadErr
		}
		profiles[recipient.UIN] = profile
	}
	return profiles, nil
}
