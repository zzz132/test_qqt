package probe

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func codexSnapshotServer(t *testing.T) (*Server, *connectionSession) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	session := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
		t.Fatal(err)
	}
	return &Server{playerStore: store, logWriter: io.Discard}, session
}

func TestPetCodexSnapshotReplaysWithoutDatabaseAndBoundsRequests(t *testing.T) {
	server, session := codexSnapshotServer(t)
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	request := []string{"petcodex", "4", "100-1", petCodexCatalogVersion()}
	pages := server.readPetCodexSnapshot(session, request, now)
	if len(pages) != 6 {
		t.Fatalf("pages: %v", pages)
	}
	cache := session.petCodexRead
	for i, page := range pages {
		parts := strings.Split(page, "|")
		if len(parts) != 9 || parts[1] != request[2] || parts[2] != cache.snapshot || parts[4] != "2026-10-28" || parts[5] != fmt.Sprint(i) || parts[6] != "6" {
			t.Fatalf("page: %s", page)
		}
		wire, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("QQT_PET_CODEX|1000001|" + page))
		if err != nil || len(wire) > 500 {
			t.Fatalf("native notice size %d: %v", len(wire), err)
		}
	}
	// Cached resends remain byte-for-byte stable after a GM ownership change.
	if _, err := server.playerStore.GrantPet(t.Context(), session.UIN, 25909, "new acquisition"); err != nil {
		t.Fatal(err)
	}
	if got := server.readPetCodexSnapshot(session, request, now.Add(time.Second)); !reflect.DeepEqual(got, pages) {
		t.Fatal("duplicate initial request reread mutable state")
	}
	if err := server.playerStore.Close(); err != nil {
		t.Fatal(err)
	}
	retry := append(append([]string{}, request...), cache.snapshot, "5,1")
	if got := server.readPetCodexSnapshot(session, retry, now.Add(2*time.Second)); !reflect.DeepEqual(got, []string{pages[5], pages[1]}) {
		t.Fatalf("missing pages: %v", got)
	}
	retry[5] = "1,1"
	if got := server.readPetCodexSnapshot(session, retry, now); !strings.HasSuffix(got[0], "|invalid") {
		t.Fatal(got)
	}
	retry[5] = "6"
	if got := server.readPetCodexSnapshot(session, retry, now); !strings.HasSuffix(got[0], "|invalid") {
		t.Fatal(got)
	}
	retry[5] = "1"
	if got := server.readPetCodexSnapshot(session, retry, now.Add(31*time.Second)); !strings.HasSuffix(got[0], "|expired") {
		t.Fatal(got)
	}
	session.UIN++
	if got := server.readPetCodexSnapshot(session, retry, now); !strings.HasSuffix(got[0], "|expired") {
		t.Fatal("account crossed cache", got)
	}
}

func TestPetCodexSnapshotNewRequestRefreshAndFailureCodes(t *testing.T) {
	server, session := codexSnapshotServer(t)
	now := time.Now()
	request := []string{"petcodex", "4", "200-1", petCodexCatalogVersion()}
	pages := server.readPetCodexSnapshot(session, request, now)
	if _, err := server.playerStore.GrantPet(t.Context(), session.UIN, 25909, "new"); err != nil {
		t.Fatal(err)
	}
	request[2] = "200-2"
	if got := server.readPetCodexSnapshot(session, request, now); !strings.HasSuffix(got[0], "|busy") {
		t.Fatal(got)
	}
	refreshed := server.readPetCodexSnapshot(session, request, now.Add(2*time.Second))
	if len(refreshed) != 6 || !strings.Contains(refreshed[0], "28047,1") || strings.Split(refreshed[0], "|")[2] == strings.Split(pages[0], "|")[2] {
		t.Fatal("fresh request did not reread", refreshed)
	}
	request[3] = "bad"
	if got := server.readPetCodexSnapshot(session, request, now); !strings.HasSuffix(got[0], "|catalog") {
		t.Fatal(got)
	}
	request[3] = petCodexCatalogVersion()
	request[2] = "200-3"
	server.playerStore.Close()
	if got := server.readPetCodexSnapshot(session, request, now.Add(4*time.Second)); !strings.HasSuffix(got[0], "|query") {
		t.Fatal(got)
	}
}

