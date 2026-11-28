package game

// Inner-city records deliberately use a separate range from the outer-city
// prince. PosX/PosY bind every record to its round, not world coordinates.
const (
	GoldenPrinceReady         uint16 = 0x4b00
	GoldenPrinceHitBase       uint16 = 0x4b10 // plus remaining HP, 1..9
	GoldenPrinceHeal          uint16 = 0x4b30
	GoldenPrinceConsume       uint16 = 0x4b31
	GoldenPrinceState         uint16 = 0x4b40
	GoldenPrinceVictory       uint16 = 0x4b41
	GoldenPrinceCastBase      uint16 = 0x4b50
	GoldenPrincePlacementBase uint16 = 0x4b60
	GoldenPrinceFirstBlood    uint16 = 0x4b63 // server offer for the guaranteed cast
	GoldenPrinceNetWaveBase   uint16 = 0x4b70
	GoldenPrinceNetWaveCount         = 10
)

func IsGoldenPrinceObservation(skill uint16) bool {
	return skill == GoldenPrinceReady || skill > GoldenPrinceHitBase && skill < GoldenPrinceHitBase+10 ||
		skill == GoldenPrinceHeal || skill == GoldenPrinceConsume || skill >= GoldenPrincePlacementBase && skill <= GoldenPrincePlacementBase+2 ||
		skill >= GoldenPrinceNetWaveBase && skill < GoldenPrinceNetWaveBase+GoldenPrinceNetWaveCount
}
