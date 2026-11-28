package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// TestStaffRankOrdersNetAdminAbovePatrol locks the moderation ladder: a lower
// rank may never exercise authority over a higher one, while peers and ordinary
// targets are fair game.
func TestStaffRankOrdersNetAdminAbovePatrol(t *testing.T) {
	cases := []struct {
		operator, target game.PlayerIdentity
		want             bool
	}{
		{game.IdentityPatrol, game.IdentityNetAdmin, false}, // 巡查 不能动 网管
		{game.IdentityNetAdmin, game.IdentityPatrol, true},  // 网管 能动 巡查
		{game.IdentityPatrol, game.IdentityPatrol, true},    // 同级可
		{game.IdentityPatrol, 0, true},                      // 巡查 能动 普通
		{game.IdentityReferee, game.IdentityPatrol, false},  // 裁判 不能动 巡查
		{0, game.IdentityPatrol, false},                     // 普通 不能动 staff
	}
	for _, c := range cases {
		if got := staffMayActOn(uint32(c.operator), uint32(c.target)); got != c.want {
			t.Fatalf("staffMayActOn(%#x, %#x) = %t, want %t", c.operator, c.target, got, c.want)
		}
	}
}

// TestStaffMuteRejectsPatrolActingOnNetAdmin exercises the whole front-end path:
// a 巡查 typing "/禁言 <网管 UIN>" gets a "无权" notice and the net-admin target is
// left unmuted — the rank gate must deny the action before any broadcast.
func TestStaffMuteRejectsPatrolActingOnNetAdmin(t *testing.T) {
	const operatorUIN uint32 = 1_000_001
	const targetUIN uint32 = 1_000_002
	content := "/禁言 1000002 2 刷屏"
	encoded := gbkChatBytes(t, content)
	payload := make([]byte, game.SectionChatHeaderSize+len(encoded))
	binary.BigEndian.PutUint32(payload[0:4], operatorUIN)
	binary.BigEndian.PutUint32(payload[4:8], 123)
	binary.BigEndian.PutUint16(payload[8:10], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint32(payload[10:14], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(payload[14:16], uint16(len(encoded)))
	copy(payload[16:], encoded)
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, operatorUIN, payload)

	serverSide, clientSide := net.Pipe()
	defer clientSide.Close()
	operator := newChatSession(operatorUIN, 1, 1, 0, serverSide, request)
	operator.Profile.Nickname = "巡查甲"
	operator.Profile.Identity = uint32(game.IdentityPatrol)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverSide: operator})
	store := openStaffMuteStore(t)
	server.playerStore = store
	if _, err := store.LoadOrCreate(t.Context(), targetUIN, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := players.UpdateProfile(t.Context(), targetUIN, func(profile *game.PlayerProfile) error {
		profile.Identity = uint32(game.IdentityNetAdmin)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	readings := make(chan []byte, 1)
	go func() {
		raw, _ := io.ReadAll(clientSide)
		readings <- raw
	}()

	result := server.handleChatMessage(operator, "staff-mute-rank", request)
	if !result.handled {
		t.Fatal("patrol mute command not handled")
	}
	result.postResponse()
	server.closeTCPAfterFlush(serverSide)

	var raw []byte
	select {
	case raw = <-readings:
	case <-time.After(2 * time.Second):
		t.Fatal("patrol mute command blocked on pipe writes")
	}

	// The operator must receive the "无权" notice and no broadcast banner.
	wantNotice := gbkChatBytes(t, "无权对同级或更高级别的管理员[1000002]执行禁言。")
	sawNotice := false
	for _, pkt := range frameLocalPackets(raw) {
		inspection, err := game.InspectLocalPacket(pkt)
		if err != nil || inspection.Command != game.SectionChatNotifyCommand {
			continue
		}
		if bytes.Contains(inspection.Payload[6:], wantNotice) {
			sawNotice = true
		}
	}
	if !sawNotice {
		t.Fatalf("patrol muting a net-admin was not rejected with a 无权 notice; frames = %x", raw)
	}

	// The net-admin target must remain unmuted.
	stored, err := store.Load(t.Context(), targetUIN)
	if err != nil {
		t.Fatal(err)
	}
	if stored.MuteActive(time.Now()) {
		t.Fatalf("net-admin target was wrongly muted by a patrol: %+v", stored)
	}
}
