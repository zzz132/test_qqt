package match

import (
	"encoding/binary"
	"fmt"
	"testing"

	"qqtang/internal/protocol/game"
)

const damageTestToken = "0123456789abcdef0123456789abcdef"

func damageTestBattle(t *testing.T, hp uint16) *AdventureBattle {
	t.Helper()
	b, e := NewAdventureBattleWithStage(77, 1602, 1, 1, 1, []AdventureParticipant{{UIN: 1001, PlayerID: 1, TeamID: 1}, {UIN: 1002, PlayerID: 2, TeamID: 1}, {UIN: 1003, PlayerID: 3, TeamID: 1}})
	if e != nil {
		t.Fatal(e)
	}
	if e = b.ConfigureAdventureDamageStage(damageTestToken, 77, 1602, []uint16{hp}); e != nil {
		t.Fatal(e)
	}
	b.MarkDamageStageArmed(damageTestToken)
	return b
}
func damageTestBomb(owner uint16, tick uint32) game.ExplodedBomb {
	return game.ExplodedBomb{PlayerID: owner, ClientTime: tick, BombID: 1, Row: 3, Column: 4, RowMin: 1, RowMax: 7, ColumnMin: 1, ColumnMax: 7}
}
func damageTestOriginals(t *testing.T, b *AdventureBattle, wire uint32, bombs []game.ExplodedBomb, tick uint32, after uint16) {
	t.Helper()
	for _, bomb := range bombs {
		body, e := (game.PlayerUseBombEvent{PlayerID: bomb.PlayerID, ClientTime: bomb.ClientTime, BombID: 99999, Row: 1, Column: 1, Power: 5}).MarshalNetworkBinary()
		if e != nil {
			t.Fatal(e)
		}
		b.ObserveAdventureDamageEvent(bomb.PlayerID, 1000+uint32(bomb.PlayerID), wire, game.GameEvent{Schema: game.PlayerUseBomb, Body: body})
	}
	body, e := (game.BombExplodeEvent{PlayerID: 1, Bombs: bombs}).MarshalNetworkBinary()
	if e != nil {
		t.Fatal(e)
	}
	b.ObserveAdventureDamageEvent(1, 1001, wire, game.GameEvent{Schema: game.NotifyBombExplode, Body: body})
	body = make([]byte, 13)
	binary.BigEndian.PutUint16(body[0:2], 30300)
	binary.BigEndian.PutUint32(body[2:6], tick)
	binary.BigEndian.PutUint16(body[6:8], 160)
	binary.BigEndian.PutUint16(body[8:10], 120)
	binary.BigEndian.PutUint16(body[11:13], after)
	b.ObserveAdventureDamageEvent(1, 1001, wire, game.GameEvent{Schema: game.PlayerBeHarmed, Body: body})
}
func damageTestSubmit(t *testing.T, b *AdventureBattle, h AdventureDamageHit) (bool, uint32) {
	t.Helper()
	body, e := h.MarshalBinary()
	if e != nil {
		t.Fatal(e)
	}
	return b.SubmitAdventureDamageHit(damageTestToken, body)
}
func damageTestHit(before, after uint16, cs ...AdventureDamageContribution) AdventureDamageHit {
	var raw uint32
	for _, c := range cs {
		raw += c.Raw * uint32(c.Multiplicity)
	}
	return AdventureDamageHit{Sequence: 1, WireGameID: 77, MapID: 1602, Tick: 55, Victim: 30300, X: 160, Y: 120, Before: before, After: after, NativeRaw: uint16(raw), FullRaw: raw, Contributors: cs}
}
func TestAdventureDamageEffectiveLossOwnerAggregationAndRetry(t *testing.T) {
	b := damageTestBattle(t, 7)
	one, two, three := damageTestBomb(1, 11), damageTestBomb(1, 12), damageTestBomb(2, 13)
	damageTestOriginals(t, b, 77, []game.ExplodedBomb{one, two, three}, 55, 0)
	h := damageTestHit(7, 0, AdventureDamageContribution{one, 3, 1}, AdventureDamageContribution{two, 3, 1}, AdventureDamageContribution{three, 6, 1})
	for i := 0; i < 3; i++ {
		if ack, r := damageTestSubmit(t, b, h); !ack || r != 0 {
			t.Fatalf("retry%d ACK=%t reason%d", i, ack, r)
		}
	}
	b.RequestAdventureDamageSeal(true)
	if known, r := b.SealAdventureDamage(damageTestToken, 1, 0); !known || r != 0 {
		t.Fatal(known, r)
	}
	if b.damageAudit.totals[1] != 4 || b.damageAudit.totals[2] != 3 {
		t.Fatal("rounding must first aggregate per owner, equal remainder owner1 first", b.damageAudit.totals)
	}
	if highest, known := b.HighestAdventureDamage(1, 1001); !highest || !known {
		t.Fatal(highest, known)
	}
	if highest, known := b.HighestAdventureDamage(2, 1002); highest || !known {
		t.Fatal(highest, known)
	}
	if _, known := b.HighestAdventureDamage(1, 9999); known {
		t.Fatal("reused scene ID must not claim reward")
	}
}
func TestAdventureDamageMissingLineageAndHPFailClosed(t *testing.T) {
	for _, kind := range []string{"missing originals", "unknown owner", "wrong before", "overflow", "flags", "missing seal", "unmatched HP", "premature zero seal", "late HP", "late footer flags", "conflicting retry", "distant accepted flame"} {
		t.Run(kind, func(t *testing.T) {
			b := damageTestBattle(t, 10)
			bomb := damageTestBomb(1, 11)
			h := damageTestHit(10, 0, AdventureDamageContribution{bomb, 20, 1})
			if kind != "missing originals" && kind != "distant accepted flame" {
				damageTestOriginals(t, b, 77, []game.ExplodedBomb{bomb}, 55, 0)
			}
			switch kind {
			case "distant accepted flame":
				bomb.Row, bomb.Column, bomb.RowMin, bomb.RowMax, bomb.ColumnMin, bomb.ColumnMax = 20, 20, 19, 21, 19, 21
				damageTestOriginals(t, b, 77, []game.ExplodedBomb{bomb}, 55, 0)
				h.Contributors[0].ExplodedBomb = bomb
			case "unknown owner":
				h.Contributors[0].PlayerID = 0
			case "wrong before":
				h.Before = 11
			case "overflow":
				h.FullRaw = 65536
			case "flags":
				h.Flags = 1
			}
			if kind != "unmatched HP" && kind != "premature zero seal" {
				damageTestSubmit(t, b, h)
			}
			if kind == "premature zero seal" {
				b = damageTestBattle(t, 10)
			}
			if kind != "missing seal" {
				b.RequestAdventureDamageSeal(true)
				b.SealAdventureDamage(damageTestToken, 1, 0)
			}
			if kind == "late HP" {
				damageTestOriginals(t, b, 77, []game.ExplodedBomb{bomb}, 56, 0)
			}
			if kind == "late footer flags" {
				b.SealAdventureDamage(damageTestToken, 1, 1024)
			}
			if kind == "conflicting retry" {
				h.FullRaw++
				damageTestSubmit(t, b, h)
			}
			if _, known := b.HighestAdventureDamage(1, 1001); known {
				t.Fatal("incomplete audit invented highest", kind)
			}
		})
	}
}
func TestAdventureDamageOutOfOrderOriginalsAndPositiveTie(t *testing.T) {
	b := damageTestBattle(t, 10)
	a, z := damageTestBomb(1, 11), damageTestBomb(2, 12)
	h := damageTestHit(10, 0, AdventureDamageContribution{a, 10, 1}, AdventureDamageContribution{z, 10, 1})
	if ack, r := damageTestSubmit(t, b, h); ack || r != 0 {
		t.Fatal("report must wait independently accepted HP", ack, r)
	}
	damageTestOriginals(t, b, 77, []game.ExplodedBomb{a, z}, 55, 0)
	if ack, r := damageTestSubmit(t, b, h); !ack || r != 0 {
		t.Fatal(ack, r)
	}
	b.RequestAdventureDamageSeal(true)
	b.SealAdventureDamage(damageTestToken, 1, 0)
	for _, owner := range []uint16{1, 2} {
		if highest, known := b.HighestAdventureDamage(owner, 1000+uint32(owner)); !highest || !known {
			t.Fatal("positive ties share bonus", owner, highest, known)
		}
	}
	if highest, known := b.HighestAdventureDamage(3, 1003); highest || !known {
		t.Fatal("no positive damage", highest, known)
	}
}
func TestAdventureDamageWrongNonceAndForgedArbitratorCannotPoison(t *testing.T) {
	b := damageTestBattle(t, 10)
	bomb := damageTestBomb(1, 11)
	if b.DamageTokenAuthority(damageTestToken, 2, 1002) || b.DamageTokenAuthority(damageTestToken, 1, 9001) || b.DamageTokenAuthority("bad", 1, 1001) {
		t.Fatal("forged authority")
	}
	b.SubmitAdventureDamageHit("bad", []byte("bad"))
	damageTestOriginals(t, b, 77, []game.ExplodedBomb{bomb}, 55, 0)
	if ack, r := damageTestSubmit(t, b, damageTestHit(10, 0, AdventureDamageContribution{bomb, 20, 1})); !ack || r != 0 {
		t.Fatal(ack, r)
	}
	b.RequestAdventureDamageSeal(true)
	if known, r := b.SealAdventureDamage(damageTestToken, 1, 0); !known || r != 0 {
		t.Fatal("wrong nonce poisoned current", known, r)
	}
}
func TestAdventureDamageBinaryBoundaries(t *testing.T) {
	h := damageTestHit(10, 0)
	for i := 0; i < 64; i++ {
		h.Contributors = append(h.Contributors, AdventureDamageContribution{damageTestBomb(1, uint32(i+1)), 1, 1})
	}
	body, e := h.MarshalBinary()
	if e != nil || len(body) != 1255 {
		t.Fatal(len(body), e)
	}
	got, e := DecodeAdventureDamageHit(body)
	if e != nil || len(got.Contributors) != 64 {
		t.Fatal(got, e)
	}
	for _, n := range []int{0, 38, 40, 1254} {
		if _, e := DecodeAdventureDamageHit(body[:n]); e == nil {
			t.Fatal(fmt.Sprint("accepted truncated report ", n))
		}
	}
}

