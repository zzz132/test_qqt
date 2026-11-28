package gm

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGMEffectiveTimedExpiryIndependentOfPermanentIdentity(t *testing.T) {
	store, e := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	catalog, _ := equipment.NewCatalog(nil)
	s, e := New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if e != nil {
		t.Fatal(e)
	}
	rows := []map[string]any{}
	now := time.Now().Truncate(time.Second)
	for i, identity := range []uint32{0, 8192, 0, 8192, 65536 | 8192, 0, 0} {
		uin := uint32(4300001 + i)
		p := game.DefaultPlayerProfile()
		p.Identity = identity
		if e = store.Save(t.Context(), uin, p); e != nil {
			t.Fatal(e)
		}
		wantExpiry := int64(0)
		if i >= 2 {
			at := now
			if i == 5 {
				at = now.Add(-8 * 24 * time.Hour)
			}
			if i == 6 {
				at = now.Add(-7 * 24 * time.Hour)
			}
			if _, e = store.ClaimWelcomeGift(t.Context(), uin, persistence.WelcomeGiftCampaign{ID: "display", PurpleDiamondDuration: 7 * 24 * time.Hour}, at); e != nil {
				t.Fatal(e)
			}
			if i < 5 {
				wantExpiry = at.Add(7 * 24 * time.Hour).Unix()
			}
		}
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/gm/api/accounts/"+strconv.FormatUint(uint64(uin), 10), nil))
		var d accountDetail
		if e = json.Unmarshal(response.Body.Bytes(), &d); e != nil || response.Code != 200 || d.Profile.Identity != identity || d.PurpleDiamondExpiresUnix != wantExpiry {
			t.Fatalf("case%d code%d: %+v %v", i, response.Code, d, e)
		}
		rows = append(rows, map[string]any{"accountDetail": d, "wantDate": wantExpiry > 0})
	}
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("API cases passed; Node needed for actual frontend formatter execution")
	}
	js, e := webFiles.ReadFile("web/app.js")
	if e != nil {
		t.Fatal(e)
	}
	a := strings.Index(string(js), "    const purpleExpires = accountDetail.purple_diamond_expires_unix;")
	if a < 0 {
		t.Fatal("formatter absent")
	}
	b := strings.Index(string(js)[a:], "    document.getElementById(\"modalTitle\")")
	if a < 0 || b < 0 {
		t.Fatal("formatter absent")
	}
	payload, _ := json.Marshal(map[string]any{"body": string(js)[a : a+b], "rows": rows})
	cmd := exec.Command(node, "-e", `const fs=require('fs'),assert=require('assert');const p=JSON.parse(fs.readFileSync(0,'utf8'));const f=new Function('accountDetail','const profile=accountDetail.profile;const PURPLE_DIAMOND_IDENTITY=8192;'+p.body+'return {status:purpleStatus,date:purpleExpiry};');for(const x of p.rows){const y=f(x.accountDetail);assert.equal(y.date!=='—',x.wantDate);if(x.accountDetail.profile.identity&8192)assert.equal(y.status,'永久紫钻');}console.log('PASS actual GM formatter: permanent and timed expiry independent,7cases');`)
	cmd.Stdin = bytes.NewReader(payload)
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("formatter:%s %v", out, e)
	}
	t.Log(string(out))
}
