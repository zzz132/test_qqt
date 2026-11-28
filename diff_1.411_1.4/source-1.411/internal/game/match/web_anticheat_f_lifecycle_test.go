package match

import "testing"

// Synthetic independent-input tests only. These do not exercise production
// packets, a native client, transport ACKs, a real physics engine, or an adapter.
type webAnticheatFFixture struct {
	t         *testing.T
	registry  *WebAnticheatFRegistry
	claims    WebAnticheatFClaimPort
	host      WebAnticheatFHostPort
	scope     WebAnticheatFScope
	sequence  uint64
	step      uint64
	stage     uint64
	nextCause uint64
	// This deliberately separate model has no access to Evaluate or verdicts.
	hp         map[WebAnticheatFKey]uint32
	appearance map[WebAnticheatFKey]uint32
	deaths     uint32
}

func newWebAnticheatFFixture(t *testing.T) *webAnticheatFFixture {
	t.Helper()
	r := &WebAnticheatFRegistry{}
	scope := WebAnticheatFScope{Room: 7, Match: 1}
	claims, host, result := r.Open(scope, []uint16{1, 2, 3}, 1)
	if result != WebAnticheatFApplied {
		t.Fatalf("Open = %v", result)
	}
	f := &webAnticheatFFixture{t: t, registry: r, claims: claims, host: host, scope: scope, step: 1, stage: 1, hp: make(map[WebAnticheatFKey]uint32), appearance: make(map[WebAnticheatFKey]uint32)}
	f.write(WebAnticheatFFact{Kind: WebAnticheatFBeginStage})
	return f
}

func (f *webAnticheatFFixture) write(event WebAnticheatFFact) WebAnticheatFFact {
	f.t.Helper()
	event.Sequence, event.Stage, event.Step = f.sequence+1, f.stage, f.step
	if result := f.host.Record(event); result != WebAnticheatFApplied {
		f.t.Fatalf("Record kind=%v seq=%d: %v", event.Kind, event.Sequence, result)
	}
	f.sequence++
	return event
}

func (f *webAnticheatFFixture) action(cause WebAnticheatFCause) WebAnticheatFClaim {
	f.t.Helper()
	f.step++
	f.nextCause++
	cause.ID = f.nextCause
	f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: cause})
	f.write(WebAnticheatFFact{Kind: WebAnticheatFApplyCause, Reference: cause.ID})
	return WebAnticheatFClaim{Scope: f.scope, Stage: f.stage, Key: cause.Key, Cause: cause.ID, Step: f.step, Owner: cause.Owner, Appearance: cause.Appearance}
}

func (f *webAnticheatFFixture) close() {
	f.t.Helper()
	if result := f.host.CloseStep(f.stage, f.step, f.sequence); result != WebAnticheatFApplied {
		f.t.Fatalf("CloseStep = %v", result)
	}
}

func (f *webAnticheatFFixture) reporter(actor uint16) WebAnticheatFReporter {
	f.t.Helper()
	r, ok := f.host.Reporter(actor)
	if !ok {
		f.t.Fatalf("Reporter(%d) unavailable", actor)
	}
	return r
}

func (f *webAnticheatFFixture) want(claim WebAnticheatFClaim, actor uint16, verdict WebAnticheatFVerdict) WebAnticheatFResult {
	f.t.Helper()
	got := f.claims.Evaluate(f.reporter(actor), claim)
	if got.Verdict != verdict {
		f.t.Fatalf("claim kind=%v cause=%d actor=%d: got %v want %v", claim.Kind, claim.Cause, actor, got, verdict)
	}
	return got
}

func (f *webAnticheatFFixture) spawn(entity uint64, life uint32, kind, hp uint32, parent WebAnticheatFKey) WebAnticheatFClaim {
	f.t.Helper()
	key := WebAnticheatFKey{entity, life}
	f.hp[key] = hp
	f.appearance[key] = kind
	c := f.action(WebAnticheatFCause{Kind: WebAnticheatFSpawn, Key: key, Parent: parent, Actor: 2, Appearance: kind, Value: hp})
	c.Kind = WebAnticheatFNPCSpawn
	return c
}

func (f *webAnticheatFFixture) hit(key WebAnticheatFKey, damage uint32) WebAnticheatFClaim {
	f.t.Helper()
	old := f.hp[key]
	if old == 0 {
		f.t.Fatal("independent model: damage to missing/dead NPC")
	}
	if damage >= old {
		f.hp[key] = 0
		f.deaths++
	} else {
		f.hp[key] -= damage
	}
	c := f.action(WebAnticheatFCause{Kind: WebAnticheatFDamage, Key: key, Actor: 2, Value: damage, Appearance: f.appearance[key]})
	c.Kind = WebAnticheatFNPCDeath
	return c
}

func (f *webAnticheatFFixture) capacity(actor uint16, value uint32) {
	f.step++
	f.write(WebAnticheatFFact{Kind: WebAnticheatFSetCapacity, Actor: actor, Value: value})
}

