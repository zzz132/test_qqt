package probe

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"qqtang/internal/accountauth"
	"qqtang/internal/game/activitycontent"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/launchercompat"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"reflect"
	"strings"
	"testing"
	"time"
)

func publishTestPet(t *testing.T, skills []uint16) (*activitycontent.Store, activitycontent.Release) {
	t.Helper()
	c := activitycontent.Catalog{Schema: 1, Items: []activitycontent.Item{{ID: 33050, Category: "petcard", Name: "配置宠物", Description: "测试", Pet: &activitycontent.PetSpec{Skills: skills, SellPrice: 800, IdleMS: 125, WalkMS: 100}}}}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	b, _ := json.Marshal(c)
	w, _ := z.Create("catalog.json")
	w.Write(b)
	for _, p := range activitycontent.ResourcePaths(c.Items[0]) {
		var b bytes.Buffer
		b.WriteString("QQF\x1aDIMG")
		dirs := uint32(1)
		if strings.HasPrefix(p, "object/pet/") {
			dirs = 4
		}
		for _, v := range []uint32{65537, 24, dirs, dirs, 0, 0, 1, 1} {
			binary.Write(&b, binary.LittleEndian, v)
		}
		for i := uint32(0); i < dirs; i++ {
			for _, v := range []uint32{0, 0, 0, 8, 1, 1, 8} {
				binary.Write(&b, binary.LittleEndian, v)
			}
			b.Write([]byte{30, 80, 120, 255})
		}
		w, _ = z.Create(p)
		w.Write(b.Bytes())
	}
	z.Close()
	s, e := activitycontent.NewStore(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.Upload(buf.Bytes(), "test", nil)
	if e != nil {
		t.Fatal(e)
	}
	r, e = s.Publish(r.Manifest.Version)
	if e != nil {
		t.Fatal(e)
	}
	return s, r
}
func TestDownloadedPetEveryTalentFeedsAuthoritativeSettlement(t *testing.T) {
	for _, talent := range activitycontent.Talents() {
		t.Run(talent.Name, func(t *testing.T) {
			s, _ := publishTestPet(t, []uint16{uint16(talent.ID)})
			server := &Server{activityContent: s, itemEffectCatalog: itemeffect.NewCatalog(nil)}
			percent, chance := server.petRewardBonusesForType(33050, []uint16{33050}, talent.Target)
			if talent.Kind == "light" && (percent != int32(talent.Percent) || chance != 0) || talent.Kind == "shine" && (percent != 0 || chance != uint32(talent.Percent)) {
				t.Fatalf("talent ignored %d %d", percent, chance)
			}
			p := server.projectPetForClient(game.PetInfo{PetTypeID: 33050, Skills: []byte{51}})
			if !reflect.DeepEqual(p.Skills, []byte{talent.ID, 51}) {
				t.Fatal(p.Skills)
			}
			if server.petCardID(33050) != 33050 {
				t.Fatal("carried pet omitted")
			}
			session := newChatSession(1000001, 1, 1, 0, nil, nil)
			result := server.applyPetRewardEffectsForType(session, []uint16{33050}, 1, 33050, talent.Target, 100, 0)
			want := uint32(100) + uint32(percent)
			if result.DoubleApplied {
				want += 100
			}
			if result.FinalValue != want {
				t.Fatalf("settlement=%+v want=%d", result, want)
			}
		})
	}
}
func TestDownloadedPetAdoptionPersistenceProjectionAndSale(t *testing.T) {
	content, _ := publishTestPet(t, []uint16{1, 3, 8})
	store, e := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pets.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	store.SetContentPetPrice(content.SalePrice)
	root := filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
	if _, e := os.Stat(root); e != nil {
		t.Skip("native client fixture missing")
	}
	resources, e := loadServerStaticResources(Config{ClientRoot: root, Listeners: []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}}})
	if e != nil {
		t.Fatal(e)
	}
	server := &Server{playerStore: store, activityContent: content, logWriter: io.Discard, itemEffectCatalog: resources.itemEffectCatalog, petCardsByItem: resources.petCardsByItem, petSkillBooksByItem: resources.petSkillBooksByItem, petFoodsByItem: resources.petFoodsByItem, petExperienceTable: resources.petExperienceTable}
	session := newChatSession(1000001, 1, 1, 0, nil, nil)
	session.Profile.GameInfo.Money = 0
	session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(33050, 3)}
	if e = store.Save(t.Context(), session.UIN, session.Profile); e != nil {
		t.Fatal(e)
	}
	payload := make([]byte, game.HandlePetRequestSize)
	binary.BigEndian.PutUint32(payload, session.UIN)
	binary.BigEndian.PutUint32(payload[8:12], uint32(game.PetEventAdopt))
	copy(payload[16:], "33050")
	packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 2, 0xffff, 1, session.UIN, payload)
	result := server.handlePetOperationMessage(session, "dynamic-test", packet)
	response, e := game.InspectLocalPacket(result.response)
	if e != nil || len(response.Payload) < 8 || binary.BigEndian.Uint16(response.Payload[:2]) != uint16(game.HandlePetResultSuccess) {
		t.Fatalf("adopt %v %+v", e, result)
	}
	pets, e := store.ListPets(t.Context(), session.UIN)
	if e != nil || len(pets) != 1 || pets[0].PetTypeID != 33050 || len(pets[0].Skills) != 0 {
		t.Fatalf("persisted %+v %v", pets, e)
	}
	for _, level := range []uint16{1, 4, 7, 10} {
		p := pets[0]
		p.PetLevel = level
		if !reflect.DeepEqual(server.projectPetForClient(p).Skills, []byte{1, 3, 8}) {
			t.Fatal("stage talent mismatch")
		}
	}
	quote, e := store.QuotePetCardSaleCount(t.Context(), session.UIN, 33050, 2, time.Now())
	if e != nil || quote.Price != 800 {
		t.Fatal(quote, e)
	}
	sale, e := store.SellPetCardCount(t.Context(), session.UIN, 33050, 2, quote.Token, time.Now())
	if e != nil || sale.Item.NumOfItem != 0 {
		t.Fatal(sale, e)
	}
	remaining, _ := store.ListPets(t.Context(), session.UIN)
	if len(remaining) != 1 {
		t.Fatal("card sale removed adopted pet")
	}
}
func TestDownloadedTalentNamesMatchClientNativeSkills(t *testing.T) {
	c, e := petcatalog.Load(filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tlt := range activitycontent.Talents() {
		found := false
		for _, skill := range c.Skills {
			if skill.SkillID == tlt.ID {
				found = true
				if skill.Name != tlt.Name {
					t.Fatal(fmt.Sprintf("native talent %d text mismatch", tlt.ID))
				}
			}
		}
		if !found {
			t.Fatal("native skill missing")
		}
	}
}

func TestDownloadedPetRejectsStaleLoginAndProof(t *testing.T) {
	content, _ := publishTestPet(t, []uint16{1})
	store, e := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "auth.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	captures, e := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	defer captures.Close()
	s := &Server{playerStore: store, activityContent: content, capture: captures, logWriter: io.Discard, authenticationState: newAuthenticationState()}
	for _, typ := range []byte{accountauth.MessageHello, accountauth.MessageProof} {
		serverSide, clientSide := net.Pipe()
		defer serverSide.Close()
		defer clientSide.Close()
		clientSide.SetReadDeadline(time.Now().Add(2 * time.Second))
		msg := accountauth.Message{Type: typ, UIN: 1000001, LauncherVersion: launchercompat.CurrentVersion}
		if typ == accountauth.MessageProof {
			msg.Proof = make([]byte, 32)
		}
		session := &connectionSession{authUIN: 1000001, authNonce: make([]byte, accountauth.NonceSize), authContentVersion: strings.Repeat("a", 64)}
		callAuthHandler(t, s, serverSide, session, mustAuthFrame(t, msg))
		result := readAuthTestMessage(t, clientSide)
		if result.Accepted || !strings.Contains(result.Reason, "资源已更新") {
			t.Fatal(result)
		}
	}
}
