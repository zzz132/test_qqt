package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/game/petplan"
)

// Owned by the connection actor (session.mu). One bounded, short-lived snapshot
// per connection; retries never query SQLite or mix revisions/account state.
type petCodexReadCache struct {
	uin                             uint32
	request, snapshot, catalog, day string
	expires, nextRead               time.Time
	pages                           []string
}

func petCodexCatalogVersion() string {
	return petCodexCatalogHash(petplan.AllCodex())
}

func petCodexCatalogHash(catalog []petplan.CodexPet) string {
	return strconv.FormatUint(petCodexCatalogValue(catalog), 10)
}

func petCodexCatalogValue(catalog []petplan.CodexPet) uint64 {
	var value uint64
	for _, pet := range catalog {
		value = (value*65599 + uint64(pet.CardItemID)) % 2147483647
	}
	return value
}

// The legacy 70-card client only knows collected/uncollected states. Include
// the collection rates in the new catalog key so it can negotiate states 2/3
// and a client with stale displayed rates cannot silently take that route.
func petCodexCollectionBonusVersion(catalog []petplan.CodexPet) string {
	value := petCodexCatalogValue(catalog)
	for _, pet := range catalog {
		if !petplan.IsPreviewCard(pet.CardItemID) {
			continue
		}
		for _, target := range petplan.CodexTargets {
			var rate uint32
			for _, bonus := range pet.Bonuses {
				if bonus.Target == target {
					rate = bonus.BasisPoints
					break
				}
			}
			value = (value*65599 + uint64(rate)) % 2147483647
		}
	}
	return strconv.FormatUint(value, 10)
}

func petCodexCatalogView(catalog []petplan.CodexPet, requested string) ([]petplan.CodexPet, bool) {
	current := petCodexCatalogHash(catalog)
	if requested == current && requested != "72250477" {
		return catalog, true
	}
	// The released C17 UI knows this exact order. Later appended cards can be
	// hidden, but replacing/reordering any known card must not match by prefix.
	legacyCards := [...]uint16{
		28047, 28049, 28042, 28026, 28050, 28051, 28041, 28052,
		28057, 28079, 28080, 28048, 28017, 28023, 28031, 28032,
		28033, 28034, 28053, 28054, 28055, 28056, 28029, 28058,
		28024, 28016, 28019, 28045, 28018, 28025, 28028, 28059,
		28060, 28061, 28062, 28063, 28064, 28027, 28040, 28044,
		28046, 28065, 28066, 28067, 28068, 28069, 28070, 28071,
		28072, 28073, 28074, 28014, 28043, 28008, 28013, 28010,
		28075, 28076, 28077, 28078, 28038, 28039, 28006, 28036,
	}
	if requested != "72250477" || len(catalog) < len(legacyCards) {
		return nil, false
	}
	for i, card := range legacyCards {
		if catalog[i].CardItemID != card {
			return nil, false
		}
	}
	legacy := catalog[:len(legacyCards)]
	if petCodexCatalogHash(legacy) == requested {
		return legacy, true
	}
	return nil, false
}

func validCodexToken(value string) bool {
	if len(value) == 0 || len(value) > 40 {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-') {
			return false
		}
	}
	return true
}