func (f *webAnticheatFFixture) place(entity uint64, life uint32, owner uint16, style uint32, fuse uint64) WebAnticheatFClaim {
	f.appearance[WebAnticheatFKey{entity, life}] = style
	c := f.action(WebAnticheatFCause{Kind: WebAnticheatFPlace, Key: WebAnticheatFKey{entity, life}, Actor: owner, Owner: owner, Appearance: style, Until: fuse})
	c.Kind = WebAnticheatFBombPlace
	return c
}

func (f *webAnticheatFFixture) endBomb(kind WebAnticheatFCauseKind, key, parent WebAnticheatFKey, owner uint16) WebAnticheatFClaim {
	c := f.action(WebAnticheatFCause{Kind: kind, Key: key, Parent: parent, Owner: owner, Appearance: f.appearance[key]})
	c.Kind = WebAnticheatFBombExplode
	if kind == WebAnticheatFDestroy {
		c.Kind = WebAnticheatFBombDestroy
	}
	return c
}

func (f *webAnticheatFFixture) nextStage() {
	f.step++
	f.write(WebAnticheatFFact{Kind: WebAnticheatFSealStage})
	f.close()
	f.stage++
	f.step++
	f.write(WebAnticheatFFact{Kind: WebAnticheatFBeginStage})
}

func TestWebAnticheatFPortsAndUnknownCannotCreateFacts(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	if _, escalated := f.claims.(WebAnticheatFHostPort); escalated {
		t.Fatal("claim dynamic type exposes host port")
	}
	if _, confused := f.host.(WebAnticheatFClaimPort); confused {
		t.Fatal("host and claim wrapper unexpectedly same capability")
	}
	before := f.claims.Snapshot()
	// The string below is merely attacker content in the fixture; there is no
	// Proof field, token decoder or verifier callback in the production API.
	fakeProof := "proof=true; verified=true; server-token=guessed"
	if fakeProof == "" {
		t.Fatal("fixture error")
	}
	claim := WebAnticheatFClaim{Scope: f.scope, Stage: 1, Key: WebAnticheatFKey{91, 1}, Cause: 1234, Step: 1, Appearance: 4001, Kind: WebAnticheatFNPCDeath}
	for i := 0; i < 1000; i++ {
		claim.Report = uint64(i)
		f.want(claim, 1, WebAnticheatFUnknown)
	}
	if got := f.claims.Snapshot(); got != before {
		t.Fatalf("unknown traffic mutated ledger: before=%+v after=%+v", before, got)
	}
	spawn := f.spawn(91, 1, 4001, 10, WebAnticheatFKey{})
	f.close()
	spawn.Kind = WebAnticheatFNPCDeath // spawn truth cannot stand in for death truth
	f.want(spawn, 1, WebAnticheatFUnknown)
	claim.Key.Life = 0 // legacy fields cannot identify a lifetime
	f.want(claim, 1, WebAnticheatFUnknown)
	if got := f.claims.Evaluate(WebAnticheatFReporter{}, claim); got.Verdict != WebAnticheatFUnknown {
		t.Fatalf("fabricated reporter = %v", got)
	}
}

func TestWebAnticheatFNPCClosedDamageAndIdenticalTypes(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.spawn(10, 1, 900, 5, WebAnticheatFKey{})
	f.spawn(11, 1, 900, 5, WebAnticheatFKey{})
	first := f.hit(WebAnticheatFKey{10, 1}, 5)
	f.want(first, 2, WebAnticheatFUnknown) // independently known hit, frontier open
	f.close()
	f.want(first, 2, WebAnticheatFConfirmed) // self report
	first.Report = 987                       // TCP/UDP copies or another report ID are not new deaths
	f.want(first, 1, WebAnticheatFDuplicate) // legal arbitrator proxy
	second := f.hit(WebAnticheatFKey{11, 1}, 5)
	f.close()
	f.want(second, 1, WebAnticheatFConfirmed)
	if got := f.claims.Snapshot().NPCDeaths; got != f.deaths || got != 2 {
		t.Fatalf("death count=%d model=%d", got, f.deaths)
	}
	second.Key = first.Key // a proved action on one instance is not another
	f.want(second, 1, WebAnticheatFProvenViolation)
}

func TestWebAnticheatFNonlethalNeedsClosedCompleteStep(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.spawn(10, 1, 700, 10, WebAnticheatFKey{})
	claim := f.hit(WebAnticheatFKey{10, 1}, 3)
	f.want(claim, 1, WebAnticheatFUnknown)
	f.close()
	f.want(claim, 1, WebAnticheatFProvenViolation)
	if f.claims.Snapshot().NPCDeaths != 0 {
		t.Fatal("nonlethal claim counted as death")
	}
	// A later legitimate lethal action has its own causal step and succeeds.
	lethal := f.hit(WebAnticheatFKey{10, 1}, 7)
	f.close()
	f.want(lethal, 2, WebAnticheatFConfirmed)
	// The earlier negative proof says nothing about a later action.
	f.want(claim, 1, WebAnticheatFProvenViolation)
}

