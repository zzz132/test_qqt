package probe

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

const probeDamageToken = "0123456789abcdef0123456789abcdef"

func newDamageProbeFixture(t *testing.T) (*Server, []*connectionSession, *match.AdventureBattle, []*roundDispatchWrittenConn) {
	t.Helper()
	s, owner, peer := newRoomPeerUDPTestServer(t)
	s.serverLifecycle = newServerLifecycle()
	s.config.EnableGameplayCompatibilityMode = true
	store, e := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "damage.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	s.playerStore = store
	sessions := []*connectionSession{owner, peer}
	var participants []match.AdventureParticipant
	var written []*roundDispatchWrittenConn
	for _, p := range sessions {
		p.Profile.Identity = 0
		p.Profile.Inventory = nil
		p.Profile.GameInfo.ExtPoint = application.AdventureProgressionBonusLimit
		if e := store.Save(t.Context(), p.UIN, p.Profile); e != nil {
			t.Fatal(e)
		}
		participants = append(participants, match.AdventureParticipant{UIN: p.UIN, PlayerID: p.Profile.PlayerID, TeamID: 1, ExtPoint: p.Profile.GameInfo.ExtPoint})
		c := &roundDispatchWrittenConn{Conn: p.connection}
		s.liveMu.Lock()
		delete(s.liveSessions, p.connection)
		s.liveSessions[c] = p
		p.connection = c
		s.liveMu.Unlock()
		written = append(written, c)
		p.notePacket(testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, owner.RoomID, p.UIN, nil))
	}
	if _, e = s.worldState().SetReady(peer.UIN, true); e != nil {
		t.Fatal(e)
	}
	if _, e = s.worldState().StartMatchWithID(owner.UIN, 77); e != nil {
		t.Fatal(e)
	}
	if e = s.ensureRoomSettlementGate(77); e != nil {
		t.Fatal(e)
	}
	b, e := match.NewAdventureBattleWithStage(77, 1804, 1, 1, 1, participants)
	if e != nil {
		t.Fatal(e)
	}
	s.battles = map[uint32]*match.AdventureBattle{77: b}
	s.projectRoomMatch(owner.RoomID, 77, 1804)
	if e = b.ConfigureAdventureDamageStage(probeDamageToken, 77, 1804, []uint16{100}); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := s.Close(); e != nil {
			t.Error(e)
		}
	})
	return s, sessions, b, written
}

