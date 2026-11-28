package probe

import (
	"database/sql"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Fixed released C17 UI order, independently checked against its actual pyc.
var releasedPetCodexCards = []uint16{
	28047, 28049, 28042, 28026, 28050, 28051, 28041, 28052,
	28057, 28079, 28080, 28048, 28017, 28023, 28031, 28032,
	28033, 28034, 28053, 28054, 28055, 28056, 28029, 28058,
	28024, 28016, 28019, 28045, 28018, 28025, 28028, 28059,
	28060, 28061, 28062, 28063, 28064, 28027, 28040, 28044,
	28046, 28065, 28066, 28067, 28068, 28069, 28070, 28071,
	28072, 28073, 28074, 28014, 28043, 28008, 28013, 28010,
	28075, 28076, 28077, 28078, 28038, 28039, 28006, 28036,
}

func assertPetCodexCatalogPages(t *testing.T, pages []string, request, catalog string, cards []uint16, states map[uint16]int, daily persistence.PetCodexDailySnapshot) {
	t.Helper()
	pageCount := (len(cards) + 11) / 12
	if len(pages) != pageCount {
		t.Fatalf("expected %d pages, got %v", pageCount, pages)
	}
	var snapshot string
	var rows []string
	for index, page := range pages {
		parts := strings.Split(page, "|")
		if len(parts) != 9 {
			t.Fatalf("invalid v4 record: %q", page)
		}
		if index == 0 {
			snapshot = parts[2]
		}
		if snapshot == "" || parts[0] != "宠物图鉴4" || parts[1] != request || parts[2] != snapshot || parts[3] != catalog || parts[4] != daily.DayKey || parts[5] != strconv.Itoa(index) || parts[6] != strconv.Itoa(pageCount) {
			t.Fatalf("wrong snapshot identity/page: %q", page)
		}
		wantHeader := fmt.Sprintf("%d,%d,%d,%d,%d,%d,%d", len(cards), daily.ActivatedCount,
			daily.PointBPS, daily.CourageBPS, daily.MoneyBPS, daily.IntimacyBPS, daily.MaterialBPS)
		if parts[7] != wantHeader {
			t.Fatalf("header = %q, want %q", parts[7], wantHeader)
		}
		pageRows := strings.Split(parts[8], ";")
		wantRows := 12
		if index == pageCount-1 {
			wantRows = len(cards) - index*12
		}
		if len(pageRows) != wantRows {
			t.Fatalf("page %d has %d rows, want %d", index, len(pageRows), wantRows)
		}
		rows = append(rows, pageRows...)
		wire, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("QQT_PET_CODEX|1000001|" + page))
		if err != nil || len(wire) > 500 {
			t.Fatalf("native notice size %d: %v", len(wire), err)
		}
	}
	if len(rows) != len(cards) {
		t.Fatalf("got %d total rows, want %d", len(rows), len(cards))
	}
	for index, card := range cards {
		if want := fmt.Sprintf("%d,%d", card, states[card]); rows[index] != want {
			t.Fatalf("row %d = %q, want %q", index, rows[index], want)
		}
	}
}

func currentPetCodexCards() []uint16 {
	var cards []uint16
	for _, pet := range petplan.AllCodex() {
		cards = append(cards, pet.CardItemID)
	}
	return cards
}

func TestPetCodexLegacyCatalogCompleteReleasedViewAndCurrentView(t *testing.T) {
	for _, catalog := range []string{"72250477", petCodexCatalogVersion()} {
		t.Run(catalog, func(t *testing.T) {
			server, session := codexSnapshotServer(t)
			now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
			if _, err := server.playerStore.GrantPet(t.Context(), session.UIN, 25909, "owned fixture"); err != nil {
				t.Fatal(err)
			}
			cards := append([]uint16(nil), releasedPetCodexCards...)
			if catalog != "72250477" {
				cards = currentPetCodexCards()
			}
			request := []string{"petcodex", "4", "legacy-view", catalog}
			pages := server.readPetCodexSnapshot(session, request, now)
			assertPetCodexCatalogPages(t, pages, request[2], catalog, cards, map[uint16]int{28047: 1}, persistence.PetCodexDailySnapshot{DayKey: "2026-11-12"})
			if session.petCodexRead.catalog != catalog {
				t.Fatalf("cache catalog = %q", session.petCodexRead.catalog)
			}
		})
	}
}

func TestPetCodexLegacyCatalogRejectsUnknown(t *testing.T) {
	server, session := codexSnapshotServer(t)
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	// A rejected catalog must not query SQLite, consume the read throttle, or
	// create a cache, even when no database is available.
	server.playerStore.Close()
	for _, catalog := range []string{"bad", "0", "72250478", "62659878"} {
		got := server.readPetCodexSnapshot(session, []string{"petcodex", "4", "unknown", catalog}, now)
		if !reflect.DeepEqual(got, []string{"宠物图鉴4错误|unknown|catalog"}) || !reflect.DeepEqual(session.petCodexRead, petCodexReadCache{}) {
			t.Fatalf("unknown catalog %q: %v, cache %+v", catalog, got, session.petCodexRead)
		}
	}
}

