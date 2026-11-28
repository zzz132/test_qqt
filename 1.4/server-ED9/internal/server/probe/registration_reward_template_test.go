package probe

import (
	"io"
	"net"
	"path/filepath"
	"testing"

	"qqtang/internal/accountauth"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	gmserver "qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func TestRegistrationRewardTemplateWiresLauncherCreation(t *testing.T) {
	root := t.TempDir()
	store, err := persistence.OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	captures, err := capture.Open(filepath.Join(root, "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer captures.Close()
	settings := gmserver.NewSettingsStore("")
	value := settings.Snapshot()
	value.RegistrationMode = gmserver.RegistrationDirect
	value.RegistrationIPLimit = 10
	value.RegistrationInitial.Money = 10
	value.RegistrationReward = persistence.RegistrationRewardTemplate{Enabled: true, Money: 25, Items: []persistence.RewardItem{{ItemID: 20044, Quantity: 2}}}
	if err := settings.Update(value); err != nil {
		t.Fatal(err)
	}
	seed := game.DefaultPlayerProfile()
	seed.Inventory = nil
	server := &Server{config: Config{SeedUIN: 1000001, PlayerProfile: &seed, GMSettings: settings}, playerStore: store, capture: captures, logWriter: io.Discard, itemKindsByID: map[uint16]string{20044: "functional-prop"}}
	register := func(uin uint32) accountauth.Message {
		t.Helper()
		serverSide, clientSide := net.Pipe()
		defer serverSide.Close()
		defer clientSide.Close()
		callAuthHandler(t, server, serverSide, &connectionSession{}, registrationTestFrame(t, uin, "register8"))
		return readAuthTestMessage(t, clientSide)
	}
	first := register(14001)
	if !first.Accepted {
		t.Fatalf("registration=%+v", first)
	}
	profile, err := store.Load(t.Context(), 14001)
	if err != nil || profile.GameInfo.Money != 35 {
		t.Fatalf("profile=%+v,%v", profile, err)
	}
	item, found, err := store.InventoryItem(t.Context(), 14001, 20044)
	if err != nil || !found || item.NumOfItem != 2 {
		t.Fatalf("item=%+v,%t,%v", item, found, err)
	}
	if repeated := register(14001); repeated.Accepted {
		t.Fatal("existing account registered again")
	}
	value = settings.Snapshot()
	value.RegistrationMode = gmserver.RegistrationApproval
	value.RegistrationReward.Money = 7
	value.RegistrationReward.Items[0].Quantity = 3
	if err := settings.Update(value); err != nil {
		t.Fatal(err)
	}
	if pending := register(14002); !pending.Accepted {
		t.Fatalf("pending=%+v", pending)
	}
	if err := settings.UpdateRegistrationReward(persistence.RegistrationRewardTemplate{Enabled: true, Money: 999}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReviewRegistration(t.Context(), 14002, true); err != nil {
		t.Fatal(err)
	}
	profile, err = store.Load(t.Context(), 14002)
	if err != nil || profile.GameInfo.Money != 17 {
		t.Fatalf("approval snapshot=%+v,%v", profile, err)
	}
	// Even a manually loaded template cannot award an unknown catalog item.
	if err := settings.UpdateRegistrationReward(persistence.RegistrationRewardTemplate{Enabled: true, Items: []persistence.RewardItem{{ItemID: 19999, Quantity: 1}}}); err != nil {
		t.Fatal(err)
	}
	if invalid := register(14003); invalid.Accepted {
		t.Fatal("unknown configured item accepted")
	}
	if requests, err := store.PendingRegistrations(t.Context()); err != nil || len(requests) != 0 {
		t.Fatalf("invalid request persisted=%+v,%v", requests, err)
	}
}