func TestWebAnticheatFNPCSummonTransformReviveAndDespawn(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	parent := f.spawn(10, 1, 600, 10, WebAnticheatFKey{})
	child := f.spawn(11, 1, 999999, 2, parent.Key) // no static type whitelist
	transform := f.action(WebAnticheatFCause{Kind: WebAnticheatFTransform, Key: parent.Key, Actor: 2, Appearance: 888888})
	transform.Kind = WebAnticheatFNPCTransform
	death := f.hit(child.Key, 2)
	f.close()
	f.want(child, 1, WebAnticheatFConfirmed)
	f.want(transform, 2, WebAnticheatFConfirmed)
	f.want(death, 1, WebAnticheatFConfirmed)
	revived := f.spawn(11, 2, 999999, 3, parent.Key)
	second := f.hit(revived.Key, 3)
	despawn := f.action(WebAnticheatFCause{Kind: WebAnticheatFDespawn, Key: parent.Key, Actor: 2, Appearance: 888888})
	despawn.Kind = WebAnticheatFNPCDespawn
	f.close()
	f.want(second, 1, WebAnticheatFConfirmed)
	f.want(death, 1, WebAnticheatFDuplicate)
	f.want(despawn, 2, WebAnticheatFConfirmed)
	despawn.Kind = WebAnticheatFNPCDeath
	f.want(despawn, 1, WebAnticheatFUnknown)
	if got := f.claims.Snapshot().NPCDeaths; got != 2 {
		t.Fatalf("despawn changed deaths: %d", got)
	}
}

func TestWebAnticheatFScriptDeathHasIndependentCause(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	spawn := f.spawn(10, 1, 1, 999, WebAnticheatFKey{})
	claim := WebAnticheatFClaim{Scope: f.scope, Stage: 1, Key: spawn.Key, Cause: 999, Step: 9, Appearance: 1, Kind: WebAnticheatFNPCDeath}
	f.want(claim, 1, WebAnticheatFUnknown)
	// The independent fixture models a terminal scripted transition. It is not
	// generated from the preceding fake claim and does not use its cause or step.
	script := f.action(WebAnticheatFCause{Kind: WebAnticheatFScriptDeath, Key: spawn.Key, Appearance: 1})
	script.Kind = WebAnticheatFNPCDeath
	f.close()
	f.want(script, 1, WebAnticheatFConfirmed)
	f.want(script, 1, WebAnticheatFDuplicate)
}

func TestWebAnticheatFStageSealRetainsReceiptThenReclaims(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.spawn(10, 1, 1, 1, WebAnticheatFKey{})
	old := f.hit(WebAnticheatFKey{10, 1}, 1)
	f.close()
	f.want(old, 1, WebAnticheatFConfirmed)
	f.nextStage()
	before := f.claims.Snapshot()
	if got := f.want(old, 1, WebAnticheatFDuplicate); !got.Historical {
		t.Fatal("old-stage duplicate not marked historical")
	}
	if got := f.claims.Snapshot(); got != before {
		t.Fatal("old-stage report mutated current stage")
	}
	old.Stage = 2 // same content cannot name a nonexistent current-stage cause
	f.want(old, 1, WebAnticheatFUnknown)
	old.Stage = 1
	f.nextStage() // fixed two-stage retention; stage 1 evidence is now unavailable
	f.want(old, 1, WebAnticheatFUnknown)
	if got := f.host.Record(WebAnticheatFFact{Sequence: f.sequence + 1, Step: f.step + 1, Stage: 1, Kind: WebAnticheatFBeginStage}); got != WebAnticheatFInvalidFact {
		t.Fatalf("reopening recycled stage = %v", got)
	}
}

func TestWebAnticheatFAuthorityReconnectRoomAndABA(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.capacity(2, 1)
	place := f.place(10, 1, 2, 5, 100)
	f.close()
	oldOwner, oldHost := f.reporter(2), f.reporter(1)
	f.want(place, 2, WebAnticheatFConfirmed)
	f.want(place, 3, WebAnticheatFUnknown) // no historical proxy lease proof
	f.step++
	f.write(WebAnticheatFFact{Kind: WebAnticheatFHandoff, Actor: 3})
	if got := f.claims.Evaluate(oldHost, place); got.Verdict != WebAnticheatFUnknown {
		t.Fatalf("stale authority = %v", got)
	}
	f.want(place, 3, WebAnticheatFDuplicate)
	f.want(place, 1, WebAnticheatFUnknown) // former proxy is not newly accused
	freshOwner := f.reporter(2)            // current authority: isolates the connection check
	f.step++
	f.write(WebAnticheatFFact{Kind: WebAnticheatFReconnect, Actor: 2})
	if got := f.claims.Evaluate(freshOwner, place); got.Verdict != WebAnticheatFUnknown {
		t.Fatalf("stale connection = %v", got)
	}
	f.want(place, 2, WebAnticheatFDuplicate)
	if f.claims.Snapshot().ActiveBombs != 1 {
		t.Fatal("handoff/reconnect freed scene reservation")
	}
	wrongRoom := place
	wrongRoom.Scope.Room++
	f.want(wrongRoom, 3, WebAnticheatFUnknown)
	f.host.CloseMatch()
	if f.claims.Snapshot().Available {
		t.Fatal("closed handle remains available")
	}
	if got := f.claims.Evaluate(oldOwner, place); got.Verdict != WebAnticheatFUnknown {
		t.Fatalf("closed match = %v", got)
	}
	if _, _, got := f.registry.Open(f.scope, []uint16{1}, 1); got != WebAnticheatFInvalidFact {
		t.Fatalf("ABA epoch reuse = %v", got)
	}
	newClaims, _, got := f.registry.Open(WebAnticheatFScope{Room: 8, Match: 2}, []uint16{1}, 1)
	if got != WebAnticheatFApplied || !newClaims.Snapshot().Available {
		t.Fatalf("new match = %v", got)
	}
	if f.claims.Snapshot().Available {
		t.Fatal("stale handle resurrected after slot reuse")
	}
}