func TestPetCodexLegacyCatalogReviewedAndFutureAppendBoundary(t *testing.T) {
	var reviewed []petplan.CodexPet
	for _, card := range append(append([]uint16(nil), releasedPetCodexCards...), 28085) {
		var pet petplan.CodexPet
		pet.CardItemID = card
		reviewed = append(reviewed, pet)
	}
	if got := petCodexCatalogHash(reviewed); got != "62659879" {
		t.Fatalf("reviewed 65-card hash = %q", got)
	}
	if got := petCodexCatalogHash(reviewed[:64]); got != "72250477" {
		t.Fatalf("released 64-card hash = %q", got)
	}
	future := append([]petplan.CodexPet(nil), reviewed...)
	var extra petplan.CodexPet
	extra.CardItemID = 28086
	future = append(future, extra)
	for _, plan := range [][]petplan.CodexPet{reviewed, reviewed[:64], future, petplan.AllCodex()} {
		view, ok := petCodexCatalogView(plan, "72250477")
		if !ok || len(view) != 64 {
			t.Fatalf("known released view rejected from %d-card plan", len(plan))
		}
		for i, card := range releasedPetCodexCards {
			if view[i].CardItemID != card {
				t.Fatalf("released row %d changed", i)
			}
		}
		if current, ok := petCodexCatalogView(plan, petCodexCatalogHash(plan)); !ok || len(current) != len(plan) {
			t.Fatal("exact full catalog rejected")
		}
	}
	mutations := map[string][]petplan.CodexPet{
		"missing known": append([]petplan.CodexPet(nil), reviewed[1:]...),
		"changed known": append([]petplan.CodexPet(nil), reviewed...),
		"changed order": append([]petplan.CodexPet(nil), reviewed...),
		"too short":     append([]petplan.CodexPet(nil), reviewed[:63]...),
	}
	mutations["changed known"][63].CardItemID = 28085
	mutations["changed order"][0], mutations["changed order"][1] = mutations["changed order"][1], mutations["changed order"][0]
	for name, changed := range mutations {
		t.Run(name, func(t *testing.T) {
			if view, ok := petCodexCatalogView(changed, "72250477"); ok {
				t.Fatalf("changed released catalog accepted: %d cards", len(view))
			}
		})
	}
	if _, ok := petCodexCatalogView(reviewed, petCodexCatalogHash(reviewed[:63])); ok {
		t.Fatal("unlisted prefix hash accepted")
	}
}

func TestPetCodexLegacyCatalogCacheCannotMixInitialOrMissingPages(t *testing.T) {
	for _, firstCatalog := range []string{"72250477", petCodexCatalogVersion()} {
		t.Run(firstCatalog, func(t *testing.T) {
			server, session := codexSnapshotServer(t)
			now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
			otherCatalog := petCodexCatalogVersion()
			if firstCatalog == otherCatalog {
				otherCatalog = "72250477"
			}
			request := []string{"petcodex", "4", "same-request", firstCatalog}
			first := server.readPetCodexSnapshot(session, request, now)
			if len(first) != 6 {
				t.Fatal(first)
			}
			firstToken := session.petCodexRead.snapshot
			if replay := server.readPetCodexSnapshot(session, request, now); !reflect.DeepEqual(replay, first) {
				t.Fatal("same-view initial replay changed")
			}
			otherRequest := append([]string(nil), request...)
			otherRequest[3] = otherCatalog
			if got := server.readPetCodexSnapshot(session, otherRequest, now); !reflect.DeepEqual(got, []string{"宠物图鉴4错误|same-request|busy"}) {
				t.Fatal("cross-catalog initial replay bypassed throttle or returned cached pages", got)
			}
			mixedRetry := append(append([]string(nil), otherRequest...), firstToken, "5,1")
			if got := server.readPetCodexSnapshot(session, mixedRetry, now); !reflect.DeepEqual(got, []string{"宠物图鉴4错误|same-request|expired"}) {
				t.Fatal("cross-catalog missing-page replay returned cached pages", got)
			}
			second := server.readPetCodexSnapshot(session, otherRequest, now.Add(2*time.Second))
			cards := append([]uint16(nil), releasedPetCodexCards...)
			if otherCatalog != "72250477" {
				cards = currentPetCodexCards()
			}
			assertPetCodexCatalogPages(t, second, request[2], otherCatalog, cards, nil, persistence.PetCodexDailySnapshot{DayKey: "2026-11-12"})
			secondToken := session.petCodexRead.snapshot
			if secondToken == firstToken {
				t.Fatal("catalog switch reused the old snapshot token")
			}
			server.playerStore.Close()
			if replay := server.readPetCodexSnapshot(session, otherRequest, now.Add(3*time.Second)); !reflect.DeepEqual(replay, second) {
				t.Fatal("same-view replay queried closed database or changed pages", replay)
			}
			validRetry := append(append([]string(nil), otherRequest...), secondToken, "5,1")
			if got := server.readPetCodexSnapshot(session, validRetry, now.Add(3*time.Second)); !reflect.DeepEqual(got, []string{second[5], second[1]}) {
				t.Fatal("valid missing-page replay failed without database", got)
			}
			for _, retry := range [][]string{
				append(append([]string(nil), request...), firstToken, "5"),
				append(append([]string(nil), request...), secondToken, "5"),
				append(append([]string(nil), otherRequest...), firstToken, "5"),
			} {
				if got := server.readPetCodexSnapshot(session, retry, now.Add(3*time.Second)); !reflect.DeepEqual(got, []string{"宠物图鉴4错误|same-request|expired"}) {
					t.Fatal("old/mismatched catalog-token replay accepted", retry, got)
				}
			}
		})
	}
}

