package match

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"qqtang/internal/protocol/game"
)

func threatTestBattle(t *testing.T, hp uint16) *AdventureBattle {
	t.Helper()
	b, err := NewAdventureBattleWithStage(77, 1602, 1, 1, 1, []AdventureParticipant{
		{UIN: 1001, PlayerID: 1, TeamID: 1}, {UIN: 1002, PlayerID: 2, TeamID: 1}, {UIN: 1003, PlayerID: 3, TeamID: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = b.ConfigureAdventureThreatStage(damageTestToken, 77, 1602, []uint16{hp}); err != nil {
		t.Fatal(err)
	}
	b.MarkDamageStageArmed(damageTestToken)
	return b
}

func TestAdventureThreatCreditsTargetAtEachHitAndDeduplicates(t *testing.T) {
	b := threatTestBattle(t, 100)
	before := uint16(100)
	for i, hit := range []struct{ target, loss uint16 }{{2, 30}, {3, 60}, {1, 10}} {
		bomb := damageTestBomb(1, uint32(11+i)) // one attacker, three threat targets
		after := before - hit.loss
		damageTestOriginals(t, b, 77, []game.ExplodedBomb{bomb}, uint32(55+i), after)
		h := damageTestHit(before, after, AdventureDamageContribution{bomb, uint32(hit.loss), 1})
		h.Version, h.ThreatPlayer = 2, hit.target
		h.Sequence, h.Tick = uint32(i+1), uint32(55+i)
		for retry := 0; retry < 2; retry++ {
			if ack, reason := damageTestSubmit(t, b, h); !ack || reason != 0 {
				t.Fatalf("hit %d retry %d: ack %t reason %d", i, retry, ack, reason)
			}
		}
		before = after
	}
	if _, _, known := b.AdventureContribution(1, 1001); known {
		t.Fatal("unsealed evidence must not change experience")
	}
	b.RequestAdventureDamageSeal(true)
	if known, reason := b.SealAdventureDamage(damageTestToken, 3, 0); !known || reason != 0 {
		t.Fatal(known, reason)
	}
	for owner, want := range map[uint16]uint64{1: 10, 2: 30, 3: 60} {
		damage, total, known := b.AdventureContribution(owner, 1000+uint32(owner))
		if !known || damage != want || total != 100 {
			t.Fatalf("owner%d: %d/%d known%t want%d/100", owner, damage, total, known, want)
		}
	}
	if _, _, known := b.AdventureContribution(2, 1001); known {
		t.Fatal("another account cannot borrow a scene player ID")
	}
}

func TestAdventureThreatOverkillAndMeasuredZero(t *testing.T) {
	b := threatTestBattle(t, 7)
	bomb := damageTestBomb(1, 11)
	damageTestOriginals(t, b, 77, []game.ExplodedBomb{bomb}, 55, 0)
	h := damageTestHit(7, 0, AdventureDamageContribution{bomb, 100, 1})
	h.Version, h.ThreatPlayer = 2, 2
	if ack, reason := damageTestSubmit(t, b, h); !ack || reason != 0 {
		t.Fatal(ack, reason)
	}
	b.RequestAdventureDamageSeal(true)
	if known, reason := b.SealAdventureDamage(damageTestToken, 1, 0); !known || reason != 0 {
		t.Fatal(known, reason)
	}
	for owner, want := range map[uint16]uint64{1: 0, 2: 7, 3: 0} {
		damage, total, known := b.AdventureContribution(owner, 1000+uint32(owner))
		if !known || damage != want || total != 7 {
			t.Fatalf("owner%d: %d/%d known%t", owner, damage, total, known)
		}
	}
}

func TestAdventureThreatRejectsWrongTargetVersionAndUnprovedDamage(t *testing.T) {
	for _, tc := range []struct {
		name      string
		version   byte
		target    uint16
		originals bool
	}{
		{"outsider", 2, 99, true}, {"legacy downgrade", 1, 0, true},
		{"missing native events", 2, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := threatTestBattle(t, 100)
			bomb := damageTestBomb(1, 11)
			if tc.originals {
				damageTestOriginals(t, b, 77, []game.ExplodedBomb{bomb}, 55, 0)
			}
			h := damageTestHit(100, 0, AdventureDamageContribution{bomb, 100, 1})
			h.Version, h.ThreatPlayer = tc.version, tc.target
			ack, _ := damageTestSubmit(t, b, h)
			if ack {
				t.Fatal("invalid evidence ACKed")
			}
			b.RequestAdventureDamageSeal(true)
			b.SealAdventureDamage(damageTestToken, 1, 0)
			if _, _, known := b.AdventureContribution(1, 1001); known {
				t.Fatal("invalid/missing evidence became measured zero")
			}
		})
	}
}

func TestAdventureThreatLegacyLedgerAndEmptyLedgerRemainUnknown(t *testing.T) {
	for _, b := range []*AdventureBattle{damageTestBattle(t, 100), threatTestBattle(t, 100)} {
		b.RequestAdventureDamageSeal(false)
		b.SealAdventureDamage(damageTestToken, 0, 0)
		if _, _, known := b.AdventureContribution(1, 1001); known {
			t.Fatal("empty/legacy ledger is not a zero-percent contribution")
		}
	}
}

func TestAdventureThreatCodecExactLengths(t *testing.T) {
	for _, count := range []int{0, 1, 64} {
		h := damageTestHit(100, 0)
		h.Version, h.ThreatPlayer = 2, 3
		h.Contributors = make([]AdventureDamageContribution, count)
		raw, err := h.MarshalBinary()
		if err != nil || len(raw) != AdventureThreatHeaderBytes+count*AdventureDamageContributorBytes {
			t.Fatal(len(raw), err)
		}
		got, err := DecodeAdventureDamageHit(raw)
		if err != nil || got.Version != 2 || got.ThreatPlayer != 3 || len(got.Contributors) != count {
			t.Fatal(got, err)
		}
		if _, err := DecodeAdventureDamageHit(raw[:len(raw)-1]); err == nil {
			t.Fatal("truncated v2 report accepted")
		}
	}
}

func TestAdventureThreatAbsentTargetRetainsActualSources(t *testing.T) {
	b := threatTestBattle(t, 100)
	one, two := damageTestBomb(1, 11), damageTestBomb(2, 12)
	damageTestOriginals(t, b, 77, []game.ExplodedBomb{one, two}, 55, 0)
	h := damageTestHit(100, 0, AdventureDamageContribution{one, 60, 1}, AdventureDamageContribution{two, 40, 1})
	h.Version = 2 // Known absent target, not an unknown native layout.
	if ack, reason := damageTestSubmit(t, b, h); !ack || reason != 0 {
		t.Fatal(ack, reason)
	}
	b.RequestAdventureDamageSeal(true)
	b.SealAdventureDamage(damageTestToken, 1, 0)
	for owner, want := range map[uint16]uint64{1: 60, 2: 40, 3: 0} {
		damage, total, known := b.AdventureContribution(owner, 1000+uint32(owner))
		if !known || total != 100 || damage != want {
			t.Fatal(owner, damage, total, known)
		}
	}
}

func TestAdventureThreatActualNativeCodecAndLedger(t *testing.T) {
	dir := os.Getenv("QQT_TEST_DAMAGE_VECTORS")
	if dir == "" {
		t.Skip("explicit vectors from the current x86 observation runner required")
	}
	for _, count := range []int{1, 64} {
		name := "threat-one-hit"
		if count == 64 {
			name = "threat-max-hit"
		}
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dir, name+".bin"))
			if err != nil {
				t.Fatal(err)
			}
			h, err := DecodeAdventureDamageHit(raw)
			if err != nil || h.Version != 2 || h.ThreatPlayer != 3 || h.Before != uint16(count) || h.After != 0 || len(h.Contributors) != count {
				t.Fatal("native v2 shape drift", h, err)
			}
			again, err := h.MarshalBinary()
			if err != nil || !bytes.Equal(raw, again) {
				t.Fatal("native-Go round trip changed wire bytes", err)
			}
			b, err := NewAdventureBattleWithStage(h.WireGameID, h.MapID, 1, 1, 1,
				[]AdventureParticipant{{UIN: 1001, PlayerID: 1, TeamID: 1}, {UIN: 1002, PlayerID: 2, TeamID: 1}, {UIN: 1003, PlayerID: 3, TeamID: 1}})
			if err != nil {
				t.Fatal(err)
			}
			token := strings.Repeat("1", 32)
			if err = b.ConfigureAdventureThreatStage(token, h.WireGameID, h.MapID, []uint16{uint16(count)}); err != nil {
				t.Fatal(err)
			}
			b.MarkDamageStageArmed(token)
			var bombs []game.ExplodedBomb
			for _, c := range h.Contributors {
				bombs = append(bombs, c.ExplodedBomb)
				body, err := (game.PlayerUseBombEvent{PlayerID: c.PlayerID, ClientTime: c.ClientTime, BombID: 99999, Row: c.Row, Column: c.Column, Power: 5}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				b.ObserveAdventureDamageEvent(c.PlayerID, 1000+uint32(c.PlayerID), h.WireGameID, game.GameEvent{Schema: game.PlayerUseBomb, Body: body})
			}
			body, _ := (game.BombExplodeEvent{PlayerID: 1, Bombs: bombs}).MarshalNetworkBinary()
			b.ObserveAdventureDamageEvent(1, 1001, h.WireGameID, game.GameEvent{Schema: game.NotifyBombExplode, Body: body})
			// Reuse the original HP packet fixture with the native vector's own
			// validated coordinates instead of assuming the other fixture's cell.
			body = make([]byte, 13)
			binary.BigEndian.PutUint16(body, h.Victim)
			binary.BigEndian.PutUint32(body[2:], h.Tick)
			binary.BigEndian.PutUint16(body[6:], h.X)
			binary.BigEndian.PutUint16(body[8:], h.Y)
			b.ObserveAdventureDamageEvent(1, 1001, h.WireGameID, game.GameEvent{Schema: game.PlayerBeHarmed, Body: body})
			parts, err := os.ReadFile(filepath.Join(dir, name+"-parts.txt"))
			if err != nil {
				t.Fatal(err)
			}
			var ack bool
			for i, line := range strings.Split(strings.TrimSpace(string(parts)), "\n") {
				fields := strings.Split(strings.TrimPrefix(strings.TrimSpace(line), "/qqt pve-damage "), "|")
				if len(line) >= 500 || len(fields) != 6 || fields[3] != strconv.Itoa(i) {
					t.Fatal("native fragment boundary", line)
				}
				part, err := hex.DecodeString(fields[5])
				if err != nil {
					t.Fatal(err)
				}
				total, _ := strconv.Atoi(fields[4])
				var reason uint32
				ack, reason = b.SubmitAdventureDamageFragment(token, 1, i, total, part)
				if reason != 0 {
					t.Fatal("native fragment rejected by actual server ledger", reason)
				}
			}
			if !ack {
				t.Fatal("native report never acknowledged")
			}
			b.RequestAdventureDamageSeal(true)
			if known, reason := b.SealAdventureDamage(token, 1, 0); !known || reason != 0 {
				t.Fatal(known, reason)
			}
			damage, total, known := b.AdventureContribution(3, 1003)
			if !known || damage != uint64(count) || total != uint64(count) {
				t.Fatal("native target attribution changed", damage, total, known)
			}
		})
	}
}
