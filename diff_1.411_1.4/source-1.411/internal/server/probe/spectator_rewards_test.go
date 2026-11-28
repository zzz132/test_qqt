package probe

import (
	"bytes"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

func spectatorRewardFixture(t *testing.T) (*Server, *connectionSession, *spectatorScreenGrant, string) {
	t.Helper()
	s := &Server{config: Config{RequireSpectatorRewards: true}, logWriter: io.Discard}
	p := game.DefaultPlayerProfile()
	p.PlayerID = 2
	owner := &connectionSession{UIN: 2, Profile: p, CurrentGameID: 99, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9000"}
	owner.liveUIN.Store(2)
	owner.livePlayerID.Store(2)
	if err := s.createSessionRoom(owner, 63, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, _ := s.worldState().Room(63)
	if _, err := state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	if err := s.replaceCompetitiveBattle(99, 11, 2, []match.CompetitiveParticipant{{PlayerID: 2, RoleID: 1, TeamID: 1}, {PlayerID: 3, RoleID: 2, TeamID: 2}}, match.CompetitiveRuleConfig{}); err != nil {
		t.Fatal(err)
	}
	reply := strings.Split(s.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(reply) != 6 || reply[2] != "SOURCE" {
		t.Fatal(reply)
	}
	return s, owner, s.screenGrants[reply[3]], reply[3]
}

func validRewardProof(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 600, 520)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSpectatorRewardsRequireRenderProofWithoutViewer(t *testing.T) {
	s, _, g, ticket := spectatorRewardFixture(t)
	call := func(kind byte, payload []byte) string {
		return string(s.spectatorScreenReply("127.0.0.1:9999", screenRequest(ticket, kind, payload)))
	}
	if g.rewardAvailability.Allows(time.Now()) {
		t.Fatal("ticket alone enabled rewards")
	}
	if r := call('Q', nil); r != "A" {
		t.Fatal("missing verification demand", r)
	}
	if g.rewardAvailability.Allows(time.Now()) {
		t.Fatal("heartbeat alone enabled rewards")
	}
	if r := call('P', []byte("invalid jpeg")); r != "E" {
		t.Fatal(r)
	}
	if g.rewardAvailability.Allows(time.Now()) {
		t.Fatal("invalid frame enabled rewards")
	}
	g.lastUpload = time.Time{}
	if r := call('P', validRewardProof(t)); r != "I" {
		t.Fatal("proof did not return to idle", r)
	}
	if !g.rewardAvailability.Allows(time.Now()) {
		t.Fatal("healthy unwatched player has no entitlement")
	}
	if r := call('Q', nil); r != "I" {
		t.Fatal("unnecessary full-rate upload", r)
	}
	if len(g.frame) != 0 {
		t.Fatal("unwatched verification picture retained")
	}
}

func TestSpectatorRewardsRejectHeaderOnlyAndForeignProof(t *testing.T) {
	s, _, g, ticket := spectatorRewardFixture(t)
	proof := validRewardProof(t)
	if r := s.spectatorScreenReply("192.0.2.1:99", screenRequest(ticket, 'P', proof)); string(r) != "E" {
		t.Fatal("foreign proof accepted")
	}
	// A valid header with no scan used to pass DecodeConfig. It cannot prove
	// that any spectator would actually be able to decode the frame.
	cut := bytes.Index(proof, []byte{0xff, 0xda}) + 10
	if cut <= 10 {
		t.Fatal("missing JPEG scan")
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(proof[:cut])); err != nil {
		t.Fatal("fixture has no valid header", err)
	}
	if r := s.spectatorScreenReply("127.0.0.1:99", screenRequest(ticket, 'P', proof[:cut])); string(r) != "E" {
		t.Fatal("truncated proof accepted")
	}
	if g.rewardAvailability.Allows(time.Now()) {
		t.Fatal("bad proofs enabled rewards")
	}
}

func TestSpectatorRewardsRecoveryStageAndTicketIsolation(t *testing.T) {
	s, owner, g, ticket := spectatorRewardFixture(t)
	proof := validRewardProof(t)
	call := func(ticket string, kind byte, payload []byte) string {
		return string(s.spectatorScreenReply("127.0.0.1:99", screenRequest(ticket, kind, payload)))
	}
	if r := call(ticket, 'P', proof); r != "I" {
		t.Fatal(r)
	}
	previous := time.Now()
	g.rewardAvailability.BeginStage(previous)
	if r := call(ticket, 'Q', nil); r != "A" {
		t.Fatal("old stage did not require proof", r)
	}
	if g.rewardAvailability.Allows(time.Now()) {
		t.Fatal("old stage reactivated rewards")
	}
	g.lastUpload = time.Time{}
	if r := call(ticket, 'P', proof); r != "I" {
		t.Fatal(r)
	}
	if !g.rewardAvailability.Allows(time.Now()) {
		t.Fatal("new stage proof failed")
	}
	s.executeSpectatorScreenCommand(owner, []string{"screen", "off"})
	if g.rewardAvailability.Allows(time.Now()) {
		t.Fatal("off retained entitlement")
	}
	if r := call(ticket, 'P', proof); r != "E" {
		t.Fatal("revoked ticket accepted", r)
	}
	reply := strings.Split(s.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(reply) != 6 {
		t.Fatal(reply)
	}
	g2 := s.screenGrants[reply[3]]
	if g2.rewardAvailability != g.rewardAvailability {
		t.Fatal("reconnect lost match history")
	}
	if r := call(reply[3], 'Q', nil); r != "A" {
		t.Fatal(r)
	}
	if r := call(reply[3], 'P', proof); r != "I" {
		t.Fatal(r)
	}
	if !g2.rewardAvailability.Allows(time.Now()) {
		t.Fatal("recovery failed")
	}
	// A different game's battle gets fresh eligibility, never the old ticket's.
	if err := s.replaceCompetitiveBattle(100, 11, 2, []match.CompetitiveParticipant{{PlayerID: 2, RoleID: 1, TeamID: 1}, {PlayerID: 3, RoleID: 2, TeamID: 2}}, match.CompetitiveRuleConfig{}); err != nil {
		t.Fatal(err)
	}
	if s.matchRewardAvailability(100, 2).Allows(time.Now()) {
		t.Fatal("cross-game eligibility leak")
	}
}

func TestSpectatorRewardsHeartbeatAndProbeBudget(t *testing.T) {
	start := time.Unix(1000, 0)
	g := &spectatorScreenGrant{rewardAvailability: &match.RewardAvailability{}, rewardProofAt: start}
	refreshSpectatorRewards(g, start)
	for i := 1; i <= 19; i++ {
		refreshSpectatorRewards(g, start.Add(time.Duration(i)*time.Second))
		if rewardProofDue(g, start.Add(time.Duration(i)*time.Second)) {
			t.Fatal("unnecessary probe", i)
		}
	}
	if !rewardProofDue(g, start.Add(20*time.Second)) {
		t.Fatal("missing periodic proof")
	}
	if g.rewardAvailability.Allows(start.Add(23 * time.Second)) {
		t.Fatal("stale heartbeat remained eligible")
	}
	refreshSpectatorRewards(g, start.Add(24*time.Second))
	if g.rewardAvailability.Allows(start.Add(24*time.Second)) || !rewardProofDue(g, start.Add(24*time.Second)) {
		t.Fatal("heartbeat gap recovered without a new frame")
	}
}

func TestSpectatorRewardsSettlementHasExplicitZeroAndKeepsPriorPoints(t *testing.T) {
	s, owner, g, _ := spectatorRewardFixture(t)
	round := s.observablePetRound(owner, application.PetRoundSettlement{GameID: 99})
	if round.ObservableElapsedMS == nil || *round.ObservableElapsedMS != 0 {
		t.Fatal("zero fell back to wall time", round)
	}
	if points := s.observableCompetitivePoints(owner, 50); points != 0 {
		t.Fatal("unverified base points", points)
	}
	// A proof covering the entire already-started interval keeps the original
	// projection. At no point is this status supplied in a client reward packet.
	time.Sleep(2 * time.Millisecond) // Ensure the production clock has a whole millisecond.
	now := time.Now()
	g.rewardAvailability.Refresh(now.Add(-time.Minute), now.Add(time.Minute))
	if points := s.observableCompetitivePoints(owner, 50); points != 50 {
		t.Fatal("healthy base points lost", points)
	}
}

func TestSpectatorRewardsCompetitiveSettlementAndShortRound(t *testing.T) {
	s, owner, g, _ := spectatorRewardFixture(t)
	s.config.DailyPointRules.MinimumRoundSeconds = 30
	s.config.DailyPointRules.ShortRoundPoints = 2
	for _, elapsed := range []uint32{15000, 60000} {
		award, _, err := s.competitiveSettlementRewardEffectsAtElapsed(owner, competitiveSettlementCommit{Result: game.GameResultWin, Points: 50}, elapsed, false)
		if err != nil || award.FinalPoints != 0 {
			t.Fatalf("unobservable settlement elapsed=%d: %+v / %v", elapsed, award, err)
		}
	}
	time.Sleep(2 * time.Millisecond)
	now := time.Now()
	g.rewardAvailability.Refresh(now.Add(-time.Minute), now.Add(time.Minute))
	for _, elapsed := range []uint32{15000, 60000} {
		award, _, err := s.competitiveSettlementRewardEffectsAtElapsed(owner, competitiveSettlementCommit{Result: game.GameResultWin, Points: 50}, elapsed, false)
		if err != nil || (award.FinalPoints == 0) != (elapsed < 30000) {
			t.Fatalf("observable settlement elapsed=%d: %+v / %v", elapsed, award, err)
		}
		if elapsed == 15000 && award.FinalPoints != 0 {
			t.Fatal("short-round zero XP changed", award)
		}
	}
}

func TestSpectatorRewardsConfigRetiresGateAndAcceptsLegacyField(t *testing.T) {
	for _, option := range []struct {
		field string
		want  bool
	}{{"", false}, {`,"require_spectator_rewards":true`, false}, {`,"require_spectator_rewards":false`, false}} {
		path := filepath.Join(t.TempDir(), "server.json")
		data := `{"listeners":[{"name":"game","network":"tcp","address":"127.0.0.1:18000","response":{}}]` + option.field + `}`
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		config, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if config.RequireSpectatorRewards != option.want {
			t.Fatal("wrong deployment default", option)
		}
	}
}