func TestPetCodexLegacyCatalogFullActivationKeepsDurableBonuses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	session := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	previousDay := now.Add(-24 * time.Hour)
	frozen, err := store.PetCodexDailySnapshotAt(t.Context(), session.UIN, previousDay)
	if err != nil || frozen.ActivatedCount != 0 {
		t.Fatalf("empty daily aggregate: %+v, %v", frozen, err)
	}
	fixture, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fixture.Close() })
	tx, err := fixture.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	states := make(map[uint16]int)
	for _, pet := range petplan.AllCodex() {
		if _, err := tx.ExecContext(t.Context(), `INSERT INTO player_pet_codex_activations
			(uin, pet_type_id, activated_unix, effective_day) VALUES(?, ?, ?, '')`, session.UIN, pet.PetTypeID, now.Add(-48*time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
		states[pet.CardItemID] = 2
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	cards := currentPetCodexCards()
	fullCount := uint32(len(cards))
	// A GM/history change after daily initialization must not alter the full
	// view's existing frozen count or rates. Only legacy projection changes it.
	unchanged := server.readPetCodexSnapshot(session, []string{"petcodex", "4", "frozen-full", petCodexCatalogVersion()}, previousDay)
	assertPetCodexCatalogPages(t, unchanged, "frozen-full", petCodexCatalogVersion(), cards, states, frozen)
	before, err := store.PetCodexDailySnapshotAt(t.Context(), session.UIN, now)
	if err != nil || before.ActivatedCount != fullCount {
		t.Fatalf("full daily aggregate: %+v, %v", before, err)
	}
	beforeBonuses, err := store.PetCodexBonusesAt(t.Context(), session.UIN, now)
	if err != nil || len(beforeBonuses) != 5 {
		t.Fatalf("full reward lookup: %v, %v", beforeBonuses, err)
	}
	readStoredDaily := func() [7]uint32 {
		t.Helper()
		var values [7]uint32
		err := fixture.QueryRowContext(t.Context(), `SELECT activated_count, point_bps, courage_bps,
			money_bps, intimacy_bps, material_bps,
			(SELECT count(*) FROM player_pet_codex_activations WHERE uin = ?)
			FROM player_pet_codex_daily WHERE uin = ? AND day_key = ?`, session.UIN, session.UIN, before.DayKey).
			Scan(&values[0], &values[1], &values[2], &values[3], &values[4], &values[5], &values[6])
		if err != nil || values[0] != fullCount || values[6] != fullCount {
			t.Fatalf("durable %d-card state: %v, %v", fullCount, values, err)
		}
		return values
	}
	storedBefore := readStoredDaily()
	legacy := server.readPetCodexSnapshot(session, []string{"petcodex", "4", "all-active", "72250477"}, now)
	visible := before
	visible.ActivatedCount = 64
	assertPetCodexCatalogPages(t, legacy, "all-active", "72250477", releasedPetCodexCards, states, visible)
	current := server.readPetCodexSnapshot(session, []string{"petcodex", "4", "all-active", petCodexCatalogVersion()}, now.Add(2*time.Second))
	assertPetCodexCatalogPages(t, current, "all-active", petCodexCatalogVersion(), cards, states, before)
	if got := readStoredDaily(); got != storedBefore {
		t.Fatalf("display read changed durable count/bonuses/activations: %v -> %v", storedBefore, got)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after, err := reopened.PetCodexDailySnapshotAt(t.Context(), session.UIN, now)
	if err != nil || after != before {
		t.Fatalf("daily aggregate changed after reopen: %+v -> %+v, %v", before, after, err)
	}
	afterBonuses, err := reopened.PetCodexBonusesAt(t.Context(), session.UIN, now)
	if err != nil || !reflect.DeepEqual(afterBonuses, beforeBonuses) {
		t.Fatalf("settlement bonus lookup changed: %v -> %v, %v", beforeBonuses, afterBonuses, err)
	}
	if got := readStoredDaily(); got != storedBefore {
		t.Fatalf("reopen changed durable state: %v -> %v", storedBefore, got)
	}
}
