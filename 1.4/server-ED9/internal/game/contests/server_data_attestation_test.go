package contests

import "testing"

func TestServerDataAttestationsRequireExactPrefixAndFreshTerminal(t *testing.T) {
	for _, name := range []string{"delayed-prefix", "delayed-after-exact", "wrong-prefix", "lost", "future", "wrong-current", "stale-only"} {
		t.Run(name, func(t *testing.T) {
			h, state := serverDataFixture(t, Damage)
			archive, err := NewServerDataArchive(t.TempDir(), h, state)
			if err != nil {
				t.Fatal(err)
			}
			for i, amount := range []uint32{100, 200} {
				if err = archive.Record(uint32(100+i*100), "damage", map[string]uint32{"sequence": uint32(i + 1), "tick_ms": uint32(100 + i*100), "damage": amount}, state, nil); err != nil {
					t.Fatal(err)
				}
			}
			exact := ServerDataAttestation{UIN: h.UIN, Sequence: 2, Total: 300}
			prefix := ServerDataAttestation{UIN: h.UIN, Sequence: 1, Total: 100}
			summaries := []ServerDataAttestation{prefix, exact}
			switch name {
			case "delayed-after-exact":
				summaries = []ServerDataAttestation{exact, prefix}
			case "wrong-prefix":
				summaries[0].Total = 99
			case "lost":
				summaries[0].Lost = 1
			case "future":
				summaries[0].Sequence = 3
			case "wrong-current":
				summaries[0] = ServerDataAttestation{UIN: h.UIN, Sequence: 2, Total: 299}
			case "stale-only":
				summaries = summaries[:1]
			}
			for i, summary := range summaries {
				if err = archive.Record(uint32(300+i*100), "attestation", summary, state, nil); err != nil {
					t.Fatal(err)
				}
			}
			// Negative cases deliberately claim a valid terminal. Independent deep
			// verification must reject the claim despite a correct outer digest.
			end := ServerDataEnd{Status: "quit", ElapsedMS: 1000, RecordingMS: 1000, CurrentMapID: 1650, Damage: 300, DamageSequence: 2, DamageTick: 200, Attested: true, AuditComplete: true}
			_, complete, err := archive.Close(1000, end, state)
			valid := name == "delayed-prefix" || name == "delayed-after-exact"
			if complete != valid || (err == nil) != valid {
				t.Fatalf("prefix/terminal validation: complete=%v error=%v want=%v", complete, err, valid)
			}
		})
	}
}