func damageFeature(t *testing.T, s *Server, p *connectionSession, command string) protocolMessageResult {
	t.Helper()
	template := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, p.RoomID, p.UIN, nil)
	result, ok := s.handlePlayerFeatureCommand(p, template, "/qqt pve-damage "+command, true)
	if !ok || !result.handled {
		t.Fatal("private feature command unhandled")
	}
	return result
}
func damageRecords(t *testing.T, data []byte) []string {
	t.Helper()
	var result []string
	for _, f := range frameLocalPackets(data) {
		in, e := game.InspectLocalPacket(f)
		if e != nil {
			t.Fatal(e)
		}
		if in.Command != game.SectionChatNotifyCommand || len(in.Payload) < 6 {
			continue
		}
		n := int(binary.BigEndian.Uint16(in.Payload[4:6]))
		if n > len(in.Payload)-6 {
			t.Fatal("bad private record length")
		}
		text := string(in.Payload[6 : 6+n])
		if strings.HasPrefix(text, adventureDamagePrefix) {
			result = append(result, text)
		}
	}
	return result
}
func probeDamageBomb(owner uint16, tick uint32) game.ExplodedBomb {
	return game.ExplodedBomb{PlayerID: owner, ClientTime: tick, BombID: 1, Row: 3, Column: 4, RowMin: 1, RowMax: 5, ColumnMin: 1, ColumnMax: 5}
}
func probeDamageHP(tick uint32, after uint16) []byte {
	b := make([]byte, 13)
	binary.BigEndian.PutUint16(b[0:2], 30300)
	binary.BigEndian.PutUint32(b[2:6], tick)
	binary.BigEndian.PutUint16(b[6:8], 160)
	binary.BigEndian.PutUint16(b[8:10], 120)
	binary.BigEndian.PutUint16(b[11:13], after)
	return b
}
func probeDamageOriginals(t *testing.T, s *Server, ps []*connectionSession, fastFirst bool) match.AdventureDamageHit {
	t.Helper()
	a, z := probeDamageBomb(1, 11), probeDamageBomb(2, 12)
	for i, b := range []game.ExplodedBomb{a, z} {
		body, e := (game.PlayerUseBombEvent{PlayerID: b.PlayerID, ClientTime: b.ClientTime, BombID: 99999, Row: 1, Column: 1, Power: 4}).MarshalNetworkBinary()
		if e != nil {
			t.Fatal(e)
		}
		out := sendAdventureTransitionEvent(t, s, ps[i], uint32(i+1), game.PlayerUseBomb, body)
		if len(out.response) == 0 {
			t.Fatal("real FA3 rejected", out.result)
		}
	}
	exploded, e := (game.BombExplodeEvent{PlayerID: 1, ClientTime: 50, Bombs: []game.ExplodedBomb{a, z}}).MarshalNetworkBinary()
	if e != nil {
		t.Fatal(e)
	}
	hp := probeDamageHP(55, 0)
	fast := encodeAdventurePickupFastTest(t, ps[0].UIN, ps[1].Profile.PlayerID, adventurePickupTestPackage(1, 77, game.BattleMessageData{DataID: game.NotifyBombExplode, Data: exploded}, game.BattleMessageData{DataID: game.PlayerBeHarmed, Data: hp}))
	applyFast := func() {
		if !s.handleRoomFastPacket(ps[0], "damage-fast", fast) {
			t.Fatal("fast mirror closed connection")
		}
	}
	applyReliable := func() {
		for _, v := range []struct {
			schema uint16
			body   []byte
		}{{game.NotifyBombExplode, exploded}, {game.PlayerBeHarmed, hp}} {
			out := sendAdventureTransitionEvent(t, s, ps[0], 3, v.schema, v.body)
			if len(out.response) == 0 || len(out.followUp) != 0 {
				t.Fatal("audit rejected or introduced second scene delivery", v.schema, out.result)
			}
		}
	}
	if fastFirst {
		applyFast()
		applyReliable()
	} else {
		applyReliable()
		applyFast()
	}
	return match.AdventureDamageHit{Sequence: 1, WireGameID: 77, MapID: 1804, Tick: 55, Victim: 30300, X: 160, Y: 120, Before: 100, After: 0, NativeRaw: 100, FullRaw: 100, Contributors: []match.AdventureDamageContribution{{ExplodedBomb: a, Raw: 30, Multiplicity: 1}, {ExplodedBomb: z, Raw: 70, Multiplicity: 1}}}
}
func probeDamageUpload(t *testing.T, s *Server, p *connectionSession, token string, hit match.AdventureDamageHit) []string {
	t.Helper()
	body, e := hit.MarshalBinary()
	if e != nil {
		t.Fatal(e)
	}
	var records []string
	total := (len(body) + 191) / 192
	for part := 0; part < total; part++ {
		end := min((part+1)*192, len(body))
		out := damageFeature(t, s, p, fmt.Sprintf("H|%s|%d|%d|%d|%s", token, hit.Sequence, part, total, hex.EncodeToString(body[part*192:end])))
		records = append(records, damageRecords(t, out.response)...)
	}
	return records
}

