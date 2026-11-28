package persistence

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestWelcomeNoticeRequiresClaimRetriesAndStopsAfterAcknowledgement(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	const uin uint32 = 1_000_001
	const campaign = "opening-test"
	now := time.Unix(1_790_320_000, 0)
	if nonce, ready, err := store.ReserveWelcomeNotice(ctx, uin, campaign, now); err != nil || ready || nonce != "" {
		t.Fatalf("unclaimed notice = %q, %t, %v", nonce, ready, err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO player_welcome_claims(uin, campaign_id, claimed_unix)
		VALUES(?, ?, ?)`, uin, campaign, now.Unix()); err != nil {
		t.Fatal(err)
	}
	nonce, ready, err := store.ReserveWelcomeNotice(ctx, uin, campaign, now)
	if err != nil || !ready || len(nonce) != 32 {
		t.Fatalf("claimed notice = %q, %t, %v", nonce, ready, err)
	}
	if repeated, ready, err := store.ReserveWelcomeNotice(ctx, uin, campaign, now.Add(5*time.Second)); err != nil || ready || repeated != "" {
		t.Fatalf("early retry = %q, %t, %v", repeated, ready, err)
	}
	if accepted, err := store.AcknowledgeWelcomeNotice(ctx, uin, campaign, "00000000000000000000000000000000", now); err != nil || accepted {
		t.Fatalf("wrong acknowledgement = %t, %v", accepted, err)
	}
	retried, ready, err := store.ReserveWelcomeNotice(ctx, uin, campaign, now.Add(31*time.Second))
	if err != nil || !ready || retried != nonce {
		t.Fatalf("delayed retry = %q, %t, %v", retried, ready, err)
	}
	if accepted, err := store.AcknowledgeWelcomeNotice(ctx, uin, campaign, nonce, now.Add(32*time.Second)); err != nil || !accepted {
		t.Fatalf("acknowledgement = %t, %v", accepted, err)
	}
	if accepted, err := store.AcknowledgeWelcomeNotice(ctx, uin, campaign, nonce, now.Add(33*time.Second)); err != nil || !accepted {
		t.Fatalf("duplicate acknowledgement = %t, %v", accepted, err)
	}
	if repeated, ready, err := store.ReserveWelcomeNotice(ctx, uin, campaign, now.Add(time.Hour)); err != nil || ready || repeated != "" {
		t.Fatalf("after acknowledgement = %q, %t, %v", repeated, ready, err)
	}
}
