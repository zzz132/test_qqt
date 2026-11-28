package probe

import (
	"bytes"
	"encoding/binary"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// A rule-13 room never concludes while the server only accounts the reliable
// 0x15B3 reports: the native client ships most scene damage over the room-fast
// mirror, so the server's authoritative base HP would stay above zero while the
// client already shows a destroyed base. normalizeCompetitiveTankFastPackages
// mirrors those reports, and RecordTankBaseRelay keeps one application per
// report even though both transports can deliver it.
func TestNormalizeCompetitiveTankFastPackagesAppliesReportsAndSettles(t *testing.T) {
	server, owner, peer := newRoomPeerUDPTestServer(t)
	var logs bytes.Buffer
	server.logWriter = &logs
	battle, err := match.NewCompetitiveBattleWithRuleConfig(19, 1701, owner.Profile.PlayerID, []match.CompetitiveParticipant{
		{PlayerID: owner.Profile.PlayerID, RoleID: 7, TeamID: 1},
		{PlayerID: peer.Profile.PlayerID, RoleID: 8, TeamID: 2},
	}, match.CompetitiveRuleConfig{
		ConclusionPolicy: match.CompetitiveConclusionClientRule,
		PlayerLifecycle:  match.CompetitivePlayerTimedRespawn,
		Objective:        match.CompetitiveObjectiveTankBase,
		TeamTopology:     match.CompetitiveTeamsOpposed,
	})
	if err != nil {
		t.Fatal(err)
	}
	tankPackage := func(index uint32, clientTime uint32) game.GameplayDataPackage {
		body := make([]byte, 10)
		binary.BigEndian.PutUint16(body[0:2], owner.Profile.PlayerID)
		binary.BigEndian.PutUint32(body[2:6], clientTime)
		// Rule 13 reports the impacted base's team, and only an opposing base
		// accepts environmental damage.
		binary.BigEndian.PutUint16(body[6:8], 2)
		binary.BigEndian.PutUint16(body[8:10], 0xfff6)
		return game.GameplayDataPackage{
			PlayerID: owner.Profile.PlayerID, GameID: 19, MessageIndexes: []uint32{index},
			Messages: []game.BattleMessageData{{DataID: uint32(game.RequestTankBaseHP), Data: body}},
		}
	}

	// A non-rule-13 battle leaves the batch untouched, including its bytes.
	if packages, settlement, passthroughErr := normalizeCompetitiveTankFastPackages(server, []game.GameplayDataPackage{tankPackage(1, 1000)}, nil); passthroughErr != nil ||
		len(packages) != 1 || settlement != nil {
		t.Fatalf("non-tank normalization = %+v settlement=%+v err=%v", packages, settlement, passthroughErr)
	}

	// Nine reports drop the opposing base to 10 HP without settling as long as
	// the owning team still has a living avatar.
	for hit := 0; hit < 9; hit++ {
		packages, settlement, normalizeErr := normalizeCompetitiveTankFastPackages(server, []game.GameplayDataPackage{tankPackage(uint32(hit+1), uint32(1000+hit))}, battle)
		if normalizeErr != nil {
			t.Fatalf("tank base report %d: %v", hit+1, normalizeErr)
		}
		if len(packages) != 1 || len(packages[0].Messages) != 1 {
			t.Fatalf("tank base report %d relay = %+v", hit+1, packages)
		}
		if settlement != nil {
			t.Fatalf("tank base report %d settled early: %+v", hit+1, settlement)
		}
		if _, marshalErr := packages[0].MarshalNetworkBinary(); marshalErr != nil {
			t.Fatalf("tank base report %d package is not wire-valid: %v", hit+1, marshalErr)
		}
	}

	// The same report repeated immediately is the second transport of one hit:
	// applying it twice would destroy the base on its own.
	duplicate := tankPackage(9, 1008)
	for repeat := 0; repeat < 2; repeat++ {
		if _, settlement, err := normalizeCompetitiveTankFastPackages(server, []game.GameplayDataPackage{duplicate}, battle); err != nil || settlement != nil {
			t.Fatalf("duplicate tank report %d = settlement %+v err %v", repeat+1, settlement, err)
		}
	}
	if resolution, deathErr := battle.RecordDeath(peer.Profile.PlayerID); deathErr != nil || resolution.NewlyConcluded {
		t.Fatalf("opposing death with its base intact = %+v err:%v", resolution, deathErr)
	}
	if _, settlement, err := normalizeCompetitiveTankFastPackages(server, []game.GameplayDataPackage{duplicate}, battle); err != nil || settlement != nil {
		t.Fatalf("a duplicate report destroyed the base on its own: settlement=%+v err=%v", settlement, err)
	}

	// One further genuine report destroys the base of the already eliminated
	// team, so the round concludes.
	packages, settlement, err := normalizeCompetitiveTankFastPackages(server, []game.GameplayDataPackage{tankPackage(11, 1020)}, battle)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 1 || len(packages[0].Messages) != 1 {
		t.Fatalf("final tank relay = %+v", packages)
	}
	if settlement == nil || len(settlement.GameOver.Results) != 2 {
		t.Fatalf("destroyed tank base did not settle: %+v", settlement)
	}
	if !bytes.Contains(logs.Bytes(), []byte("tank_base_report_fast")) {
		t.Fatalf("tank base reports were not accounted: %s", logs.String())
	}
}
