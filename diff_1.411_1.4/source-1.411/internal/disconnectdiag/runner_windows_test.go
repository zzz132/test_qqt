//go:build windows

package disconnectdiag

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"testing"
	"time"
)

type scenarioTarget struct {
	id     Identity
	exited bool
	code   uint32
	closed bool
}

func (p *scenarioTarget) Identity() Identity          { return p.id }
func (p *scenarioTarget) Poll() (bool, uint32, error) { return p.exited, p.code, nil }
func (p *scenarioTarget) Close()                      { p.closed = true }

func TestConnectionFailureAndProcessRestartTimeline(t *testing.T) {
	root := fixtureInstall(t)
	cfg := &Config{Root: root, Output: filepath.Join(root, "timeline")}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	defer cfg.Close()
	cfg.Server = ServerConfig{State: "literal", HasIP: true, IP: netip.MustParseAddr("203.0.113.10")}
	now := time.Unix(1000, 0)
	store, err := openStore(cfg, now)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	first := &scenarioTarget{id: Identity{PID: 42, Created: 100}}
	second := &scenarioTarget{id: Identity{PID: 42, Created: 200}}
	active := first
	row := ConnInfo{Proto: "tcp4", LocalPort: 12345, RemoteIP: "203.0.113.10", RemotePort: 18000, State: "ESTABLISHED"}
	rows := map[uint32][]ConnInfo{42: {row}}
	var queryErr error
	s := &runState{
		cfg: cfg, store: store, begin: now, instances: make(map[Identity]*instance),
		deps: Deps{
			Now:        func() time.Time { return now },
			Discover:   func() ([]Candidate, error) { return []Candidate{{PID: 42}}, nil },
			Attach:     func(Candidate) (Target, error) { return active, nil },
			ReadTCP:    func([]uint32) (map[uint32][]ConnInfo, error) { return rows, queryErr },
			ReadIfaces: func() (IfaceSnapshot, error) { return IfaceSnapshot{Total: 1, Up: 1}, nil },
			Aux:        noAuxSource{},
		},
	}
	s.tick(nil)
	if s.tcp.ConfiguredAdded != 1 || s.instances[first.id].configuredCount != 1 {
		t.Fatal("raw OS rows were not matched to configured server IP")
	}
	// A failed query must keep the prior observation, never fabricate closure.
	now = now.Add(time.Second)
	queryErr = errors.New("synthetic denied table")
	s.tick(nil)
	if !s.tcpUnknown || s.tcp.Removed != 0 || s.instances[first.id].configuredCount != 1 {
		t.Fatal("unknown query erased prior connection")
	}
	// Only a successful empty snapshot can record the observed disappearance.
	now = now.Add(time.Second)
	queryErr, rows = nil, map[uint32][]ConnInfo{42: nil}
	s.tick(nil)
	if s.tcpUnknown || s.tcp.ConfiguredRemoved != 1 || s.tcp.ConfiguredZeroTransitions != 1 {
		t.Fatalf("empty successful snapshot not recorded accurately: %+v", s.tcp)
	}
	s.handleMark()
	if len(s.marks) != 1 || s.marks[0].Configured != 0 || s.marks[0].Alive != 1 || s.marks[0].TimelineLen == 0 {
		t.Fatalf("mark lost live-process/closed-connection context: %+v", s.marks)
	}
	// Same PID, different birth time: retained old handle still supplies its
	// actual exit code, including 259, which is not an alive sentinel here.
	first.exited, first.code = true, 259
	active = second
	now = now.Add(time.Second)
	s.tick(nil)
	now = now.Add(time.Second)
	s.tick(nil)
	if s.admitted != 2 || !s.instances[first.id].exitKnown || s.instances[first.id].exitCode != 259 || s.instances[second.id] == nil {
		t.Fatal("PID reuse merged lifecycles or lost actual retained-handle exit code")
	}
	if err := s.finish(context.Background()); err != nil {
		t.Fatal(err)
	}
}