func TestAdventureDamagePreviousStageDrainsWithoutLosingNewStage(t *testing.T) {
	b := damageTestBattle(t, 10)
	a := damageTestBomb(1, 11)
	damageTestOriginals(t, b, 77, []game.ExplodedBomb{a}, 55, 0)
	old := damageTestHit(10, 0, AdventureDamageContribution{a, 20, 1})
	b.RequestAdventureDamageSeal(true)
	if _, e := b.RecordNPCDeath(1); e != nil {
		t.Fatal(e)
	}
	transition, e := b.PrepareNextStage(1)
	if e != nil {
		t.Fatal(e)
	}
	if e = b.AdvanceStageWithRule(1603, 2, 1, 1, transition.Survivors); e != nil {
		t.Fatal(e)
	}
	b.PublishWireStage(77, 78)
	const next = "11111111111111111111111111111111"
	if e = b.ConfigureAdventureDamageStage(next, 78, 1603, []uint16{20}); e != nil {
		t.Fatal(e)
	}
	b.MarkDamageStageArmed(next)
	if ack, r := damageTestSubmit(t, b, old); !ack || r != 0 {
		t.Fatal("closing stage report lost", ack, r)
	}
	if known, r := b.SealAdventureDamage(damageTestToken, 1, 0); !known || r != 0 {
		t.Fatal("closing stage seal rejected", known, r)
	}
	if _, known := b.HighestAdventureDamage(1, 1001); known {
		t.Fatal("unsealed new stage must not publish old winner")
	}
	z := damageTestBomb(2, 22)
	damageTestOriginals(t, b, 78, []game.ExplodedBomb{z}, 56, 0)
	h := damageTestHit(20, 0, AdventureDamageContribution{z, 30, 1})
	h.WireGameID = 78
	h.MapID = 1603
	h.Tick = 56
	body, _ := h.MarshalBinary()
	if ack, r := b.SubmitAdventureDamageHit(next, body); !ack || r != 0 {
		t.Fatal("new stage report", ack, r)
	}
	b.RequestAdventureDamageSeal(true)
	if known, r := b.SealAdventureDamage(next, 1, 0); !known || r != 0 {
		t.Fatal(known, r)
	}
	if highest, known := b.HighestAdventureDamage(2, 1002); !highest || !known || b.damageAudit.totals[1] != 10 || b.damageAudit.totals[2] != 20 {
		t.Fatal("journey totals reset/crossed stage", highest, known, b.damageAudit.totals)
	}
}

