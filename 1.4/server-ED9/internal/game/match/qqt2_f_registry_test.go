package match

import "testing"

func TestQQT2FactPrototypeRejectsForeignRegistryReporter(t *testing.T) {
	target := newWebAnticheatFFixture(t)
	claim := target.spawn(700, 1, 41, 100, WebAnticheatFKey{})
	target.close()
	foreign := newWebAnticheatFFixture(t)
	// The namespaces intentionally overlap, as independent registries can start
	// at the same room/epoch. A reporter must remain bound to its issuing ledger.
	reporter := foreign.reporter(2)
	if got := target.claims.Evaluate(reporter, claim); got.Verdict != WebAnticheatFUnknown {
		t.Fatalf("foreign registry reporter authorized a target fact: %+v", got)
	}
	target.want(claim, 2, WebAnticheatFConfirmed)
	target.want(claim, 2, WebAnticheatFDuplicate)
}
