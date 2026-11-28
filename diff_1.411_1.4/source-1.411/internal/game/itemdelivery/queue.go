package itemdelivery

import (
	"encoding/json"
	"fmt"
	"sort"
)

type Cell struct {
	Row byte `json:"row"`
	Col byte `json:"col"`
}
type Target struct {
	Ordinal uint32 `json:"ordinal"`
	SceneID uint32 `json:"scene_id"`
	Cell    Cell   `json:"cell"`
}
type PassKey struct {
	RoundID    string   `json:"round_id"`
	PlanDigest [32]byte `json:"plan_digest"`
	ID         uint32   `json:"id"`
}
type Batch struct {
	PassKey
	AtMS    uint32   `json:"at_ms"`
	Targets []Target `json:"targets"`
}
type ItemState string

const (
	Pending   ItemState = "pending"
	Flying    ItemState = "flying"
	Landed    ItemState = "landed"
	Cancelled ItemState = "cancelled"
)

// Checkpoint is a local model checkpoint, not a new network message. Every peer
// needs the same checkpoint/confirmed landing observations before authority can
// move. No runtime adapter or network widening is supplied by this candidate.
type Checkpoint struct {
	RoundID     string      `json:"round_id"`
	Plan        Plan        `json:"plan"`
	States      []ItemState `json:"states"`
	Paused      bool        `json:"paused"`
	Ended       bool        `json:"ended"`
	LastSceneMS uint32      `json:"last_scene_ms"`
	LastPassMS  uint32      `json:"last_pass_ms"`
	LastBatchID uint32      `json:"last_batch_id"`
	Active      *Batch      `json:"active,omitempty"`
}
type Queue struct{ state Checkpoint }

