package probe

import (
	"strconv"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

// Temporary stores and synthetic damage telemetry, never a native/BOSS proof.
func TestContestLaterDamageNeedsFreshAttestation(t *testing.T) {
	server, owner, _ := contestTestParty(t)
	run := server.contest(99)
	if !server.contestDamage(run, 1, 10, 100, time.Now()) {
		t.Fatal("first hit rejected")
	}
	server.executeContestCommand(owner, []string{"events", "attest", run.id, "1", "100", "0"})
	if !run.attested {
		t.Fatal("matching initial summary rejected")
	}
	if !server.contestDamage(run, 2, 20, 200, time.Now()) {
		t.Fatal("second hit rejected")
	}
	if run.attested {
		t.Fatal("a later accepted hit left the stale summary certified")
	}
	if !run.complete {
		t.Fatal("normal late hit destroyed completeness")
	}
	server.executeContestCommand(owner, []string{"events", "attest", run.id, "2", "300", "0"})
	if !run.attested {
		t.Fatal("fresh summary rejected")
	}
	if !server.contestDamage(run, 2, 20, 200, time.Now()) || !run.attested {
		t.Fatal("duplicate hit invalidated an unchanged summary")
	}
}

func TestContestDamageFlushKeepsFiveMinuteCutoff(t *testing.T) {
	server, owner, _ := contestTestParty(t)
	run := server.contest(99)
	run.mu.Lock()
	run.result.StartedAt = time.Now().Add(-305 * time.Second)
	run.finishingAt = time.Now().Add(-5 * time.Second)
	run.finishStatus = "timeout"
	run.mu.Unlock()
	if !server.contestDamage(run, 1, 299999, 100, time.Now()) {
		t.Fatal("valid queued hit lost during bounded finish flush")
	}
	if server.contestDamage(run, 2, 300001, 200, time.Now()) {
		t.Fatal("flush extended the scoring clock beyond five minutes")
	}
	server.executeContestCommand(owner, []string{"events", "attest", run.id, "1", strconv.FormatUint(run.result.Damage, 10), "0"})
	if !run.attested {
		t.Fatal("drained summary not accepted after return to room")
	}
	if server.contestDamage(run, 2, 300000, 200, run.result.StartedAt.Add(309*time.Second)) {
		t.Fatal("damage accepted after bounded flush expires")
	}
}

func TestContestDamageFinishWaitsForDrainOrBoundedPartialRecord(t *testing.T) {
	for _, attested := range []bool{true, false} {
		t.Run(strconv.FormatBool(attested), func(t *testing.T) {
			server, owner, _ := contestTestParty(t)
			run := server.contest(99)
			if !server.contestDamage(run, 1, 10, 100, time.Now()) {
				t.Fatal("valid hit rejected")
			}
			finish := time.Now()
			run.mu.Lock()
			run.finishingAt, run.finishStatus = finish, "failed"
			run.mu.Unlock()
			if server.finalizeContestAt(99, finish.Add(time.Second), true) {
				t.Fatal("finish skipped minimum drain window")
			}
			if server.finalizeContestAt(99, finish.Add(7*time.Second), true) {
				t.Fatal("finish discarded a still-pending summary before grace")
			}
			stored, err := server.playerStore.ContestResult(t.Context(), run.id)
			if err != nil || stored.Status != "running" {
				t.Fatalf("provisional state published as finished: %+v %v", stored, err)
			}
			ready := finish.Add(contestDamageFlushGrace)
			if attested {
				server.executeContestCommand(owner, []string{"events", "attest", run.id, "1", "100", "0"})
				ready = finish.Add(contestDamageFlushMinimum)
			}
			if !server.finalizeContestAt(99, ready, true) {
				t.Fatal("ready or expired run did not finish")
			}
			stored, err = server.playerStore.ContestResult(t.Context(), run.id)
			if err != nil || stored.Status != "failed" || stored.Damage != 100 || stored.InformationComplete != attested {
				t.Fatalf("committed completion differs: %+v %v", stored, err)
			}
			if server.contest(99) != nil {
				t.Fatal("finished run retained as active")
			}
			if server.contestDamage(run, 2, 20, 200, time.Now()) {
				t.Fatal("saved result still accepted damage")
			}
		})
	}
}

func TestContestDamageFlushTicketSurvivesRoomReturnOnlyWithinGrace(t *testing.T) {
	server, owner, _ := contestTestParty(t)
	run := server.contest(99)
	grant := &spectatorScreenGrant{owner: owner, uin: owner.UIN, roomID: owner.RoomID, gameID: 99, publish: true, contest: run}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.CompleteMatch(99); err != nil {
		t.Fatal(err)
	}
	// Once the game has returned to its retained/preparing room, normal
	// publishing is invalid. Only this exact run's short flush can remain.
	run.mu.Lock()
	run.finishingAt = time.Now().Add(-5 * time.Second)
	run.mu.Unlock()
	if reason := server.screenGrantFailure(grant); reason != "" {
		t.Fatalf("queued damage lost its original ticket after room return: %s", reason)
	}
	owner.transportClosed.Store(true)
	if server.screenGrantFailure(grant) == "" {
		t.Fatal("flush bypassed closed-connection authorization")
	}
	owner.transportClosed.Store(false)
	run.mu.Lock()
	run.finishingAt = time.Now().Add(-9 * time.Second)
	run.mu.Unlock()
	if server.screenGrantFailure(grant) == "" {
		t.Fatal("expired damage flush retained publishing authority")
	}
	run.mu.Lock()
	run.kind, run.finishingAt = contests.Speedrun, time.Now().Add(-5*time.Second)
	run.mu.Unlock()
	if server.screenGrantFailure(grant) == "" {
		t.Fatal("damage-only grace leaked to ordinary speedrun publishing")
	}
}