func TestAdventureDamageDispatcherFinalDisplayAndSQLite(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit selected map catalog required")
	}
	catalog, e := mapdata.LoadCatalog(root)
	if e != nil {
		t.Fatal(e)
	}
	for _, fastFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(fastFirst), func(t *testing.T) {
			s, ps, b, written := newDamageProbeFixture(t)
			s.mapCatalog = catalog
			records := damageRecords(t, damageFeature(t, s, ps[0], "ready 1").response)
			if len(records) != 1 || !strings.HasPrefix(records[0], adventureDamagePrefix+"A|"+probeDamageToken+"|77|1804|1|") {
				t.Fatal("not armed by authenticated private response", records)
			}
			hit := probeDamageOriginals(t, s, ps, fastFirst)
			for attempt := 0; attempt < 2; attempt++ {
				if got := probeDamageUpload(t, s, ps[0], probeDamageToken, hit); len(got) != 1 || got[0] != adventureDamagePrefix+"K|"+probeDamageToken+"|1" {
					t.Fatal("full verified report not ACKed", got)
				}
			}
			if _, e := b.RecordNPCDeath(1000); e != nil {
				t.Fatal(e)
			} // trusted synthetic objective courage, not a player-provided total
			body := make([]byte, 14)
			binary.BigEndian.PutUint16(body[0:2], 1)
			binary.BigEndian.PutUint32(body[2:6], 90000)
			binary.BigEndian.PutUint32(body[6:10], game.NoRemoteContinueFileIDWire)
			terminal := sendAdventureTransitionEvent(t, s, ps[0], 5, game.RequestGameNextMap, body)
			if terminal.afterResponse == nil || terminal.completeAdventureAfterSend || len(terminal.followUp) != 0 || !strings.Contains(terminal.result, "footer_pending") {
				t.Fatal("terminal did not defer before visible result", terminal.result)
			}
			value, ok := s.adventureDamageCompletions.Load(uint32(77))
			if !ok {
				t.Fatal("missing bounded continuation")
			}
			pending := value.(*adventureDamageCompletion)
			terminal.afterResponse()
			seal := damageRecords(t, damageFeature(t, s, ps[0], "Z|"+probeDamageToken+"|1|0|0").response)
			if len(seal) != 1 || seal[0] != adventureDamagePrefix+"S|"+probeDamageToken+"|1|1" {
				t.Fatal("complete independent audit not sealed known", seal)
			}
			deadline := time.Now().Add(3 * time.Second)
			for !pending.done.Load() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if !pending.done.Load() {
				t.Fatal("audit completion did not finish")
			}
			// Drain a no-op actor command so the atomic done marker cannot race its
			// subsequent actual commit in this assertion.
			if e := runRoomActor(s, ps[0].RoomID, "damage-test-drain", func() error { return nil }); e != nil {
				t.Fatal(e)
			}
			for _, p := range ps {
				if !s.writeTCP(p.connection, p.connectionID, p.localAddress, p.remoteAddress, nil, "damage-test-writer-barrier") {
					t.Fatal("final writer barrier failed")
				}
			}
			humans, low := b.PartyRewardSnapshot()
			// This journey consumed no prepared prop, so its final positive
			// credit carries the whole-party 130% multiplier once, exactly as
			// the outbound display and the durable row do.
			itemUse := adventureItemUseSnapshotFor(b)
			want := map[uint16]uint32{}
			for _, p := range ps {
				leader := p.Profile.PlayerID == 2
				percent := adventurereward.MentoringAndDamageBonusPercent(humans, low, &leader)
				account := s.applyAdventureAccountRewardMultipliers(p.Profile, 1500, pending.base.CodexAt)
				want[p.Profile.PlayerID] = itemUse.apply(adventurereward.AwardWithTime(addEquipmentRewardPercent(account, percent), 1, match.AdventureExperienceTimePercent(b.ElapsedMilliseconds())))
			}
			for i, p := range ps {
				stored, e := s.playerStore.Load(t.Context(), p.UIN)
				if e != nil {
					t.Fatal(e)
				}
				if got := stored.GameInfo.ExtPoint - application.AdventureProgressionBonusLimit; got != int64(want[p.Profile.PlayerID]) {
					t.Fatalf("actual SQLite growth=%d want%d", got, want[p.Profile.PlayerID])
				}
				stream, _ := written[i].snapshot()
				var final *game.GameOverData
				for _, frame := range frameLocalPackets(stream) {
					in, e := game.InspectLocalPacket(frame)
					if e != nil {
						t.Fatal(e)
					}
					if in.Command != game.GameEventNotifyCommand {
						continue
					}
					event, e := game.ParseNotifyGameEventPayload(in.Payload)
					if e == nil && event.Schema == game.NotifyGameOverEvent {
						d, e := game.ParseGameOverData(event.Body)
						if e != nil {
							t.Fatal(e)
						}
						final = &d
					}
				}
				if final == nil {
					t.Fatal("actual outbound stream lacks final display")
				}
				for _, r := range final.Results {
					if r.TotalFieldScore() != want[r.PlayerID] {
						t.Fatal("display differs from SQLite", r.TotalFieldScore(), want[r.PlayerID])
					}
				}
			}
			if state, _ := s.worldState().Room(ps[0].RoomID); state.Snapshot().Phase != roomstate.PhasePreparing {
				t.Fatal("completed room not retained")
			}
			if _, exists := s.adventureDamageCompletions.Load(uint32(77)); exists {
				t.Fatal("continuation leaked")
			}
		})
	}
}