func NewQueue(plan Plan, roundID string) (*Queue, error) {
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	q := &Queue{state: Checkpoint{RoundID: roundID, Plan: plan, States: make([]ItemState, len(plan.Pending))}}
	for i := range q.state.States {
		q.state.States[i] = Pending
	}
	// A caller cannot alter our quota by retaining the original slices.
	copy, err := Restore(q.Checkpoint())
	return copy, err
}
func (q *Queue) Checkpoint() Checkpoint {
	data, _ := json.Marshal(q.state)
	var copy Checkpoint
	_ = json.Unmarshal(data, &copy)
	return copy
}
func Restore(state Checkpoint) (*Queue, error) {
	if err := state.Plan.Validate(); err != nil {
		return nil, err
	}
	if state.RoundID == "" || len(state.RoundID) > 128 {
		return nil, fmt.Errorf("invalid round identity")
	}
	if len(state.States) != len(state.Plan.Pending) || state.LastPassMS > state.LastSceneMS {
		return nil, fmt.Errorf("invalid checkpoint lengths or clock")
	}
	flying := map[uint32]bool{}
	for i, status := range state.States {
		switch status {
		case Pending, Landed:
			if state.Ended && status == Pending {
				return nil, fmt.Errorf("ended checkpoint retains pending quota")
			}
		case Flying:
			if state.Ended {
				return nil, fmt.Errorf("ended checkpoint retains flight")
			}
			flying[uint32(i+1)] = true
		case Cancelled:
			if !state.Ended {
				return nil, fmt.Errorf("live checkpoint cancelled quota")
			}
		default:
			return nil, fmt.Errorf("invalid item state")
		}
	}
	if state.Active != nil {
		b := state.Active
		if b.RoundID != state.RoundID || b.PlanDigest != state.Plan.Digest || b.ID == 0 || b.ID != state.LastBatchID || b.AtMS != state.LastPassMS || len(b.Targets) == 0 || len(b.Targets) > MaxDelayedPerPass {
			return nil, fmt.Errorf("invalid active batch")
		}
		cells := map[Cell]bool{}
		for _, target := range b.Targets {
			if !flying[target.Ordinal] || target.Ordinal == 0 || int(target.Ordinal) > len(state.Plan.Pending) || target.Cell.Row >= 13 || target.Cell.Col >= 15 || cells[target.Cell] {
				return nil, fmt.Errorf("invalid active target")
			}
			item := state.Plan.Pending[target.Ordinal-1]
			if item.SceneID != target.SceneID || item.DueMS > b.AtMS {
				return nil, fmt.Errorf("active target differs from authored item")
			}
			delete(flying, target.Ordinal)
			cells[target.Cell] = true
		}
	}
	if len(flying) != 0 {
		return nil, fmt.Errorf("flying quota missing its batch")
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	var owned Checkpoint
	if err = json.Unmarshal(data, &owned); err != nil {
		return nil, err
	}
	return &Queue{state: owned}, nil
}

// BeginPass runs only on scene time, never wall time. freeCells must come from
// the existing native live chooser, excluding both map layers, items, bubbles,
// actors/other scene objects and current landing reservations. This method
// validates bounds/uniqueness, sorts them for reproducibility, and never guesses
// free positions from a static map. OrdinaryCount includes all other work in
// the same bird pass. A live bird blocks a second proposal, including retries.
// Empty capacity leaves every due item pending for a later pass.
func (q *Queue) BeginPass(sceneMS uint32, freeCells []Cell, ordinaryCount int, nativeBirdActive bool) (*Batch, error) {
	if q == nil {
		return nil, fmt.Errorf("nil delivery queue")
	}
	if ordinaryCount < 0 || ordinaryCount > MaxCombinedPerPass {
		return nil, fmt.Errorf("invalid combined batch count")
	}
	if sceneMS < q.state.LastSceneMS {
		return nil, fmt.Errorf("scene clock moved backwards")
	}
	if q.state.Ended || q.state.Paused {
		return nil, nil
	}
	cells := append([]Cell(nil), freeCells...)
	seen := map[Cell]bool{}
	for _, cell := range cells {
		if cell.Row >= 13 || cell.Col >= 15 || seen[cell] {
			return nil, fmt.Errorf("invalid or duplicate live-free cell")
		}
		seen[cell] = true
	}
	sort.Slice(cells, func(i, j int) bool {
		if cells[i].Row != cells[j].Row {
			return cells[i].Row < cells[j].Row
		}
		return cells[i].Col < cells[j].Col
	})
	q.state.LastSceneMS = sceneMS
	if q.state.Active != nil || nativeBirdActive || sceneMS-q.state.LastPassMS < 30000 {
		return nil, nil
	}
	limit := MaxCombinedPerPass - ordinaryCount
	if limit > MaxDelayedPerPass {
		limit = MaxDelayedPerPass
	}
	limit = min(limit, max(0, OverflowPerPass(q.state.Plan.Seed, sceneMS)-ordinaryCount))
	if limit > len(cells) {
		limit = len(cells)
	}
	if limit == 0 {
		return nil, nil
	}
	b := Batch{PassKey: PassKey{RoundID: q.state.RoundID, PlanDigest: q.state.Plan.Digest, ID: q.state.LastBatchID + 1}, AtMS: sceneMS}
	if b.ID == 0 {
		return nil, fmt.Errorf("batch sequence exhausted")
	}
	for i, item := range q.state.Plan.Pending {
		if len(b.Targets) == limit {
			break
		}
		if q.state.States[i] != Pending || item.DueMS > sceneMS {
			continue
		}
		b.Targets = append(b.Targets, Target{item.Ordinal, item.SceneID, cells[len(b.Targets)]})
	}
	if len(b.Targets) == 0 {
		return nil, nil
	}
	for _, target := range b.Targets {
		q.state.States[target.Ordinal-1] = Flying
	}
	q.state.LastBatchID = b.ID
	q.state.LastPassMS = sceneMS
	q.state.Active = &b
	result := q.Checkpoint().Active
	return result, nil
}

// A fresh queue requires a new unique round identity, including when the same
// map and seed recur. A transport-level game ID reused after restart is not
// sufficient. This is a local identity contract, not a network change.
//
// FinishPass requires a definitive end-of-bird observation and the identities
// actually landed. Receiving or sending a packet is not this observation.
// Failed/obstructed targets return to pending; no timeout ever infers absence.
// An adapter must recheck/reserve occupancy before landing. An item becomes
// pickable only after the native fall completes. Repeated completed batch IDs
// are no-ops, so delayed or replayed acknowledgements cannot consume new quota.
func (q *Queue) FinishPass(key PassKey, landedOrdinals []uint32) (bool, error) {
	if q == nil {
		return false, fmt.Errorf("nil delivery queue")
	}
	if key.RoundID != q.state.RoundID || key.PlanDigest != q.state.Plan.Digest {
		return false, fmt.Errorf("receipt belongs to a different round or plan")
	}
	batchID := key.ID
	if batchID == 0 || batchID > q.state.LastBatchID {
		return false, fmt.Errorf("unknown batch")
	}
	if q.state.Ended || q.state.Active == nil || batchID < q.state.Active.ID {
		return false, nil
	}
	landed := map[uint32]bool{}
	active := map[uint32]bool{}
	for _, target := range q.state.Active.Targets {
		active[target.Ordinal] = true
	}
	for _, id := range landedOrdinals {
		if !active[id] || landed[id] {
			return false, fmt.Errorf("invalid or duplicate landing receipt")
		}
		landed[id] = true
	}
	for _, target := range q.state.Active.Targets {
		if landed[target.Ordinal] {
			q.state.States[target.Ordinal-1] = Landed
		} else {
			q.state.States[target.Ordinal-1] = Pending
		}
	}
	q.state.Active = nil
	return true, nil
}
func (q *Queue) SetPaused(paused bool) {
	if q != nil && !q.state.Ended {
		q.state.Paused = paused
	}
}

// End applies to Boss death, match end, abandonment and a new match. Unoffered
// quota is recorded as cancelled, never marked landed or carried to another game.
func (q *Queue) End() {
	if q == nil {
		return
	}
	q.state.Ended = true
	q.state.Paused = false
	q.state.Active = nil
	for i, s := range q.state.States {
		if s == Pending || s == Flying {
			q.state.States[i] = Cancelled
		}
	}
}
