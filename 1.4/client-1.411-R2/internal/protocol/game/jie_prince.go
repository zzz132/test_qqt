package game

const (
	// GeneralOrderItemID is in the native permanent scene pickup range.
	GeneralOrderItemID      = 991
	GoldenArmorTicketItemID = 990
)

// Reserved extension records carried in the existing NPC skill envelope.
// The arbitrator reports readiness and Boss hits, each player reports their
// own trap state, and the server sends casts and loot.
const (
	JiePrinceReady          uint16 = 0x4a00
	JiePrinceHitBase        uint16 = 0x4a00 // plus the remaining HP, 1 through 4
	JiePrinceTrapped        uint16 = 0x4a05
	JiePrinceReleased       uint16 = 0x4a06
	JiePrinceVictoryLoot    uint16 = 0x4a11
	JiePrinceCastBase       uint16 = 0x4a12
	JiePrinceEarlyForks     uint16 = 0x4a18
	JiePrinceHitLootBase    uint16 = 0x4a20 // plus the authoritative post-hit HP
	JiePrinceRewardBase     uint16 = 0x4a28 // victory at zero, hit rewards at remaining HP 1–4
	JiePrinceRewardCount           = 5
	JiePrincePlacementBase  uint16 = 0x4a30 // glue, slow-lock supplies, bubble-lock supplies, early forks
	JiePrincePlacedBase     uint16 = 0x4a34
	JiePrincePlacementCount        = 4

	PrinceSkillWarnBase       uint16 = 0x4c10
	PrinceSkillCancelBase     uint16 = 0x4c20
	GoldenPrinceWarningOffset uint16 = 6 // outer skill indices precede inner skill indices
)

func IsJiePrinceObservation(skill uint16) bool {
	return skill >= JiePrinceReady && skill <= JiePrinceReleased ||
		skill >= JiePrinceRewardBase && skill < JiePrinceRewardBase+JiePrinceRewardCount ||
		skill >= JiePrincePlacementBase && skill < JiePrincePlacementBase+JiePrincePlacementCount
}
