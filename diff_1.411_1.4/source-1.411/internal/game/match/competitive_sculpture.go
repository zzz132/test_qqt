package match

import (
	"encoding/binary"
	"fmt"
)

const (
	competitiveSculpturePickupID       byte = 2
	competitiveSculptureDepositID      byte = 0
	competitiveSculptureFirstMaterial  byte = 12
	competitiveSculptureLastMaterial   byte = 16
	competitiveSculptureRequiredPieces byte = 4
	competitiveSculptureBreakBombID    byte = 9
)

// CompetitiveSculptureBaseCell is one rule-6 base position from the map's
// ordered objective table.
type CompetitiveSculptureBaseCell struct {
	Row    byte
	Column byte
}

// CompetitiveSculptureExplodedBomb is the conserved part of one native
// NOTIFY_BOMB_EXPLODE bomb entry.
type CompetitiveSculptureExplodedBomb struct {
	PlayerID   uint16
	ClientTime uint32
	BombID     byte
	Row        byte
	Column     byte
	RowMin     byte
	RowMax     byte
	ColumnMin  byte
	ColumnMax  byte
}

type competitiveSculptureEventKey struct {
	pickup       bool
	playerID     uint16
	clientTime   uint32
	posX, posY   uint16
	bunID        byte
	materialType byte
}

type competitiveSculptureCell struct {
	row    byte
	column byte
}

type competitiveSculptureExplosionKey struct {
	playerID   uint16
	clientTime uint32
	bombs      string
}

// competitiveSculptureState mirrors the conserved subset of native rule 6.
// The arbitrator-owned client remains responsible for scene collisions and
// the sculpture animation; the server validates carried fragments, deposits,
// and black-bubble explosions that remove one deposited fragment from a base.
// A validated arbitrator notification is the authoritative observation of
// that client-owned slot: it may reconcile stale server state left by an
// intervening native drop/re-pick path, but never creates a second slot.
type competitiveSculptureState struct {
	progressByTeam map[byte]byte
	carriedBy      map[uint16]byte
	seen           map[competitiveSculptureEventKey]struct{}
	baseTeamByCell map[competitiveSculptureCell]byte
	explosions     map[competitiveSculptureExplosionKey]struct{}
}

func newCompetitiveSculptureState(participants []CompetitiveParticipant, baseCells []CompetitiveSculptureBaseCell) (*competitiveSculptureState, error) {
	state := &competitiveSculptureState{
		progressByTeam: make(map[byte]byte),
		carriedBy:      make(map[uint16]byte),
		seen:           make(map[competitiveSculptureEventKey]struct{}),
		baseTeamByCell: make(map[competitiveSculptureCell]byte, len(baseCells)),
		explosions:     make(map[competitiveSculptureExplosionKey]struct{}),
	}
	teamOrder := make([]byte, 0, len(baseCells))
	for _, participant := range participants {
		if _, exists := state.progressByTeam[participant.TeamID]; !exists {
			teamOrder = append(teamOrder, participant.TeamID)
		}
		state.progressByTeam[participant.TeamID] = 0
	}
	if len(baseCells) != len(teamOrder) {
		return nil, fmt.Errorf("sculpture base cell count %d does not match team count %d", len(baseCells), len(teamOrder))
	}
	for index, cell := range baseCells {
		key := competitiveSculptureCell{row: cell.Row, column: cell.Column}
		if _, duplicate := state.baseTeamByCell[key]; duplicate {
			return nil, fmt.Errorf("duplicate sculpture base cell %d,%d", cell.Row, cell.Column)
		}
		state.baseTeamByCell[key] = teamOrder[index]
	}
	return state, nil
}

func (state *competitiveSculptureState) timeoutWinner() byte {
	var winner byte
	var highest byte
	tied := false
	for teamID, progress := range state.progressByTeam {
		switch {
		case winner == 0 || progress > highest:
			winner, highest, tied = teamID, progress, false
		case progress == highest:
			tied = true
		}
	}
	if tied {
		return 0
	}
	return winner
}

func (battle *CompetitiveBattle) dropCarriedSculptureLocked(playerID uint16) {
	if battle.sculptures != nil {
		delete(battle.sculptures.carriedBy, playerID)
	}
}

func validSculptureMaterial(materialType byte) bool {
	return materialType >= competitiveSculptureFirstMaterial && materialType <= competitiveSculptureLastMaterial
}

func sculptureExplosionKey(playerID uint16, clientTime uint32, bombs []CompetitiveSculptureExplodedBomb) competitiveSculptureExplosionKey {
	body := make([]byte, 0, len(bombs)*13)
	for _, bomb := range bombs {
		body = binary.BigEndian.AppendUint16(body, bomb.PlayerID)
		body = binary.BigEndian.AppendUint32(body, bomb.ClientTime)
		body = append(body, bomb.BombID, bomb.Row, bomb.Column, bomb.RowMin, bomb.RowMax, bomb.ColumnMin, bomb.ColumnMax)
	}
	return competitiveSculptureExplosionKey{playerID: playerID, clientTime: clientTime, bombs: string(body)}
}

var competitiveSculptureBaseProbeOffsets = [...]struct{ row, column int }{
	{0, 0}, {-1, 0}, {1, 0}, {0, -1}, {0, 1},
}