func TestAdventureDamageNoFooterTimeoutAndStaleCallback(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprint(stale), func(t *testing.T) {
			s, ps, b, _ := newDamageProbeFixture(t)
			damageFeature(t, s, ps[0], "ready 1")
			probeDamageOriginals(t, s, ps, false)
			base := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{restoredAdventureResult(1, 100), restoredAdventureResult(2, 100)}}
			_, deferred := s.deferAdventureDamageCompletion(ps[0], b, base)
			if !deferred {
				t.Fatal("no terminal wait")
			}
			v, _ := s.adventureDamageCompletions.Load(uint32(77))
			p := v.(*adventureDamageCompletion)
			p.deadline = time.Now().Add(-time.Second)
			if stale {
				if _, e := s.worldState().CompleteMatch(ps[0].UIN, 77); e != nil {
					t.Fatal(e)
				}
				if _, e := s.worldState().SetReady(ps[1].UIN, true); e != nil {
					t.Fatal(e)
				}
				if _, e := s.worldState().StartMatchWithID(ps[0].UIN, 99); e != nil {
					t.Fatal(e)
				}
				s.projectRoomMatch(ps[0].RoomID, 99, 1804)
			}
			s.pollAdventureDamageCompletion(p)
			if !p.done.Load() {
				t.Fatal("timed out/stale continuation remained active")
			}
			if _, exists := s.adventureDamageCompletions.Load(uint32(77)); exists {
				t.Fatal("leaked pending continuation")
			}
			if _, known := b.HighestAdventureDamage(2, ps[1].UIN); known {
				t.Fatal("missing footer inferred known")
			}
			if stale {
				state, _ := s.worldState().Room(ps[0].RoomID)
				if state.Snapshot().ActiveGameID != 99 || state.Snapshot().Phase != roomstate.PhaseInMatch {
					t.Fatal("old completion ended new match")
				}
				for _, actor := range ps {
					stored, e := s.playerStore.Load(t.Context(), actor.UIN)
					if e != nil || stored.GameInfo.ExtPoint != application.AdventureProgressionBonusLimit {
						t.Fatal("stale completion granted reward", stored.GameInfo, e)
					}
				}
			}
		})
	}
}

