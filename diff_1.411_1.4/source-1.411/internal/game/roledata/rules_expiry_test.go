package roledata

import (
	"bytes"
	"path/filepath"
	"testing"
)

func expiryRules(t *testing.T) *Rules {
	t.Helper()
	rules, err := LoadRules(filepath.Join("..", "..", "..", "configs", "role-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rules.PurpleDiamondRoleIDs) == 0 {
		t.Fatal("role-rules.json has no purple-diamond roles to reconcile")
	}
	return rules
}

func unconfiguredRoleID(rules *Rules) byte {
	used := map[byte]struct{}{rules.RandomPlaceholderRoleID: {}}
	for _, roleID := range rules.NormalRoleIDs {
		used[roleID] = struct{}{}
	}
	for _, roleID := range rules.PurpleDiamondRoleIDs {
		used[roleID] = struct{}{}
	}
	for _, roleID := range rules.AdventureRandomExtraIDs {
		used[roleID] = struct{}{}
	}
	for _, roleID := range rules.CompetitiveRandomExtraIDs {
		used[roleID] = struct{}{}
	}
	for candidate := byte(1); candidate != 0; candidate++ {
		if _, found := used[candidate]; !found {
			return candidate
		}
	}
	return 0
}

// The live-configured rule set keeps its strict room validation: only the new,
// explicit reconciliation may turn a stale premium selector into the random
// placeholder. The placeholder is never hardcoded here; the shipped rules are
// the single source for normal roles and the random entry.
func TestStalePurpleDiamondSelectionFallsBackOnlyForLostEntitlement(t *testing.T) {
	rules := expiryRules(t)
	placeholder := rules.RandomPlaceholderRoleID
	entitled := rules.PurpleDiamondIdentityMask | rules.PurpleDiamondIdentityMask<<1
	unentitled := ^rules.PurpleDiamondIdentityMask

	for _, premiumRoleID := range rules.PurpleDiamondRoleIDs {
		if effective, replaced, err := rules.ResolveStalePurpleDiamondSelection(premiumRoleID, entitled); err != nil || replaced || effective != premiumRoleID {
			t.Fatalf("entitled premium role %d = %d replaced=%t err=%v", premiumRoleID, effective, replaced, err)
		}
		effective, replaced, err := rules.ResolveStalePurpleDiamondSelection(premiumRoleID, unentitled)
		if err != nil || !replaced || effective != placeholder || effective == premiumRoleID {
			t.Fatalf("expired premium role %d = %d replaced=%t err=%v, want placeholder %d", premiumRoleID, effective, replaced, err, placeholder)
		}
	}
	// The fallback must not grant a premium role through match resolution:
	// enumerate every ordinary and mode-extra pool slot deterministically for
	// both modes and confirm none resolves to a premium ID.
	premium := make(map[byte]struct{}, len(rules.PurpleDiamondRoleIDs))
	for _, premiumRoleID := range rules.PurpleDiamondRoleIDs {
		premium[premiumRoleID] = struct{}{}
	}
	for _, mode := range []RandomMode{RandomModeAdventure, RandomModeCompetitive} {
		resolved := resolveEachPoolRole(t, rules, mode, unentitled)
		if len(resolved) == 0 {
			t.Fatalf("mode %d resolved an empty role pool", mode)
		}
		for _, roleID := range resolved {
			if _, found := premium[roleID]; found {
				t.Fatalf("unentitled mode %d resolved premium role %d", mode, roleID)
			}
		}
	}

	for _, normalRoleID := range rules.NormalRoleIDs {
		if effective, replaced, err := rules.ResolveStalePurpleDiamondSelection(normalRoleID, unentitled); err != nil || replaced || effective != normalRoleID {
			t.Fatalf("normal role %d = %d replaced=%t err=%v", normalRoleID, effective, replaced, err)
		}
	}
	if effective, replaced, err := rules.ResolveStalePurpleDiamondSelection(placeholder, unentitled); err != nil || replaced || effective != placeholder {
		t.Fatalf("existing placeholder = %d replaced=%t err=%v", effective, replaced, err)
	}
}

func resolveEachPoolRole(t *testing.T, rules *Rules, mode RandomMode, identity uint32) []byte {
	t.Helper()
	var extra []byte
	switch mode {
	case RandomModeAdventure:
		extra = rules.AdventureRandomExtraIDs
	case RandomModeCompetitive:
		extra = rules.CompetitiveRandomExtraIDs
	default:
		t.Fatalf("unsupported random-role mode %d", mode)
	}
	pool := append(append([]byte(nil), rules.NormalRoleIDs...), extra...)
	if len(pool) == 0 || len(pool) > 255 {
		t.Fatalf("random pool size %d does not fit one deterministic index byte", len(pool))
	}
	resolved := make([]byte, 0, len(pool))
	for index, want := range pool {
		// crypto/rand.Int reads one byte for a pool below 256 and masks the
		// unused high bits, so each index selects exactly this pool slot.
		roleID, err := rules.ResolveForModeWithReader(rules.RandomPlaceholderRoleID, identity, mode, bytes.NewReader([]byte{byte(index)}))
		if err != nil {
			t.Fatalf("resolve mode %d pool index %d: %v", mode, index, err)
		}
		if roleID != want {
			t.Fatalf("resolve mode %d pool index %d = %d, want %d", mode, index, roleID, want)
		}
		resolved = append(resolved, roleID)
	}
	return resolved
}

func TestStalePurpleDiamondSelectionRejectsPartiallyInitializedRules(t *testing.T) {
	rules := expiryRules(t)
	premiumRoleID := rules.PurpleDiamondRoleIDs[0]
	unentitled := ^rules.PurpleDiamondIdentityMask
	partial := &Rules{
		RandomPlaceholderRoleID:   rules.RandomPlaceholderRoleID,
		PurpleDiamondIdentityMask: rules.PurpleDiamondIdentityMask,
		NormalRoleIDs:             rules.NormalRoleIDs,
		PurpleDiamondRoleIDs:      rules.PurpleDiamondRoleIDs,
		// A caller that never ran initialize() can have a usable premium map
		// but no normal-role set. This must stay an error, not a fallback.
		purpleDiamondRoles: map[byte]struct{}{premiumRoleID: {}},
	}
	for _, identity := range []uint32{unentitled, rules.PurpleDiamondIdentityMask} {
		if _, replaced, err := partial.ResolveStalePurpleDiamondSelection(premiumRoleID, identity); err == nil || replaced {
			t.Fatalf("partial rules identity 0x%X = replaced=%t err=%v, want rejection", identity, replaced, err)
		}
	}
	if _, replaced, err := (*Rules)(nil).ResolveStalePurpleDiamondSelection(premiumRoleID, unentitled); err == nil || replaced {
		t.Fatalf("nil rules = replaced=%t err=%v, want rejection", replaced, err)
	}
}

func TestStalePurpleDiamondSelectionStillRejectsMalformedAndRandomOnlyIDs(t *testing.T) {
	rules := expiryRules(t)
	unentitled := ^rules.PurpleDiamondIdentityMask
	if _, _, err := rules.ResolveStalePurpleDiamondSelection(0, unentitled); err == nil {
		t.Fatal("zero role was accepted")
	}
	unknown := unconfiguredRoleID(rules)
	if unknown == 0 {
		t.Fatal("no unconfigured role ID available")
	}
	if _, _, err := rules.ResolveStalePurpleDiamondSelection(unknown, unentitled); err == nil {
		t.Fatalf("unknown role %d was accepted", unknown)
	}
	for _, extra := range append(append([]byte(nil), rules.AdventureRandomExtraIDs...), rules.CompetitiveRandomExtraIDs...) {
		if _, _, err := rules.ResolveStalePurpleDiamondSelection(extra, unentitled); err == nil {
			t.Fatalf("random-only role %d was accepted", extra)
		}
	}

	// The strict entry points remain strict for the same expired identity.
	for _, premiumRoleID := range rules.PurpleDiamondRoleIDs {
		if err := rules.ValidateRoomSelection(premiumRoleID, unentitled); err == nil {
			t.Fatalf("ValidateRoomSelection accepted unentitled premium role %d", premiumRoleID)
		}
		if _, err := rules.ResolveForMode(premiumRoleID, unentitled, RandomModeCompetitive); err == nil {
			t.Fatalf("ResolveForMode accepted unentitled premium role %d", premiumRoleID)
		}
		if err := rules.ValidateRoomSelection(premiumRoleID, rules.PurpleDiamondIdentityMask); err != nil {
			t.Fatalf("ValidateRoomSelection rejected entitled premium role %d: %v", premiumRoleID, err)
		}
	}
	if err := rules.ValidateRoomSelection(unknown, unentitled); err == nil {
		t.Fatalf("ValidateRoomSelection accepted unknown role %d", unknown)
	}
}
