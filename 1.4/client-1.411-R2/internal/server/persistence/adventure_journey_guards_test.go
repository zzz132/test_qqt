package persistence

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

func TestRouteJourneyReadyLedgerRouteSnapshotCannotBeRewritten(t *testing.T) {
	for _, routes := range [][2]uint32{{13, 3}, {13, 0}, {0, 13}} {
		t.Run(fmt.Sprintf("%d_to_%d", routes[0], routes[1]), func(t *testing.T) {
			store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "route.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			const nonce = "0123456789abcdef0123456789abcdef"
			if err := store.InitializeAdventureRewards(t.Context(), nonce, []AdventureReward{{UIN: 1, GameID: 7}}); err != nil {
				t.Fatal(err)
			}
			write := func(r AdventureReward) error {
				t.Helper()
				tx, err := store.db.BeginTx(t.Context(), nil)
				if err != nil {
					return err
				}
				defer tx.Rollback()
				if err = writeAdventureRewardTx(t.Context(), tx, nonce, r); err != nil {
					return err
				}
				return tx.Commit()
			}
			original := AdventureReward{UIN: 1, GameID: 7, RouteID: routes[0], Ready: true, BaseCourage: 100, AwardMultiplier: 1}
			if err := write(original); err != nil {
				t.Fatal("initial registration cannot bind its first captured route", err)
			}
			changed := original
			changed.RouteID, changed.BaseCourage = routes[1], 999
			var mismatch *AdventureRewardRouteMismatchError
			if err := write(changed); !errors.As(err, &mismatch) || mismatch.UIN != 1 || mismatch.GameID != 7 {
				t.Fatal("ready original route was rewritten or mismatch misclassified", err)
			}
			rows, err := store.PendingAdventureRewards(t.Context(), nonce, 7)
			if err != nil || len(rows) != 1 || rows[0].RouteID != routes[0] || rows[0].BaseCourage != 100 {
				t.Fatal("rejected update partially changed route/base", rows, err)
			}
			if err := write(original); err != nil {
				t.Fatal("same-route retry was rejected", err)
			}
			original.Final = true
			if err := write(original); err != nil {
				t.Fatal("same-route finalization was rejected", err)
			}
			if err := write(original); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
				t.Fatal("same-route finalized repeat lost old idempotency", err)
			}
		})
	}
}