func TestAdventureDamageFragmentRetryTailCannotOccupyNewHead(t *testing.T) {
	b := damageTestBattle(t, 128)
	var bombs []game.ExplodedBomb
	var cs []AdventureDamageContribution
	for i := 1; i <= 64; i++ {
		bomb := damageTestBomb(uint16(1+(i-1)%3), uint32(i))
		bombs = append(bombs, bomb)
		cs = append(cs, AdventureDamageContribution{bomb, 1, 1})
	}
	damageTestOriginals(t, b, 77, bombs, 55, 64)
	h := damageTestHit(128, 64, cs...)
	first, _ := h.MarshalBinary()
	send := func(body []byte, part int) (bool, uint32) {
		t.Helper()
		return b.SubmitAdventureDamageFragment(damageTestToken, binary.BigEndian.Uint32(body[1:5]), part, (len(body)+191)/192, body[part*192:min((part+1)*192, len(body))])
	}
	for part := 0; part < 7; part++ {
		ack, r := send(first, part)
		if r != 0 || ack != (part == 6) {
			t.Fatal(part, ack, r)
		}
	}
	damageTestOriginals(t, b, 77, bombs, 56, 0)
	h.Sequence = 2
	h.Tick = 56
	h.Before = 64
	h.After = 0
	second, _ := h.MarshalBinary()
	for part := 0; part < 7; part++ {
		if ack, r := send(first, part); !ack || r != 0 {
			t.Fatal("accepted old fragment conflicted with new head", part, ack, r)
		}
		ack, r := send(second, part)
		if r != 0 || ack != (part == 6) {
			t.Fatal("new head lost", part, ack, r)
		}
	}
	b.RequestAdventureDamageSeal(true)
	if known, r := b.SealAdventureDamage(damageTestToken, 2, 0); !known || r != 0 {
		t.Fatal(known, r)
	}
}

func TestAdventureDamageZeroMeasurementAndAmbiguousPlacement(t *testing.T) {
	b := damageTestBattle(t, 10)
	b.RequestAdventureDamageSeal(false)
	if known, r := b.SealAdventureDamage(damageTestToken, 0, 0); !known || r != 0 {
		t.Fatal("failed run can legitimately retain living NPC", known, r)
	}
	if high, known := b.HighestAdventureDamage(1, 1001); high || !known {
		t.Fatal("zero is measured, never a positive leader", high, known)
	}
	b = damageTestBattle(t, 10)
	a := damageTestBomb(1, 11)
	damageTestOriginals(t, b, 77, []game.ExplodedBomb{a}, 55, 0)
	body, _ := (game.PlayerUseBombEvent{PlayerID: 1, ClientTime: 11, BombID: 123, Row: 1, Column: 1, Power: 4}).MarshalNetworkBinary()
	b.ObserveAdventureDamageEvent(1, 1001, 77, game.GameEvent{Schema: game.PlayerUseBomb, Body: body})
	if ack, r := damageTestSubmit(t, b, damageTestHit(10, 0, AdventureDamageContribution{a, 10, 1})); ack || r == 0 {
		t.Fatal("ambiguous placement accepted", ack, r)
	}
}