func TestAdventureDamageFeatureAuthorityAndMalformedReport(t *testing.T) {
	s, ps, b, _ := newDamageProbeFixture(t)
	damageFeature(t, s, ps[0], "ready 1")
	hit := probeDamageOriginals(t, s, ps, false)
	damageFeature(t, s, ps[1], "ready 1")
	if got := probeDamageUpload(t, s, ps[1], probeDamageToken, hit); len(got) != 0 {
		t.Fatal("non-arbitrator claimed damage", got)
	}
	if got := probeDamageUpload(t, s, ps[0], strings.Repeat("a", 32), hit); len(got) != 0 {
		t.Fatal("wrong nonce claimed damage", got)
	}
	if got := probeDamageUpload(t, s, ps[0], probeDamageToken, hit); len(got) != 1 || !strings.Contains(got[0], "|K|") {
		t.Fatal("unauth input poisoned legitimate audit", got)
	}
	b.RequestAdventureDamageSeal(true)
	if _, r := b.SealAdventureDamage(probeDamageToken, 1, 0); r != 0 {
		t.Fatal(r)
	}
	if highest, known := b.HighestAdventureDamage(2, ps[1].UIN); !highest || !known {
		t.Fatal(highest, known)
	}
	bad := damageRecords(t, damageFeature(t, s, ps[0], "H|"+probeDamageToken+"|2|0|1|ff").response)
	if len(bad) != 2 || !strings.Contains(bad[0], "|X|") || bad[1] != adventureDamagePrefix+"S|"+probeDamageToken+"|1|0" {
		t.Fatal("bad current authenticated report not explicitly rejected", bad)
	}
	if _, known := b.HighestAdventureDamage(2, ps[1].UIN); known {
		t.Fatal("bad tail did not revoke eligibility")
	}
}

func TestAdventureDamageActualNativeBinaryAndFragmentInterop(t *testing.T) {
	dir := os.Getenv("QQT_TEST_DAMAGE_VECTORS")
	if dir == "" {
		t.Skip("explicit native-produced vectors required")
	}
	for _, v := range []struct {
		name, hash string
		count      int
	}{{"one-hit", "a17ba0525f8398f300c119ff7e9b435204222d6e1fbe3ae175f75d32f774b295", 1}, {"max-hit", "0ab416a61438ed2535bdb32f85d2a522f637c4e5b5d77d282694179fbaf237dd", 64}} {
		t.Run(v.name, func(t *testing.T) {
			body, e := os.ReadFile(filepath.Join(dir, v.name+".bin"))
			if e != nil {
				t.Fatal(e)
			}
			sum := sha256.Sum256(body)
			if hex.EncodeToString(sum[:]) != v.hash {
				t.Fatal("native vector drift")
			}
			h, e := match.DecodeAdventureDamageHit(body)
			if e != nil || len(h.Contributors) != v.count {
				t.Fatal(h, e)
			}
			encoded, e := h.MarshalBinary()
			if e != nil || !bytes.Equal(encoded, body) {
				t.Fatal("native -> Go -> native bytes changed", e)
			}
			parts, e := os.ReadFile(filepath.Join(dir, v.name+"-parts.txt"))
			if e != nil {
				t.Fatal(e)
			}
			var joined []byte
			count := 0
			for _, line := range strings.Split(strings.TrimSpace(string(parts)), "\n") {
				line = strings.TrimSpace(line)
				if len(line) > 499 || !strings.HasPrefix(line, "/qqt pve-damage H|") {
					t.Fatal("not bounded native request", line)
				}
				f := strings.Split(strings.TrimPrefix(line, "/qqt pve-damage "), "|")
				if len(f) != 6 {
					t.Fatal(f)
				}
				i, e := strconv.Atoi(f[3])
				if e != nil || i != count {
					t.Fatal("native fragment sequence", i, count)
				}
				raw, e := hex.DecodeString(f[5])
				if e != nil {
					t.Fatal(e)
				}
				joined = append(joined, raw...)
				count++
			}
			if !bytes.Equal(joined, body) || count != (len(body)+191)/192 {
				t.Fatal("real native fragment assembly differs", count, len(joined))
			}
			// Native produced this synthetic-HP vector. Freeze its independent
			// fixture input explicitly, rather than treating report.Before as an
			// initial-HP authority. Real DAT ordering is tested separately.
			initial := uint16(100)
			if v.name == "max-hit" {
				initial = 64
			}
			if h.WireGameID != 500001 || h.MapID != 1602 || h.Tick != 5000 || h.Victim != 30300 || h.X != 220 || h.Y != 180 || h.Before != initial {
				t.Fatal("native fixture identity drift", h)
			}
			lines := strings.Split(strings.TrimSpace(string(parts)), "\n")
			first := strings.Split(strings.TrimPrefix(strings.TrimSpace(lines[0]), "/qqt pve-damage "), "|")
			token := first[1]
			b, e := match.NewAdventureBattleWithStage(500001, 1602, 1, 1, 1, []match.AdventureParticipant{{UIN: 1001, PlayerID: 1, TeamID: 1}, {UIN: 1002, PlayerID: 2, TeamID: 1}, {UIN: 1003, PlayerID: 3, TeamID: 1}})
			if e != nil {
				t.Fatal(e)
			}
			if e = b.ConfigureAdventureDamageStage(token, 500001, 1602, []uint16{initial}); e != nil {
				t.Fatal(e)
			}
			b.MarkDamageStageArmed(token)
			var bombs []game.ExplodedBomb
			for _, c := range h.Contributors {
				bombs = append(bombs, c.ExplodedBomb)
				put, e := (game.PlayerUseBombEvent{PlayerID: c.PlayerID, ClientTime: c.ClientTime, BombID: 90000 + uint32(c.PlayerID), Row: c.Row, Column: c.Column, Power: 8}).MarshalNetworkBinary()
				if e != nil {
					t.Fatal(e)
				}
				b.ObserveAdventureDamageEvent(c.PlayerID, 1000+uint32(c.PlayerID), 500001, game.GameEvent{Schema: game.PlayerUseBomb, Body: put})
			}
			explosion, e := (game.BombExplodeEvent{PlayerID: 1, ClientTime: 4990, Bombs: bombs}).MarshalNetworkBinary()
			if e != nil {
				t.Fatal(e)
			}
			b.ObserveAdventureDamageEvent(1, 1001, 500001, game.GameEvent{Schema: game.NotifyBombExplode, Body: explosion})
			hp := make([]byte, 13)
			binary.BigEndian.PutUint16(hp[:2], 30300)
			binary.BigEndian.PutUint32(hp[2:6], 5000)
			binary.BigEndian.PutUint16(hp[6:8], 220)
			binary.BigEndian.PutUint16(hp[8:10], 180)
			binary.BigEndian.PutUint16(hp[11:13], h.After)
			b.ObserveAdventureDamageEvent(1, 1001, 500001, game.GameEvent{Schema: game.PlayerBeHarmed, Body: hp})
			for i, line := range lines {
				f := strings.Split(strings.TrimPrefix(strings.TrimSpace(line), "/qqt pve-damage "), "|")
				raw, _ := hex.DecodeString(f[5])
				ack, reason := b.SubmitAdventureDamageFragment(token, 1, i, len(lines), raw)
				if reason != 0 || ack != (i == len(lines)-1) {
					t.Fatal("actual native fragment was not independently reconciled", i, ack, reason)
				}
			}
			b.RequestAdventureDamageSeal(h.After == 0)
			if known, reason := b.SealAdventureDamage(token, 1, 0); !known || reason != 0 {
				t.Fatal("native -> server ledger not complete", known, reason)
			}
			leader := uint16(2)
			if v.name == "max-hit" {
				leader = 1
			}
			if high, known := b.HighestAdventureDamage(leader, 1000+uint32(leader)); !high || !known {
				t.Fatal("native effective damage leader mismatch", high, known)
			}
		})
	}
}