func TestPetCodexSnapshotCollectionUsesDurableAdoptionHistory(t *testing.T) {
	server, actor := codexSnapshotServer(t)
	ctx := t.Context()
	previouslyOwned, err := server.playerStore.GrantPet(ctx, actor.UIN, 25916, "历史收藏")
	if err != nil {
		t.Fatal(err)
	}
	if released, err := server.playerStore.ReleasePet(ctx, actor.UIN, previouslyOwned.PetID); err != nil || !released.Removed || released.CodexActivated {
		t.Fatalf("release collectible: %+v, %v", released, err)
	}
	actor.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(petplan.StarfleeceCardItemID, 1)}
	if err := server.playerStore.Save(ctx, actor.UIN, actor.Profile); err != nil {
		t.Fatal(err)
	}
	collection := petplan.CodexCollection()
	view := append(petplan.AllCodex(), collection...)
	catalog := petCodexCollectionBonusVersion(view)
	cards := currentPetCodexCards()
	cards = append(cards, 28081, 28082, 28083, 28084, 28086)
	beijing := time.FixedZone("Beijing", 8*60*60)
	now := time.Now().In(beijing)
	states := map[uint16]int{28081: 3}
	daily := persistence.PetCodexDailySnapshot{DayKey: now.Format("2006-01-02")}
	request := []string{"petcodex", "4", "before-adoption", catalog}
	assertPetCodexCatalogPages(t, server.readPetCodexSnapshot(actor, request, now), request[2], catalog, cards, states, daily)
	if _, _, err := server.playerStore.AdoptPetFromInventory(ctx, actor.UIN, petplan.StarfleeceCardItemID, petplan.StarfleecePetTypeID, "缀夜星"); err != nil {
		t.Fatal(err)
	}
	states[28086] = 3
	request[2] = "after-adoption"
	assertPetCodexCatalogPages(t, server.readPetCodexSnapshot(actor, request, now.Add(2*time.Second)), request[2], catalog, cards, states, daily)
	next := now.AddDate(0, 0, 1)
	daily.DayKey = next.Format("2006-01-02")
	states[28081], states[28086] = 2, 2
	request[2] = "effective-day"
	assertPetCodexCatalogPages(t, server.readPetCodexSnapshot(actor, request, next), request[2], catalog, cards, states, daily)
	request[2], request[3] = "legacy-collection", petCodexCatalogHash(view)
	states[28081], states[28086] = 1, 1
	assertPetCodexCatalogPages(t, server.readPetCodexSnapshot(actor, request, next.Add(2*time.Second)), request[2], request[3], cards, states, daily)
	request[2], request[3] = "regular-only", petCodexCatalogVersion()
	assertPetCodexCatalogPages(t, server.readPetCodexSnapshot(actor, request, next.Add(4*time.Second)), request[2], request[3], currentPetCodexCards(), nil, daily)
}

func TestPetCodexSnapshotPrivateNetworkRoute(t *testing.T) {
	for _, room := range []bool{false, true} {
		for _, raw := range []bool{false, true} {
			t.Run(fmt.Sprintf("room=%v/raw=%v", room, raw), func(t *testing.T) {
				server, actor := codexSnapshotServer(t)
				view := append(petplan.AllCodex(), petplan.CodexCollection()...)
				command := "/qqt petcodex 4 300-1 " + petCodexCollectionBonusVersion(view)
				if raw {
					command += " raw"
				}
				packet := codexRouteRequest(t, actor.UIN, room, 0xffff, command)
				a, ac := net.Pipe()
				defer a.Close()
				defer ac.Close()
				p, pc := net.Pipe()
				defer p.Close()
				defer pc.Close()
				roomID := uint16(0)
				if room {
					roomID = 21
				}
				actor = newChatSession(actor.UIN, 1, 1, roomID, a, packet)
				peer := newChatSession(1000002, 2, 1, roomID, p, codexRouteRequest(t, 1000002, room, 0xffff, "hello"))
				transport := newChatTestServer(t, map[net.Conn]*connectionSession{a: actor, p: peer})
				transport.playerStore = server.playerStore
				actor.mu.Lock()
				outcome := transport.dispatchTCPMessage(ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}}, actor, "snapshot", "", "", packet)
				actor.mu.Unlock()
				if outcome.postResponse == nil || !outcome.keepConnection || len(outcome.response) == 0 {
					t.Fatalf("route: %+v", outcome)
				}
				done := make(chan struct{})
				go func() { outcome.postResponse(); close(done) }()
				var exported []map[string]any
				for page := 0; page < 6; page++ {
					ac.SetReadDeadline(time.Now().Add(3 * time.Second))
					read := <-readChatPacket(ac)
					if read.err != nil {
						t.Fatal(read.err)
					}
					decoded, err := game.InspectLocalPacket(read.packet)
					if err != nil {
						t.Fatal(err)
					}
					end := 6 + int(binary.BigEndian.Uint16(decoded.Payload[4:6]))
					message, err := simplifiedchinese.GBK.NewDecoder().Bytes(decoded.Payload[6:end])
					if err != nil {
						t.Fatal(err)
					}
					text := string(message)
					if raw {
						if decoded.Command != game.SectionChatNotifyCommand || binary.BigEndian.Uint32(decoded.Payload[end:]) != 0 || !strings.HasPrefix(text, "QQT_PET_CODEX|1000001|宠物图鉴4|300-1|") {
							t.Fatal("untrusted raw record", text)
						}
						exported = append(exported, map[string]any{"page": page, "uin": actor.UIN, "message": strings.TrimPrefix(text, "QQT_PET_CODEX|1000001|"), "raw_payload_hex": hex.EncodeToString(decoded.Payload)})
					} else if decoded.Command != game.AcrossSectionChatNotifyCommand || !strings.HasPrefix(text, "宠物图鉴4|300-1|") {
						t.Fatal("across route", text)
					}
				}
				<-done
				pc.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
				if read := <-readChatPacket(pc); read.err == nil {
					t.Fatal("private snapshot leaked to peer")
				}
				if !room && raw && os.Getenv("QQT_PET_CODEX_SNAPSHOT_FIXTURE") != "" {
					data, _ := json.Marshal(exported)
					if err := os.WriteFile(os.Getenv("QQT_PET_CODEX_SNAPSHOT_FIXTURE"), data, 0600); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}