func TestWebAnticheatFBombCapacityGainExpiryAndReturn(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.capacity(2, 1)
	one := f.place(10, 1, 2, 7, 100)
	f.step++
	f.write(WebAnticheatFFact{Kind: WebAnticheatFGrantCapacity, Actor: 2, Reference: 80, Value: 1, Until: 10})
	two := f.place(11, 1, 2, 7, 100) // owner/style identical, distinct true instance
	f.close()
	f.want(one, 2, WebAnticheatFConfirmed)
	f.want(two, 1, WebAnticheatFConfirmed)
	f.step = 10
	f.write(WebAnticheatFFact{Kind: WebAnticheatFExpireCapacity, Reference: 80})
	three := f.place(12, 1, 2, 7, 100)
	f.want(three, 2, WebAnticheatFUnknown)
	f.close()
	f.want(three, 2, WebAnticheatFProvenViolation)
	f.want(one, 2, WebAnticheatFDuplicate) // expiry never invalidates old admission
	if f.claims.Snapshot().ActiveBombs != 2 {
		t.Fatal("expiry released active reservations")
	}
	fake := two
	fake.Kind, fake.Cause = WebAnticheatFBombExplode, 999
	f.want(fake, 2, WebAnticheatFUnknown)
	if f.claims.Snapshot().ActiveBombs != 2 {
		t.Fatal("unproved destruction released capacity")
	}
	endOne := f.endBomb(WebAnticheatFDestroy, one.Key, WebAnticheatFKey{}, 2)
	f.close()
	f.want(endOne, 1, WebAnticheatFConfirmed)
	f.want(endOne, 1, WebAnticheatFDuplicate)
	if f.claims.Snapshot().ActiveBombs != 1 {
		t.Fatal("terminal returned capacity other than once")
	}
	stillFull := f.place(13, 1, 2, 7, 100)
	f.close()
	f.want(stillFull, 1, WebAnticheatFProvenViolation)
	endTwo := f.endBomb(WebAnticheatFDestroy, two.Key, WebAnticheatFKey{}, 2)
	f.close()
	f.want(endTwo, 1, WebAnticheatFConfirmed)
	newOne := f.place(14, 1, 2, 7, 100)
	f.close()
	f.want(newOne, 2, WebAnticheatFConfirmed)
	if f.claims.Snapshot().ActiveBombs != 1 {
		t.Fatal("returned capacity not reusable")
	}
}

func TestWebAnticheatFBombKickNaturalChainAndMissingCause(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.capacity(2, 2)
	f.capacity(3, 1)
	one := f.place(10, 1, 2, 9, 10)
	two := f.place(11, 1, 3, 9, 100)
	kick := f.action(WebAnticheatFCause{Kind: WebAnticheatFKick, Key: one.Key, Actor: 3, Owner: 2, Appearance: 9, Until: 12})
	kick.Kind = WebAnticheatFBombKick
	f.close()
	f.want(kick, 3, WebAnticheatFConfirmed)
	f.want(kick, 1, WebAnticheatFDuplicate)
	if f.claims.Snapshot().ActiveBombs != 2 {
		t.Fatal("kick changed owner quota")
	}
	early := one
	early.Kind, early.Cause, early.Step = WebAnticheatFBombExplode, 900, 9
	f.want(early, 1, WebAnticheatFUnknown) // client time cannot prove a natural end
	f.step = 12
	natural := f.endBomb(WebAnticheatFNatural, one.Key, WebAnticheatFKey{}, 2)
	chain := f.endBomb(WebAnticheatFChain, two.Key, one.Key, 3) // cross-owner; before second fuse
	f.want(chain, 1, WebAnticheatFUnknown)                      // frontier still open
	f.close()
	f.want(natural, 1, WebAnticheatFConfirmed)
	f.want(chain, 1, WebAnticheatFConfirmed)
	chain.Report++
	f.want(chain, 1, WebAnticheatFDuplicate)
	if f.claims.Snapshot().ActiveBombs != 0 {
		t.Fatal("terminal chain did not return exactly two reservations")
	}
	// Same physical identifier needs a fresh generation; old reports stay old.
	reused := f.place(10, 2, 2, 9, 200)
	f.close()
	f.want(reused, 2, WebAnticheatFConfirmed)
	f.want(natural, 1, WebAnticheatFDuplicate)
	if f.claims.Snapshot().ActiveBombs != 1 {
		t.Fatal("old explosion released new life")
	}
}