func TestAdventureDamageCapabilityBeforeRealStartArmsBeforeGameBegin(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit selected map catalog required")
	}
	s, ps, _, _ := newDamageProbeFixture(t)
	if _, e := s.worldState().CompleteMatch(ps[0].UIN, 77); e != nil {
		t.Fatal(e)
	}
	s.removeAdventureBattle(77)
	for _, p := range ps {
		p.CurrentGameID = 0
		p.CurrentStageGameID = 0
		p.CurrentMapID = 0
		p.adventureDamageReady.Store(false)
		got := damageFeature(t, s, p, "ready 1")
		if !p.adventureDamageReady.Load() || len(damageRecords(t, got.response)) != 0 {
			t.Fatal("preparing capability must register without arming a game")
		}
	}
	var e error
	s.config.ClientRoot = root
	s.mapCatalog, e = mapdata.LoadCatalog(root)
	if e != nil {
		t.Fatal(e)
	}
	s.adventureRules, e = mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if e != nil {
		t.Fatal(e)
	}
	room, _ := s.worldState().Room(ps[0].RoomID)
	settings := room.Snapshot().Settings
	settings.Map = roomstate.FixedMapSelection(1601)
	if _, e = room.UpdateMatchSettings(ps[0].Profile.PlayerID, settings); e != nil {
		t.Fatal(e)
	}
	if _, e = s.worldState().SetReady(ps[1].UIN, true); e != nil {
		t.Fatal(e)
	}
	body := binary.BigEndian.AppendUint32(nil, ps[0].UIN)
	body = binary.BigEndian.AppendUint32(body, 100)
	packet := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, ps[0].RoomID, ps[0].UIN, body)
	var logs bytes.Buffer
	s.logWriter = &logs
	start := s.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, ps[0], "damage-prearm", "local", "remote", packet)
	if start.result != "qqt_start_game_success" || len(start.followUp) == 0 {
		t.Fatal("real native start failed", start.result, logs.String())
	}
	armed := damageRecords(t, start.beforeResponse)
	var found bool
	for _, r := range armed {
		if strings.HasPrefix(r, adventureDamagePrefix+"A|") {
			found = true
		}
	}
	if !found {
		t.Fatal("first stage has no A before START/GAME_BEGIN", armed)
	}
	b, e := s.adventureBattle(ps[0].CurrentGameID)
	binding, ok := b.DamageBinding()
	if e != nil || !ok || binding.NPCCount != 4 || binding.MapID != 1601 || binding.WireGameID != ps[0].CurrentStageGameID {
		t.Fatal("real DAT snapshot not attached to new native start", binding, e)
	}
}