// args: petcodex 4 request catalog [snapshot missing-page-list].
// Each independently retryable record fits the retail private-notice limit.
func (server *Server) readPetCodexSnapshot(session *connectionSession, args []string, now time.Time) []string {
	request := "0"
	if len(args) > 2 && validCodexToken(args[2]) {
		request = args[2]
	}
	fail := func(code string) []string {
		server.log(logEvent{Level: "warn", Event: "pet_codex_snapshot", AccountID: fmt.Sprint(session.UIN), Result: request, RejectReason: code})
		return []string{"宠物图鉴4错误|" + request + "|" + code}
	}
	if (len(args) != 4 && len(args) != 6) || request == "0" || session.UIN == 0 {
		return fail("invalid")
	}
	catalog := args[3]
	plan := petplan.AllCodex()
	view, known := petCodexCatalogView(plan, catalog)
	legacyCollection := false
	if !known {
		combined := append(plan, petplan.CodexCollection()...)
		legacyCollection = catalog == petCodexCatalogHash(combined)
		if legacyCollection || catalog == petCodexCollectionBonusVersion(combined) {
			view, known = combined, true
		}
	}
	if !known {
		return fail("catalog")
	}
	cache := &session.petCodexRead
	if len(args) == 6 {
		if cache.uin != session.UIN || cache.request != request || cache.catalog != catalog || cache.snapshot != args[4] || !now.Before(cache.expires) {
			return fail("expired")
		}
		indices := strings.Split(args[5], ",")
		if len(indices) > len(cache.pages) {
			return fail("invalid")
		}
		seen := map[int]bool{}
		var pages []string
		for _, index := range indices {
			i, err := strconv.Atoi(index)
			if err != nil || i < 0 || i >= len(cache.pages) || seen[i] {
				return fail("invalid")
			}
			seen[i] = true
			pages = append(pages, cache.pages[i])
		}
		server.log(logEvent{Level: "info", Event: "pet_codex_retry", AccountID: fmt.Sprint(session.UIN), Result: fmt.Sprintf("request=%s snapshot=%s pages=%s", request, cache.snapshot, args[5])})
		return pages
	}
	// A lost initial burst can be retried with the same request, without a token.
	if cache.uin == session.UIN && cache.request == request && cache.catalog == catalog && now.Before(cache.expires) {
		server.log(logEvent{Level: "info", Event: "pet_codex_retry", AccountID: fmt.Sprint(session.UIN), Result: fmt.Sprintf("request=%s snapshot=%s pages=%d initial_replay=true", request, cache.snapshot, len(cache.pages))})
		return cache.pages
	}
	if now.Before(cache.nextRead) {
		return fail("busy")
	}
	cache.nextRead = now.Add(time.Second)
	if server.playerStore == nil {
		return fail("unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := time.Now()
	entries, daily, err := server.playerStore.ReadPetCodexSnapshotForCatalog(ctx, session.UIN, now, view)
	if err != nil {
		code := "query"
		if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			code = "busy"
		}
		server.log(logEvent{Level: "warn", Event: "pet_codex_query_failed", AccountID: fmt.Sprint(session.UIN), Result: fmt.Sprintf("request=%s elapsed_ms=%d", request, time.Since(started).Milliseconds()), RejectReason: err.Error()})
		return fail(code)
	}
	if len(view) < len(plan) {
		// Only the legacy response count follows its visible cards. Full-view
		// counts and all five rates retain the durable daily snapshot semantics.
		daily.ActivatedCount = 0
		for _, entry := range entries {
			if entry.Activated {
				daily.ActivatedCount++
			}
		}
	}
	if legacyCollection {
		for i := len(plan); i < len(entries); i++ {
			entries[i].Activated, entries[i].Pending = false, false
		}
	}
	var token [8]byte
	if _, err := rand.Read(token[:]); err != nil {
		return fail("unavailable")
	}
	snapshot := hex.EncodeToString(token[:])
	count := (len(entries) + petCodexPageSize - 1) / petCodexPageSize
	pages := make([]string, count)
	for page := range pages {
		legacy, err := formatPetCodexPage(entries, page, 3, daily)
		if err != nil {
			return fail("query")
		}
		parts := strings.SplitN(strings.TrimPrefix(legacy, "宠物图鉴|"), "|", 2)
		values := strings.SplitN(parts[0], ",", 3)
		pages[page] = fmt.Sprintf("宠物图鉴4|%s|%s|%s|%s|%d|%d|%s|%s", request, snapshot, catalog, daily.DayKey, page, count, values[2], parts[1])
	}
	*cache = petCodexReadCache{uin: session.UIN, request: request, snapshot: snapshot, catalog: catalog, day: daily.DayKey, expires: now.Add(30 * time.Second), nextRead: now.Add(time.Second), pages: pages}
	server.log(logEvent{Level: "info", Event: "pet_codex_snapshot", AccountID: fmt.Sprint(session.UIN), Result: fmt.Sprintf("request=%s snapshot=%s pages=%d elapsed_ms=%d", request, snapshot, count, time.Since(started).Milliseconds())})
	return pages
}