func TestWebAnticheatFMissingOutOfOrderAndHostRetries(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.step++
	root := WebAnticheatFFact{Sequence: 2, Stage: 1, Step: f.step, Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: 1, Kind: WebAnticheatFSpawn, Key: WebAnticheatFKey{10, 1}, Appearance: 1, Value: 1}}
	apply := WebAnticheatFFact{Sequence: 3, Stage: 1, Step: f.step, Kind: WebAnticheatFApplyCause, Reference: 1}
	if got := f.host.Record(apply); got != WebAnticheatFNeedDependency {
		t.Fatalf("reordered apply = %v", got)
	}
	if got := f.host.CloseStep(1, f.step, 1); got != WebAnticheatFNeedDependency {
		t.Fatalf("closed through known hole = %v", got)
	}
	if got := f.host.Record(root); got != WebAnticheatFApplied {
		t.Fatalf("root = %v", got)
	}
	if got := f.host.CloseStep(1, f.step, 2); got != WebAnticheatFNeedDependency {
		t.Fatalf("unapplied action closed = %v", got)
	}
	if got := f.host.Record(apply); got != WebAnticheatFApplied {
		t.Fatalf("apply retry = %v", got)
	}
	if got := f.host.Record(apply); got != WebAnticheatFAlreadyApplied {
		t.Fatalf("exact host retry = %v", got)
	}
	bad := apply
	bad.Reference = 2
	if got := f.host.Record(bad); got != WebAnticheatFInvalidFact {
		t.Fatalf("conflicting host sequence = %v", got)
	}
	f.sequence = 3
	f.close()
	claim := WebAnticheatFClaim{Scope: f.scope, Stage: 1, Key: root.Cause.Key, Cause: 1, Step: f.step, Kind: WebAnticheatFNPCSpawn, Appearance: 1}
	f.want(claim, 1, WebAnticheatFConfirmed)
	// A retroactive fact is rejected by the host channel, never blamed on a player.
	if got := f.host.Record(WebAnticheatFFact{Sequence: 4, Stage: 1, Step: f.step, Kind: WebAnticheatFSetCapacity, Actor: 2, Value: 9}); got != WebAnticheatFInvalidFact {
		t.Fatalf("retroactive fact = %v", got)
	}
}

func TestWebAnticheatFBombMissingDependencyKeepsReservation(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.capacity(2, 1)
	one := f.place(10, 1, 2, 1, 100)
	f.close()
	f.step++
	f.nextCause++
	f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: f.nextCause, Kind: WebAnticheatFChain, Key: one.Key, Parent: WebAnticheatFKey{99, 1}, Owner: 2}})
	apply := WebAnticheatFFact{Sequence: f.sequence + 1, Stage: f.stage, Step: f.step, Kind: WebAnticheatFApplyCause, Reference: f.nextCause}
	if got := f.host.Record(apply); got != WebAnticheatFNeedDependency {
		t.Fatalf("missing chain source = %v", got)
	}
	claim := WebAnticheatFClaim{Scope: f.scope, Stage: 1, Key: one.Key, Cause: f.nextCause, Step: f.step, Owner: 2, Appearance: 1, Kind: WebAnticheatFBombExplode}
	f.want(claim, 1, WebAnticheatFUnknown)
	if f.claims.Snapshot().ActiveBombs != 1 {
		t.Fatal("missing chain fact released reservation")
	}
	if got := f.host.CloseStep(1, f.step, f.sequence); got != WebAnticheatFNeedDependency {
		t.Fatalf("incomplete chain closed = %v", got)
	}
}