// RecordSculptureExplosion mirrors rule 6's local black-bubble callback.
// Each BombID 9 entry may remove at most one fragment from a base in its own
// cell or one of the four cardinal neighbours. Complete bases stay intact.
func (battle *CompetitiveBattle) RecordSculptureExplosion(playerID uint16, clientTime uint32, bombs []CompetitiveSculptureExplodedBomb) (int, bool, error) {
	if battle == nil {
		return 0, false, fmt.Errorf("competitive battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.sculptures == nil {
		return 0, false, fmt.Errorf("competitive battle does not use the sculpture objective")
	}
	if playerID == 0 || len(bombs) == 0 {
		return 0, false, fmt.Errorf("sculpture explosion requires a player and at least one bomb")
	}
	key := sculptureExplosionKey(playerID, clientTime, bombs)
	if _, duplicate := battle.sculptures.explosions[key]; duplicate {
		return 0, false, nil
	}
	if battle.concluded {
		return 0, false, nil
	}
	removed := 0
	for _, bomb := range bombs {
		if bomb.BombID != competitiveSculptureBreakBombID {
			continue
		}
		for _, offset := range competitiveSculptureBaseProbeOffsets {
			row := int(bomb.Row) + offset.row
			column := int(bomb.Column) + offset.column
			if row < 0 || row > 0xff || column < 0 || column > 0xff {
				continue
			}
			teamID, found := battle.sculptures.baseTeamByCell[competitiveSculptureCell{row: byte(row), column: byte(column)}]
			if !found {
				continue
			}
			progress := battle.sculptures.progressByTeam[teamID]
			if progress > 0 && progress < competitiveSculptureRequiredPieces {
				battle.sculptures.progressByTeam[teamID] = progress - 1
				removed++
			}
			break
		}
	}
	battle.sculptures.explosions[key] = struct{}{}
	return removed, true, nil
}

// RecordSculptureAction consumes an arbitrator-generated 0x0FB7/0x0FB9
// notification. Rule 6 uses BunID 2 for a scene-fragment pickup and BunID 0
// for a same-team sculpture deposit; BunTeamID carries material type 12..16.
// Exact transport retries are acknowledged without being applied twice.
func (battle *CompetitiveBattle) RecordSculptureAction(pickup bool, playerID uint16, clientTime uint32, posX, posY uint16, bunID, materialType byte) (CompetitiveResolution, bool, error) {
	if battle == nil {
		return CompetitiveResolution{}, false, fmt.Errorf("competitive battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.sculptures == nil {
		return CompetitiveResolution{}, false, fmt.Errorf("competitive battle does not use the sculpture objective")
	}
	participant, ok := battle.participantByID[playerID]
	if !ok {
		return CompetitiveResolution{}, false, fmt.Errorf("sculpture player %d is not a participant", playerID)
	}
	if !validSculptureMaterial(materialType) {
		return CompetitiveResolution{}, false, fmt.Errorf("sculpture material type %d is outside native range %d..%d", materialType, competitiveSculptureFirstMaterial, competitiveSculptureLastMaterial)
	}
	key := competitiveSculptureEventKey{
		pickup: pickup, playerID: playerID, clientTime: clientTime,
		posX: posX, posY: posY, bunID: bunID, materialType: materialType,
	}
	if _, duplicate := battle.sculptures.seen[key]; duplicate {
		return battle.resolution(false), false, nil
	}
	if battle.concluded {
		return battle.resolution(false), false, nil
	}
	if battle.departed[playerID] {
		return CompetitiveResolution{}, false, fmt.Errorf("departed sculpture player %d cannot act", playerID)
	}

	if pickup {
		if bunID != competitiveSculpturePickupID {
			return CompetitiveResolution{}, false, fmt.Errorf("sculpture pickup ID %d, want native rule-6 form %d", bunID, competitiveSculpturePickupID)
		}
		// The native arbitrator only emits NOTIFY_GET after checking the
		// player's single carry slot is empty. If our mirror still contains an
		// older value, this notification proves a native drop/re-pick boundary
		// occurred that has no separate server message. Replace the one slot;
		// do not reject the event and desynchronise the other clients.
		battle.sculptures.carriedBy[playerID] = materialType
		battle.sculptures.seen[key] = struct{}{}
		return battle.resolution(false), true, nil
	}

	if bunID != competitiveSculptureDepositID {
		return CompetitiveResolution{}, false, fmt.Errorf("sculpture deposit ID %d, want native rule-6 form %d", bunID, competitiveSculptureDepositID)
	}
	// The arbitrator validates its native carry slot before producing this
	// notification. Its preceding pickup can be fast-only and absent from the
	// server mirror; the deposit itself is authoritative proof of the carried
	// fragment. Missing or differing mirrored state must not block the relay.
	progress := battle.sculptures.progressByTeam[participant.TeamID]
	if progress >= competitiveSculptureRequiredPieces {
		return CompetitiveResolution{}, false, fmt.Errorf("team %d sculpture is already complete", participant.TeamID)
	}
	delete(battle.sculptures.carriedBy, playerID)
	progress++
	battle.sculptures.progressByTeam[participant.TeamID] = progress
	battle.sculptures.seen[key] = struct{}{}
	battle.objectives[playerID] = saturatingIncrement(battle.objectives[playerID], 1)
	if progress == competitiveSculptureRequiredPieces {
		battle.concluded = true
		battle.winnerTeamID = participant.TeamID
		return battle.resolution(true), true, nil
	}
	return battle.resolution(false), true, nil
}
