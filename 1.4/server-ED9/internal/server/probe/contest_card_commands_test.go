package probe

import (
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestContestAuxiliaryCardCommandsRejectWithoutEffects(t *testing.T) {
	for _, kind := range []contests.Kind{contests.Speedrun, contests.Damage, contests.LowTier} {
		for _, command := range []string{"vip use 30121", "card use 4052", "card use 4055", "card use 4058", "card use 4061", "card use 4062"} {
			t.Run(string(kind)+"/"+command, func(t *testing.T) {
				store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "cards.db"))
				if err != nil {
					t.Fatal(err)
				}
				defer store.Close()
				var id uint16
				if _, err = fmt.Sscanf(command, strings.Fields(command)[0]+" use %d", &id); err != nil {
					t.Fatal(err)
				}
				const uin uint32 = 1000001
				profile := game.DefaultPlayerProfile()
				profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(id, 1)}
				if err = store.Save(t.Context(), uin, profile); err != nil {
					t.Fatal(err)
				}
				before, err := store.Load(t.Context(), uin)
				if err != nil {
					t.Fatal(err)
				}
				run := &contestRuntime{kind: kind, uin: uin, roomID: 400}
				server := &Server{playerStore: store, logWriter: io.Discard, contestRuns: map[uint32]*contestRuntime{77: run}}
				// The account's battle is on another connection. This connection has no game ID.
				session := &connectionSession{UIN: uin, RoomID: 1, Profile: profile}
				message, after := server.executePlayerFeatureCommand(session, command)
				if after != nil || !strings.Contains(message, "对局外") {
					t.Fatalf("auxiliary card accepted: %s", message)
				}
				current, err := store.Load(t.Context(), uin)
				if err != nil || !reflect.DeepEqual(before, current) || !reflect.DeepEqual(profile, session.Profile) {
					t.Fatalf("rejected command changed profile: %v", err)
				}
				if effect, _, ok := persistence.TimedEffectSpec(id); ok {
					if _, _, active, err := store.ActiveTimedEffect(t.Context(), uin, effect, time.Now()); err != nil || active {
						t.Fatalf("rejected command activated effect: %v", err)
					}
				}
				// The same ordinary-room action becomes valid once the account's event ends.
				run.finished = true
				message, after = server.executePlayerFeatureCommand(session, command)
				if after == nil {
					t.Fatalf("ordinary room card refused: %s", message)
				}
				if _, found, err := store.InventoryItem(t.Context(), uin, id); err != nil || found {
					t.Fatalf("ordinary card not consumed: %v", err)
				}
				if effect, _, ok := persistence.TimedEffectSpec(id); ok {
					if _, _, active, err := store.ActiveTimedEffect(t.Context(), uin, effect, time.Now()); err != nil || !active {
						t.Fatalf("ordinary card not activated: %v", err)
					}
				} else if _, found, err := store.InventoryItem(t.Context(), uin, persistence.VIPActiveItemID); err != nil || !found {
					t.Fatalf("ordinary VIP not activated: %v", err)
				}
			})
		}
	}
}
