package persistence

import (
	"encoding/hex"
	"path/filepath"
	"testing"
)

func TestEnforcementEvidenceStreamSurvivesRestartAndSeparatesDatabases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic-stream.sqlite")
	first, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := first.EnforcementEvidenceStreamID(t.Context())
	if err != nil || len(identity) != 64 {
		t.Fatal(identity, err)
	}
	if _, err = hex.DecodeString(identity); err != nil {
		t.Fatal(err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if reopened, err := second.EnforcementEvidenceStreamID(t.Context()); err != nil || reopened != identity {
		t.Fatal("ordinary restart reset GM dedup identity", reopened, err)
	}
	other, err := OpenPlayerStore(filepath.Join(t.TempDir(), "other-synthetic-stream.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if independent, err := other.EnforcementEvidenceStreamID(t.Context()); err != nil || independent == identity {
		t.Fatal("another database inherited an old browser cursor", independent, err)
	}
}
