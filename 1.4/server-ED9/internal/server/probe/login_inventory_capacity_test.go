package probe

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/protocol/game"
)

// Exercise password proof, SQLite hydration and the real framed TCP reply at
// the retail array boundary. A codec-only check would miss login-side grants.
func TestLoginInventoryCapacityAuthenticatedTCP(t *testing.T) {
	for _, count := range []int{499, 500, 501, 799, 800, 999, 1000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			server, address, _ := districtTestServer(t)
			profile, err := server.playerStore.Load(t.Context(), districtTestUIN)
			if err != nil {
				t.Fatal(err)
			}
			profile.Inventory = make([]game.ItemInfo, count)
			for i := range profile.Inventory {
				profile.Inventory[i] = game.NewPermanentItemInfo(uint16(1000+i), uint32(i+1))
			}
			if err := server.playerStore.Save(t.Context(), districtTestUIN, profile); err != nil {
				t.Fatal(err)
			}
			if !districtTestProof(t, address, "", districtTestUIN, districtTestPassword) {
				t.Fatal("password proof rejected")
			}
			connection := districtTestDial(t, address, "")
			if _, err := connection.Write(welcomeLoginRequestPacket(t, districtTestUIN)); err != nil {
				t.Fatal(err)
			}
			packet, err := districtTestReadFrame(connection)
			if err != nil {
				t.Fatal(err)
			}
			response := welcomeLoginResponse(t, packet)
			if response.ResultID != 0 || len(response.Items) != min(count, game.MaxItemInfoCount) {
				t.Fatalf("login result=%d inventory=%d, stored kinds=%d", response.ResultID, len(response.Items), count)
			}
			expected := profile.ClientInventoryPage(0).Items
			for i, item := range response.Items {
				if item != expected[i] {
					t.Fatalf("login inventory[%d]=%+v, want %+v", i, item, expected[i])
				}
			}
			if count >= 800 {
				_ = connection.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
				for {
					frame, readErr := districtTestReadFrame(connection)
					if readErr != nil {
						break
					}
					notice, parseErr := game.InspectLocalPacket(frame)
					if parseErr != nil {
						t.Fatal(parseErr)
					}
					if len(notice.Payload) < 6 {
						continue
					}
					size := int(binary.BigEndian.Uint16(notice.Payload[4:6]))
					if size > len(notice.Payload)-6 {
						continue
					}
					content, _ := simplifiedchinese.GBK.NewDecoder().Bytes(notice.Payload[6 : 6+size])
					if strings.Contains(string(content), "背包已有") {
						t.Fatal("login sent a removed capacity warning")
					}
				}
			}
			stored, err := server.playerStore.Load(t.Context(), districtTestUIN)
			if err != nil || !reflect.DeepEqual(stored.Inventory, profile.Inventory) {
				t.Fatalf("login mutated durable inventory: count=%d err=%v", len(stored.Inventory), err)
			}
		})
	}
}
