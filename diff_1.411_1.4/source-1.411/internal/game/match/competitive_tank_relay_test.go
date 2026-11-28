package match

import (
	"testing"
	"time"
)

// The native client submits one rule-13 base hit over both the room-fast UDP
// mirror and the reliable 0x15B3 path. RecordTankBaseRelay must apply exactly
// one of those copies, while an identical body that arrives later is a separate
// hit and must still apply: the same encoding is reused for repeated hits.
func TestCompetitiveTankBaseRelayCollapsesTransportDuplicatesAndCountsLaterHits(t *testing.T) {
	battle, err := NewCompetitiveBattleWithRuleConfig(23, 1701, 1, []CompetitiveParticipant{
		{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2},
	}, CompetitiveRuleConfig{
		ConclusionPolicy: CompetitiveConclusionClientRule,
		PlayerLifecycle:  CompetitivePlayerTimedRespawn,
		Objective:        CompetitiveObjectiveTankBase,
		TeamTopology:     CompetitiveTeamsOpposed,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Schema 0x15B3 is protocol/game.RequestTankBaseHP. It is spelled out here
	// so this package keeps standing alone without the wire vocabulary.
	const tankBaseHPSchema uint16 = 0x15B3
	body := []byte{0x00, 0x01, 0x00, 0x00, 0x04, 0x57, 0x00, 0x02, 0xff, 0xf6}
	now := time.Now()
	if !battle.RecordTankBaseRelay(tankBaseHPSchema, body, now) {
		t.Fatal("the first base report was not accepted")
	}
	if battle.RecordTankBaseRelay(tankBaseHPSchema, body, now.Add(tankBaseRelayWindow/2)) {
		t.Fatal("the second transport of one report was applied twice")
	}
	if !battle.RecordTankBaseRelay(tankBaseHPSchema, body, now.Add(tankBaseRelayWindow)) {
		t.Fatal("an identical body after the window is a separate hit and must apply")
	}
	if battle.RecordTankBaseRelay(0, body, now.Add(2*tankBaseRelayWindow)) {
		t.Fatal("a schemaless base report was accepted")
	}
	if battle.RecordTankBaseRelay(tankBaseHPSchema, nil, now.Add(2*tankBaseRelayWindow)) {
		t.Fatal("an empty base report was accepted")
	}
}