func TestAdventureDamageCompletionWaitKeepsRoomActorAvailable(t *testing.T) {
	s, ps, b, _ := newDamageProbeFixture(t)
	damageFeature(t, s, ps[0], "ready 1")
	base := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{restoredAdventureResult(1, 100), restoredAdventureResult(2, 100)}}
	after, deferred := s.deferAdventureDamageCompletion(ps[0], b, base)
	if !deferred {
		t.Fatal("no footer wait")
	}
	after()
	start := time.Now()
	if e := runRoomActor(s, ps[0].RoomID, "damage-independent-control", func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	if time.Since(start) > 250*time.Millisecond {
		t.Fatal("audit wait held room actor", time.Since(start))
	}
	if !b.AdventureDamagePending() {
		t.Fatal("fixture did not exercise actual pending footer")
	}
}

func TestAdventureDamageOriginalObserverRejectsRevokedTransport(t *testing.T) {
	s, ps, b, _ := newDamageProbeFixture(t)
	damageFeature(t, s, ps[0], "ready 1")
	obsolete := &connectionSession{UIN: ps[0].UIN, Profile: ps[0].Profile, RoomID: ps[0].RoomID, CurrentGameID: 77, CurrentStageGameID: 77, CurrentMapID: 1804}
	obsolete.setUIN(obsolete.UIN)
	// A second socket reusing account/player IDs is not the registered primary.
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	obsolete.connection = left
	bad := game.GameEvent{UIN: obsolete.UIN, Schema: game.PlayerBeHarmed, Body: probeDamageHP(1, 999)}
	s.observeAdventureDamageEvent(obsolete, 77, bad)
	ps[0].moderationKicked.Store(true)
	s.observeAdventureDamageEvent(ps[0], 77, bad)
	ps[0].moderationKicked.Store(false)
	h := probeDamageOriginals(t, s, ps, false)
	got := probeDamageUpload(t, s, ps[0], probeDamageToken, h)
	if len(got) != 1 || !strings.Contains(got[0], "|K|") {
		t.Fatal("revoked transport poisoned legitimate audit", got)
	}
	b.RequestAdventureDamageSeal(true)
	if known, reason := b.SealAdventureDamage(probeDamageToken, 1, 0); !known || reason != 0 {
		t.Fatal(known, reason)
	}
}

var _ net.Conn = (*roundDispatchWrittenConn)(nil)
