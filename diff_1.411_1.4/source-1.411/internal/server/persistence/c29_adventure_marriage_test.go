package persistence

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

const c29Nonce = "0123456789abcdef0123456789abcdef"

func c29Store(t *testing.T) (*PlayerStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for i, uin := range []uint32{1000001, 1000002} {
		p := game.DefaultPlayerProfile()
		p.Gender = byte(i)
		p.Inventory = nil
		if i == 0 {
			p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(MarriageProposalItemID, 1)}
		}
		if err := store.Save(t.Context(), uin, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateMarriageProposal(t.Context(), 1000001, 1000002, "C29"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AnswerMarriageProposal(t.Context(), 1000002, 1000001, true); err != nil {
		t.Fatal(err)
	}
	return store, path
}
func c29Finalize(t *testing.T, store *PlayerStore, nonce string, id uint32) error {
	t.Helper()
	profiles := map[uint32]game.PlayerProfile{}
	var rewards []AdventureReward
	for _, uin := range []uint32{1000001, 1000002} {
		p, err := store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		profiles[uin] = p
		rewards = append(rewards, AdventureReward{UIN: uin, GameID: id, Final: true, Ready: true, Won: true, WholeElapsedMS: 60000})
	}
	return store.SaveAdventureMatchProfilesWithPetGrowth(t.Context(), profiles, nil, nil, nonce, rewards)
}
func c29Job(t *testing.T, store *PlayerStore) AdventureMarriageReward {
	t.Helper()
	jobs, err := store.PendingAdventureMarriageRewards(t.Context(), time.Now().Add(48*time.Hour), 128)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs=%+v err=%v", jobs, err)
	}
	return jobs[0]
}
func c29Loyalty(t *testing.T, store *PlayerStore) uint32 {
	t.Helper()
	m, err := store.LoadMarriage(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	return m.Loyalty
}
func c29Exec(t *testing.T, store *PlayerStore, sql string) {
	t.Helper()
	if _, err := store.db.ExecContext(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

func TestC29EnqueueAtomicWithFinalLedger(t *testing.T) {
	store, _ := c29Store(t)
	c29Exec(t, store, `CREATE TRIGGER c29_reject_enqueue BEFORE INSERT ON adventure_marriage_rewards BEGIN SELECT RAISE(ABORT,'C29 enqueue failure'); END`)
	if err := c29Finalize(t, store, c29Nonce, 70); err == nil {
		t.Fatal("enqueue error did not abort final transaction")
	}
	var n int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM adventure_reward_ledger WHERE finalized=1`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("partial final rows=%d err=%v", n, err)
	}
	c29Exec(t, store, `DROP TRIGGER c29_reject_enqueue`)
	if err := c29Finalize(t, store, c29Nonce, 70); err != nil {
		t.Fatal(err)
	}
	if job := c29Job(t, store); job.Delta != 3 {
		t.Fatalf("job=%+v", job)
	}
	if err := c29Finalize(t, store, c29Nonce, 70); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("replay=%v", err)
	}
	c29Job(t, store)
}

func TestC29DeliveryRollbackIncludesLevelPrizesAndCompletion(t *testing.T) {
	store, _ := c29Store(t)
	if _, _, err := store.SetMarriageLoyalty(t.Context(), 1000001, 349); err != nil {
		t.Fatal(err)
	}
	if err := c29Finalize(t, store, c29Nonce, 71); err != nil {
		t.Fatal(err)
	}
	job := c29Job(t, store)
	// Fail after intimacy and level inventory have been written, immediately
	// before marking the outbox done: all three effects must roll back.
	c29Exec(t, store, `CREATE TRIGGER c29_reject_done BEFORE UPDATE OF state ON adventure_marriage_rewards WHEN NEW.state='done' BEGIN SELECT RAISE(ABORT,'C29 completion failure'); END`)
	if _, err := store.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err == nil {
		t.Fatal("injected failure ignored")
	}
	if got := c29Loyalty(t, store); got != 349 {
		t.Fatalf("partial loyalty=%d", got)
	}
	var n int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM marriage_level_rewards WHERE level=2`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("partial prize count=%d err=%v", n, err)
	}
	c29Exec(t, store, `DROP TRIGGER c29_reject_done`)
	if ok, err := store.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || !ok {
		t.Fatalf("retry=%v,%v", ok, err)
	}
	if got := c29Loyalty(t, store); got != 352 {
		t.Fatalf("loyalty=%d", got)
	}
	if ok, err := store.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || ok {
		t.Fatalf("replay=%v,%v", ok, err)
	}
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM marriage_level_rewards WHERE level=2`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("prizes=%d err=%v", n, err)
	}
}

func TestC29RestartBeforeAndAfterDeliveryAndReusedGameID(t *testing.T) {
	store, path := c29Store(t)
	if err := c29Finalize(t, store, c29Nonce, 72); err != nil {
		t.Fatal(err)
	}
	before := c29Loyalty(t, store)
	job := c29Job(t, store)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.RecoverAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ok, err := reopened.ApplyAdventureMarriageReward(t.Context(), c29Job(t, reopened), time.Now()); err != nil || !ok {
		t.Fatalf("recover=%v,%v", ok, err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.RecoverAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ok, err := reopened.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || ok {
		t.Fatalf("postcommit replay=%v,%v", ok, err)
	}
	if got := c29Loyalty(t, reopened); got != before+3 {
		t.Fatalf("restart loyalty=%d", got)
	}
	nextNonce := "abcdef0123456789abcdef0123456789"
	if err := c29Finalize(t, reopened, nextNonce, 72); err != nil {
		t.Fatal(err)
	}
	if ok, err := reopened.ApplyAdventureMarriageReward(t.Context(), c29Job(t, reopened), time.Now()); err != nil || !ok {
		t.Fatalf("new run=%v,%v", ok, err)
	}
	if got := c29Loyalty(t, reopened); got != before+6 {
		t.Fatalf("new run loyalty=%d", got)
	}
}

func TestC29RetryBudgetAndRestartRecovery(t *testing.T) {
	store, _ := c29Store(t)
	if err := c29Finalize(t, store, c29Nonce, 73); err != nil {
		t.Fatal(err)
	}
	c29Exec(t, store, `CREATE TRIGGER c29_reject_intimacy BEFORE UPDATE OF loyalty ON marriages BEGIN SELECT RAISE(ABORT,'C29 intimacy failure'); END`)
	at := time.Now()
	for i := 0; i < AdventureMarriageMaxAttempts; i++ {
		job := c29Job(t, store)
		if job.Attempts != i {
			t.Fatalf("attempt=%d want=%d", job.Attempts, i)
		}
		_, err := store.ApplyAdventureMarriageReward(t.Context(), job, at)
		if err == nil {
			t.Fatal("injected award succeeded")
		}
		if err := store.RetryAdventureMarriageReward(t.Context(), job, at, err); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Minute)
	}
	jobs, err := store.PendingAdventureMarriageRewards(t.Context(), at.Add(24*time.Hour), 128)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("exhausted job still retried: %+v %v", jobs, err)
	}
	var state string
	var attempts int
	if err := store.db.QueryRowContext(t.Context(), `SELECT state,attempts FROM adventure_marriage_rewards`).Scan(&state, &attempts); err != nil || state != "failed" || attempts != 8 {
		t.Fatalf("terminal=%s/%d %v", state, attempts, err)
	}
	c29Exec(t, store, `DROP TRIGGER c29_reject_intimacy`)
	if err := store.RecoverAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	job := c29Job(t, store)
	if job.Attempts != 0 || job.Delta != 3 {
		t.Fatalf("recovered=%+v", job)
	}
	if ok, err := store.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || !ok {
		t.Fatalf("recover=%v,%v", ok, err)
	}
}

func TestC29DivorceRetainsCancelledAuditAndNeverCreditsNewMarriage(t *testing.T) {
	store, _ := c29Store(t)
	if err := c29Finalize(t, store, c29Nonce, 74); err != nil {
		t.Fatal(err)
	}
	job := c29Job(t, store)
	if err := store.Divorce(t.Context(), 1000001, 1000002); err != nil {
		t.Fatal(err)
	}
	// Retaining the job after the old marriage disappears is required for an
	// auditable terminal result; an ON DELETE CASCADE would silently lose it.
	if ok, err := store.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || ok {
		t.Fatalf("divorced award=%v,%v", ok, err)
	}
	var state string
	if err := store.db.QueryRowContext(t.Context(), `SELECT state FROM adventure_marriage_rewards`).Scan(&state); err != nil || state != "cancelled" {
		t.Fatalf("state=%s %v", state, err)
	}
	if err := store.RecoverAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if jobs, err := store.PendingAdventureMarriageRewards(t.Context(), time.Now().Add(time.Hour), 128); err != nil || len(jobs) != 0 {
		t.Fatalf("cancelled replay=%+v %v", jobs, err)
	}
}

func TestC29CodexFractionReservationRollsBackAndIsNotReplayed(t *testing.T) {
	store, _ := c29Store(t)
	for _, uin := range []uint32{1000001, 1000002} {
		if _, err := store.PetCodexDailySnapshotAt(t.Context(), uin, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	c29Exec(t, store, `UPDATE player_pet_codex_daily SET intimacy_bps=1000 WHERE uin=1000002`)
	c29Exec(t, store, `CREATE TRIGGER c29_reject_fraction_enqueue BEFORE INSERT ON adventure_marriage_rewards BEGIN SELECT RAISE(ABORT,'C29 fraction enqueue failure'); END`)
	if err := c29Finalize(t, store, c29Nonce, 75); err == nil {
		t.Fatal("injected enqueue failure ignored")
	}
	var n int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pet_codex_marriage_remainders`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("uncommitted fraction leaked n=%d err=%v", n, err)
	}
	c29Exec(t, store, `DROP TRIGGER c29_reject_fraction_enqueue`)
	if err := c29Finalize(t, store, c29Nonce, 75); err != nil {
		t.Fatal(err)
	}
	var remainder uint32
	readRemainder := func(want uint32) {
		t.Helper()
		if err := store.db.QueryRowContext(t.Context(), `SELECT remainder FROM pet_codex_marriage_remainders`).Scan(&remainder); err != nil || remainder != want {
			t.Fatalf("remainder=%d want=%d err=%v", remainder, want, err)
		}
	}
	readRemainder(600)
	job := c29Job(t, store)
	if err := c29Finalize(t, store, c29Nonce, 75); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("replay=%v", err)
	}
	readRemainder(600)
	// Mutating a stale work descriptor must not overwrite its persisted award.
	job.Delta = 999
	job.UIN = 1000002
	job.SpouseUIN = 1000001
	if ok, err := store.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || !ok {
		t.Fatalf("deliver=%v,%v", ok, err)
	}
	if got := c29Loyalty(t, store); got != 3 {
		t.Fatalf("trusted descriptor rather than ledger: %d", got)
	}
	readRemainder(600)
}

func TestC29AbruptProcessExitAtDeliveryBoundary(t *testing.T) {
	if path := os.Getenv("QQT_C29_CRASH_DB"); path != "" {
		store, err := OpenPlayerStore(path)
		if err != nil {
			t.Fatal(err)
		}
		job := c29Job(t, store)
		if os.Getenv("QQT_C29_CRASH_PHASE") == "after_commit" {
			if ok, err := store.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || !ok {
				t.Fatalf("commit=%v,%v", ok, err)
			}
		} else {
			tx, err := store.db.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			marriage, err := loadMarriageQuery(t.Context(), tx, job.UIN)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := addMarriageIntimacyTx(t.Context(), tx, marriage, job.Delta, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(t.Context(), `UPDATE adventure_marriage_rewards SET state='done' WHERE run_nonce=? AND game_id=? AND marriage_id=?`, job.RunNonce, job.GameID, job.MarriageID); err != nil {
				t.Fatal(err)
			}
			// Deliberately omit Commit, Rollback, Close and deferred cleanup. This
			// child process terminates with intimacy, prizes and status uncommitted.
		}
		os.Exit(0)
	}
	for _, phase := range []string{"before_commit", "after_commit"} {
		t.Run(phase, func(t *testing.T) {
			store, path := c29Store(t)
			if _, _, err := store.SetMarriageLoyalty(t.Context(), 1000001, 349); err != nil {
				t.Fatal(err)
			}
			if err := c29Finalize(t, store, c29Nonce, 76); err != nil {
				t.Fatal(err)
			}
			job := c29Job(t, store)
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := exec.CommandContext(t.Context(), executable, "-test.run=^TestC29AbruptProcessExitAtDeliveryBoundary$", "-test.timeout=15s")
			command.Env = append(os.Environ(), "QQT_C29_CRASH_DB="+path, "QQT_C29_CRASH_PHASE="+phase)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("crash child=%v %s", err, output)
			}
			reopened, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			want := uint32(349)
			if phase == "after_commit" {
				want = 352
			}
			if got := c29Loyalty(t, reopened); got != want {
				t.Fatalf("after abrupt exit loyalty=%d want=%d", got, want)
			}
			if err := reopened.RecoverAdventureMarriageRewards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if applied, err := reopened.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || applied != (phase == "before_commit") {
				t.Fatalf("recovery=%v,%v phase=%s", applied, err, phase)
			}
			if got := c29Loyalty(t, reopened); got != 352 {
				t.Fatalf("final loyalty=%d", got)
			}
			var prizes int
			if err := reopened.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM marriage_level_rewards WHERE level=2`).Scan(&prizes); err != nil || prizes != 2 {
				t.Fatalf("prizes=%d %v", prizes, err)
			}
		})
	}
}