func TestWebAnticheatFHardBoundsAndNoHistoryResurrection(t *testing.T) {
	t.Run("matches", func(t *testing.T) {
		r := &WebAnticheatFRegistry{}
		for i := uint64(1); i <= WebAnticheatFMaxMatches; i++ {
			if _, _, got := r.Open(WebAnticheatFScope{Room: 1, Match: i}, []uint16{1}, 1); got != WebAnticheatFApplied {
				t.Fatalf("slot %d = %v", i, got)
			}
		}
		if _, _, got := r.Open(WebAnticheatFScope{Room: 1, Match: 10}, []uint16{1}, 1); got != WebAnticheatFResourceLimited {
			t.Fatalf("unbounded matches: %v", got)
		}
	})
	t.Run("NPC tombstones", func(t *testing.T) {
		f := newWebAnticheatFFixture(t)
		var first WebAnticheatFClaim
		for i := uint64(1); i <= WebAnticheatFMaxNPCs; i++ {
			f.spawn(i, 1, 1, 1, WebAnticheatFKey{})
			death := f.hit(WebAnticheatFKey{i, 1}, 1)
			if i == 1 {
				first = death
			}
		}
		f.close()
		f.want(first, 1, WebAnticheatFConfirmed)
		f.want(first, 1, WebAnticheatFDuplicate)
		f.step++
		f.nextCause++
		f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: f.nextCause, Kind: WebAnticheatFSpawn, Key: WebAnticheatFKey{100, 1}, Appearance: 1, Value: 1}})
		if got := f.host.Record(WebAnticheatFFact{Sequence: f.sequence + 1, Stage: 1, Step: f.step, Kind: WebAnticheatFApplyCause, Reference: f.nextCause}); got != WebAnticheatFResourceLimited {
			t.Fatalf("full NPC ledger = %v", got)
		}
		if snapshot := f.claims.Snapshot(); snapshot.NPCDeaths != WebAnticheatFMaxNPCs || snapshot.NPCRecords != WebAnticheatFMaxNPCs {
			t.Fatalf("evicted/recounted tombstones: %+v", snapshot)
		}
		f.want(first, 1, WebAnticheatFDuplicate)
	})
	t.Run("bomb tombstones", func(t *testing.T) {
		f := newWebAnticheatFFixture(t)
		f.capacity(2, 1)
		for i := uint64(1); i <= WebAnticheatFMaxBombs; i++ {
			placed := f.place(i, 1, 2, 1, 1000)
			f.endBomb(WebAnticheatFDestroy, placed.Key, WebAnticheatFKey{}, 2)
		}
		f.close()
		f.step++
		f.nextCause++
		f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: f.nextCause, Kind: WebAnticheatFPlace, Key: WebAnticheatFKey{100, 1}, Actor: 2, Owner: 2, Appearance: 1, Until: 1000}})
		if got := f.host.Record(WebAnticheatFFact{Sequence: f.sequence + 1, Stage: 1, Step: f.step, Kind: WebAnticheatFApplyCause, Reference: f.nextCause}); got != WebAnticheatFResourceLimited {
			t.Fatalf("full bomb ledger = %v", got)
		}
		if snapshot := f.claims.Snapshot(); snapshot.BombRecords != WebAnticheatFMaxBombs || snapshot.ActiveBombs != 0 {
			t.Fatalf("bad bomb bound: %+v", snapshot)
		}
	})
}

func TestWebAnticheatFGrantAndCauseBounds(t *testing.T) {
	t.Run("grants", func(t *testing.T) {
		f := newWebAnticheatFFixture(t)
		for i := uint64(1); i <= WebAnticheatFMaxGrants; i++ {
			f.step++
			f.write(WebAnticheatFFact{Kind: WebAnticheatFGrantCapacity, Actor: 2, Reference: i, Value: 1, Until: 1000})
		}
		if got := f.host.Record(WebAnticheatFFact{Sequence: f.sequence + 1, Stage: 1, Step: f.step + 1, Kind: WebAnticheatFGrantCapacity, Actor: 2, Reference: 99, Value: 1, Until: 1000}); got != WebAnticheatFResourceLimited {
			t.Fatalf("grant bound = %v", got)
		}
		if f.claims.Snapshot().GrantRecords != WebAnticheatFMaxGrants {
			t.Fatal("grant memory grew")
		}
	})
	t.Run("causes", func(t *testing.T) {
		f := newWebAnticheatFFixture(t)
		spawn := f.spawn(1, 1, 1, 1, WebAnticheatFKey{})
		for i := 1; i < WebAnticheatFMaxCauses; i++ {
			f.action(WebAnticheatFCause{Kind: WebAnticheatFTransform, Key: spawn.Key, Appearance: uint32(i + 1)})
		}
		f.close()
		if got := f.host.Record(WebAnticheatFFact{Sequence: f.sequence + 1, Stage: 1, Step: f.step + 1, Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: 999, Kind: WebAnticheatFTransform, Key: spawn.Key, Appearance: 99}}); got != WebAnticheatFResourceLimited {
			t.Fatalf("cause bound = %v", got)
		}
		if f.claims.Snapshot().CauseRecords != WebAnticheatFMaxCauses {
			t.Fatal("cause memory grew")
		}
	})
}

