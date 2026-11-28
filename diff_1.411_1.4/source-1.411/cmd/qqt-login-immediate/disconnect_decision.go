package main

import (
	"qqtang/internal/disconnectconfirm"
	"time"
)

// A local transport event only starts confirmation. This state owns the one
// automatic window transition, which is exclusively a verified Closed reply.
type disconnectDecision struct {
	challenge   [16]byte
	pending     uint32
	closedShown bool
	resolved    bool
	failures    uint
	next        time.Time
}

func (d *disconnectDecision) refresh(challenge [16]byte, pending uint32) {
	if challenge != d.challenge {
		*d = disconnectDecision{challenge: challenge, pending: pending}
		return
	}
	if pending != d.pending {
		d.pending = pending
		d.resolved = false
		d.failures = 0
		d.next = time.Time{}
	}
}
func (d *disconnectDecision) due(now time.Time, manual bool) bool {
	return manual || (!d.resolved && !now.Before(d.next))
}
func (d *disconnectDecision) accept(state byte, now time.Time) bool {
	switch state {
	case disconnectconfirm.Alive:
		d.resolved = true
		d.failures = 0
		return false
	case disconnectconfirm.Closed:
		d.resolved = true
		if !d.closedShown {
			d.closedShown = true
			return true
		}
		return false
	default:
		if d.failures < 4 {
			d.failures++
		}
		d.next = now.Add(time.Second * time.Duration(2<<d.failures))
		return false
	}
}
func sameDisconnectScope(a, b disconnectMailbox) bool {
	return a.UIN == b.UIN && a.Challenge == b.Challenge && a.Arm == b.Arm && a.Pending == b.Pending
}
