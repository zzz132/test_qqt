package persistence

import (
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestPersistedPlayerIDIsNotUsedAsOnlineIdentity(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// Multiple accounts may retain the same legacy value. The online session
	// layer allocates a separate temporary ID for each live connection.
	seed := game.DefaultPlayerProfile()
	seed.PlayerID = 2
	first, err := store.LoadOrCreate(t.Context(), 1000002, seed)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.LoadOrCreate(t.Context(), 1065537, seed)
	if err != nil {
		t.Fatal(err)
	}
	if first.PlayerID != seed.PlayerID || second.PlayerID != seed.PlayerID {
		t.Fatalf("legacy PlayerIDs changed: %d/%d, want %d", first.PlayerID, second.PlayerID, seed.PlayerID)
	}
	live := first
	live.PlayerID = 7
	if err := store.Save(t.Context(), 1000002, live); err != nil {
		t.Fatal(err)
	}
	persisted, err := store.Load(t.Context(), 1000002)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.PlayerID != seed.PlayerID {
		t.Fatalf("temporary online PlayerID leaked into storage: got %d want %d", persisted.PlayerID, seed.PlayerID)
	}
}

func TestPersistedPlayerIDMayUseClientVirtualRange(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	seed := game.DefaultPlayerProfile()
	seed.PlayerID = game.VirtualPlayerIDMinimum + 687
	created, err := store.LoadOrCreate(t.Context(), 2_000_001, seed)
	if err != nil {
		t.Fatal(err)
	}
	if created.PlayerID != seed.PlayerID {
		t.Fatalf("legacy persisted PlayerID changed unexpectedly: got %d want %d", created.PlayerID, seed.PlayerID)
	}

	persisted, err := store.Load(t.Context(), 2_000_001)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.PlayerID != seed.PlayerID {
		t.Fatalf("legacy persisted PlayerID was not retained: got %d want %d", persisted.PlayerID, seed.PlayerID)
	}
	if !game.IsHumanPlayerID(1) || game.IsHumanPlayerID(seed.PlayerID) {
		t.Fatalf("client identity boundary is not represented by the test range: %d", seed.PlayerID)
	}
	live := persisted
	live.PlayerID = 7
	if err := store.Save(t.Context(), 2_000_001, live); err != nil {
		t.Fatal(err)
	}
	persisted, err = store.Load(t.Context(), 2_000_001)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.PlayerID != seed.PlayerID {
		t.Fatalf("temporary online PlayerID leaked into storage: got %d want %d", persisted.PlayerID, seed.PlayerID)
	}
}

func TestOpenPlayerStoreKeepsLegacyPlayerID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := game.DefaultPlayerProfile()
	legacy.PlayerID = game.VirtualPlayerIDMinimum + 687
	if err := store.Save(t.Context(), 3_000_001, legacy); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile, err := store.Load(t.Context(), 3_000_001)
	if err != nil {
		t.Fatal(err)
	}
	if profile.PlayerID != legacy.PlayerID {
		t.Fatalf("reopening changed the legacy PlayerID: got %d want %d", profile.PlayerID, legacy.PlayerID)
	}
}