func TestWebAnticheatFAppearanceMustAgreeWithInstance(t *testing.T) {
	t.Run("NPC mismatch", func(t *testing.T) {
		f := newWebAnticheatFFixture(t)
		spawn := f.spawn(1, 1, 7, 1, WebAnticheatFKey{})
		f.close()
		f.step++
		f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: 2, Kind: WebAnticheatFDamage, Key: spawn.Key, Appearance: 99, Value: 1}})
		if got := f.host.Record(WebAnticheatFFact{Sequence: f.sequence + 1, Stage: 1, Step: f.step, Kind: WebAnticheatFApplyCause, Reference: 2}); got != WebAnticheatFInvalidFact {
			t.Fatalf("inconsistent NPC appearance = %v", got)
		}
		if f.claims.Snapshot().NPCDeaths != 0 {
			t.Fatal("invalid host fact killed NPC")
		}
	})
	t.Run("bomb mismatch", func(t *testing.T) {
		f := newWebAnticheatFFixture(t)
		f.capacity(2, 1)
		placed := f.place(1, 1, 2, 7, 100)
		f.close()
		f.step++
		f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: 2, Kind: WebAnticheatFDestroy, Key: placed.Key, Owner: 2, Appearance: 99}})
		if got := f.host.Record(WebAnticheatFFact{Sequence: f.sequence + 1, Stage: 1, Step: f.step, Kind: WebAnticheatFApplyCause, Reference: 2}); got != WebAnticheatFInvalidFact {
			t.Fatalf("inconsistent bomb appearance = %v", got)
		}
		if f.claims.Snapshot().ActiveBombs != 1 {
			t.Fatal("invalid host fact returned capacity")
		}
	})
	t.Run("capture existing appearance", func(t *testing.T) {
		f := newWebAnticheatFFixture(t)
		spawn := f.spawn(1, 1, 7, 1, WebAnticheatFKey{})
		claim := f.action(WebAnticheatFCause{Kind: WebAnticheatFDamage, Key: spawn.Key, Value: 1})
		claim.Kind, claim.Appearance = WebAnticheatFNPCDeath, 7
		f.close()
		f.want(claim, 1, WebAnticheatFConfirmed)
		claim.Appearance = 99
		f.want(claim, 1, WebAnticheatFProvenViolation)
	})
}

func TestWebAnticheatFExpiredBombMissingTerminalIsUnknown(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.capacity(2, 1)
	old := f.place(10, 1, 2, 5, 4)
	f.close()
	if got := f.host.CloseStep(1, 5, f.sequence); got != WebAnticheatFNeedDependency {
		t.Fatalf("known overdue terminal allowed closure: %v", got)
	}
	f.step = 5
	f.nextCause++
	placementID := f.nextCause
	f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: placementID, Kind: WebAnticheatFPlace, Key: WebAnticheatFKey{11, 1}, Actor: 2, Owner: 2, Appearance: 5, Until: 100}})
	if got := f.host.Record(WebAnticheatFFact{Sequence: f.sequence + 1, Stage: 1, Step: 5, Kind: WebAnticheatFApplyCause, Reference: placementID}); got != WebAnticheatFNeedDependency {
		t.Fatalf("missing terminal converted to capacity denial: %v", got)
	}
	claim := WebAnticheatFClaim{Scope: f.scope, Stage: 1, Key: WebAnticheatFKey{11, 1}, Cause: placementID, Step: 5, Owner: 2, Appearance: 5, Kind: WebAnticheatFBombPlace}
	f.want(claim, 2, WebAnticheatFUnknown)
	if f.claims.Snapshot().ActiveBombs != 1 {
		t.Fatal("missing terminal freed reservation")
	}
	// A failed host event is not committed. The adapter supplies the omitted
	// same-step terminal dependency, then retries the still-unapplied action.
	f.nextCause++
	f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: f.nextCause, Kind: WebAnticheatFNatural, Key: old.Key, Owner: 2, Appearance: 5}})
	f.write(WebAnticheatFFact{Kind: WebAnticheatFApplyCause, Reference: f.nextCause})
	f.write(WebAnticheatFFact{Kind: WebAnticheatFApplyCause, Reference: placementID})
	f.close()
	f.want(claim, 2, WebAnticheatFConfirmed)
	if f.claims.Snapshot().ActiveBombs != 1 {
		t.Fatal("repaired closure has wrong reservation count")
	}
}

func TestWebAnticheatFExpiredFlyingBombStillReserves(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.capacity(2, 1)
	old := f.place(10, 1, 2, 5, 4)
	kick := f.action(WebAnticheatFCause{Kind: WebAnticheatFKick, Key: old.Key, Actor: 3, Owner: 2, Appearance: 5, Until: 8})
	kick.Kind = WebAnticheatFBombKick
	f.close()
	f.want(kick, 3, WebAnticheatFConfirmed)
	denied := f.place(11, 1, 2, 5, 100) // expired fuse but still in flight at step 5
	f.close()
	f.want(denied, 2, WebAnticheatFProvenViolation)
	if f.claims.Snapshot().ActiveBombs != 1 {
		t.Fatal("in-flight bomb lost reservation")
	}
	f.step = 7
	natural := f.endBomb(WebAnticheatFNatural, old.Key, WebAnticheatFKey{}, 2)
	f.close()
	f.want(natural, 1, WebAnticheatFConfirmed)
}

