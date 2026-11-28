package persistence

import (
	"context"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestFriendRemarkPrivateDurableAndRemovedWithFriend(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "remarks.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint32{1, 2, 3} {
		if err := store.Save(ctx, id, game.DefaultPlayerProfile()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.RequestFriend(ctx, 1, 2, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AnswerFriendRequest(ctx, 2, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := store.SetFriendRemark(ctx, 1, 2, "练习队友"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetFriendRemark(ctx, 3, 2, "未加好友"); err == nil {
		t.Fatal("allowed non-friend remark")
	}
	if got, err := store.FriendRemark(ctx, 2, 1); err != nil || got != "" {
		t.Fatalf("remark leaked: %q, %v", got, err)
	}
	if err := store.SetFriendRemark(ctx, 1, 2, "01234567890123456789"); err == nil {
		t.Fatal("allowed oversized display label")
	}
	if err := store.SetFriendRemark(ctx, 1, 2, "a\x00b"); err == nil {
		t.Fatal("allowed embedded control")
	}
	store.Close()
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if got, err := store.FriendRemark(ctx, 1, 2); err != nil || got != "练习队友" {
		t.Fatalf("not durable: %q, %v", got, err)
	}
	if err := store.RemoveFriend(ctx, 1, 2); err != nil {
		t.Fatal(err)
	}
	if got, err := store.FriendRemark(ctx, 1, 2); err != nil || got != "" {
		t.Fatalf("stale remark after removal: %q, %v", got, err)
	}
}