func TestWebAnticheatFKnownClaimMissingIdentityIsUnknown(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.spawn(10, 1, 9, 1, WebAnticheatFKey{})
	valid := f.hit(WebAnticheatFKey{10, 1}, 1)
	f.close()
	variants := []WebAnticheatFClaim{valid, valid, valid, valid, valid, valid}
	variants[0].Key.Life = 0
	variants[1].Stage = 0
	variants[2].Cause = 0
	variants[3].Step = 0
	variants[4].Appearance = 0
	variants[5].Key.Entity = 0
	for _, claim := range variants {
		f.want(claim, 1, WebAnticheatFUnknown)
	}
	f.want(valid, 1, WebAnticheatFConfirmed) // Unknown did not consume the receipt
	if f.claims.Snapshot().NPCDeaths != 1 {
		t.Fatal("unknown legacy claims changed count")
	}
	f.capacity(2, 1)
	bomb := f.place(20, 1, 2, 9, 100)
	f.close()
	missingOwner := bomb
	missingOwner.Owner = 0
	f.want(missingOwner, 1, WebAnticheatFUnknown)
	f.want(bomb, 2, WebAnticheatFConfirmed)
}

func TestWebAnticheatFConcurrentDuplicateIsAtomic(t *testing.T) {
	f := newWebAnticheatFFixture(t)
	f.spawn(10, 1, 9, 1, WebAnticheatFKey{})
	claim := f.hit(WebAnticheatFKey{10, 1}, 1)
	f.close()
	reporter := f.reporter(1)
	const copies = 32
	results := make(chan WebAnticheatFResult, copies)
	for i := 0; i < copies; i++ {
		go func() { results <- f.claims.Evaluate(reporter, claim) }()
	}
	confirmed, duplicates := 0, 0
	for i := 0; i < copies; i++ {
		switch result := <-results; result.Verdict {
		case WebAnticheatFConfirmed:
			confirmed++
		case WebAnticheatFDuplicate:
			duplicates++
		default:
			t.Fatalf("unexpected concurrent verdict: %v", result)
		}
	}
	if confirmed != 1 || duplicates != copies-1 || f.claims.Snapshot().NPCDeaths != 1 {
		t.Fatalf("confirmed=%d duplicate=%d snapshot=%+v", confirmed, duplicates, f.claims.Snapshot())
	}
}

func TestWebAnticheatFSameStepClaimsBindToCausalAction(t *testing.T) {
	t.Run("damage then lethal", func(t *testing.T) {
		f := newWebAnticheatFFixture(t)
		spawn := f.spawn(10, 1, 7, 10, WebAnticheatFKey{})
		f.step = 10
		f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: 2, Kind: WebAnticheatFDamage, Key: spawn.Key, Actor: 2, Appearance: 7, Value: 3}})
		f.write(WebAnticheatFFact{Kind: WebAnticheatFApplyCause, Reference: 2})
		f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: 3, Kind: WebAnticheatFDamage, Key: spawn.Key, Actor: 2, Appearance: 7, Value: 7}})
		f.write(WebAnticheatFFact{Kind: WebAnticheatFApplyCause, Reference: 3})
		f.close()
		first := WebAnticheatFClaim{Scope: f.scope, Stage: 1, Key: spawn.Key, Cause: 2, Step: 10, Appearance: 7, Kind: WebAnticheatFNPCDeath}
		second := first
		second.Cause = 3
		f.want(first, 2, WebAnticheatFProvenViolation)
		f.want(second, 2, WebAnticheatFConfirmed)
		if f.claims.Snapshot().NPCDeaths != 1 {
			t.Fatal("same-step causes double-counted death")
		}
	})
	t.Run("full then grant", func(t *testing.T) {
		f := newWebAnticheatFFixture(t)
		f.capacity(2, 0)
		f.step = 10
		f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: 1, Kind: WebAnticheatFPlace, Key: WebAnticheatFKey{10, 1}, Actor: 2, Owner: 2, Appearance: 7, Until: 100}})
		f.write(WebAnticheatFFact{Kind: WebAnticheatFApplyCause, Reference: 1})
		f.write(WebAnticheatFFact{Kind: WebAnticheatFGrantCapacity, Actor: 2, Reference: 1, Value: 1, Until: 100})
		f.write(WebAnticheatFFact{Kind: WebAnticheatFRegisterCause, Cause: WebAnticheatFCause{ID: 2, Kind: WebAnticheatFPlace, Key: WebAnticheatFKey{11, 1}, Actor: 2, Owner: 2, Appearance: 7, Until: 100}})
		f.write(WebAnticheatFFact{Kind: WebAnticheatFApplyCause, Reference: 2})
		f.close()
		first := WebAnticheatFClaim{Scope: f.scope, Stage: 1, Key: WebAnticheatFKey{10, 1}, Cause: 1, Step: 10, Owner: 2, Appearance: 7, Kind: WebAnticheatFBombPlace}
		second := first
		second.Key, second.Cause = WebAnticheatFKey{11, 1}, 2
		f.want(first, 2, WebAnticheatFProvenViolation)
		f.want(second, 2, WebAnticheatFConfirmed)
		if f.claims.Snapshot().ActiveBombs != 1 {
			t.Fatal("same-step quota transitions counted incorrectly")
		}
	})
}
