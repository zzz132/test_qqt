package rolecatalog

// Named full-model RoleIDs verified against the original QQTang 5.2
// object/player/player<ID>.ini resources and decoded stand frames. These are
// entity model identities, not itemCFG canonical item IDs.
const (
	RoleThiefGriffin     uint16 = 24 // cloth12401
	RoleBoxPurpleMonster uint16 = 25 // cloth12501
	RoleBoxRedMonster    uint16 = 26 // cloth12601
	RoleBoxBlueMonster   uint16 = 27 // cloth12701
	RoleChristmasGriffin uint16 = 28 // cloth12801
	RoleSmallNianBeast   uint16 = 29 // cloth12901
	RoleGhostGriffin     uint16 = 30 // cloth13001
	RoleLargeNianBeast   uint16 = 31 // cloth13101
	RoleWaterSailor      uint16 = 32 // cloth13201
	RoleFirstMate        uint16 = 33 // cloth13301
	RoleCaptainHook      uint16 = 34 // cloth13401
	RoleCristiano        uint16 = 35 // cloth13501; client item text: 小小罗
	RoleRooney           uint16 = 36 // cloth13601
)

// RoleLittleShrimp is the full-model ordinary player character.
const RoleLittleShrimp uint16 = 200

// RoleJiePrince uses the native 101–250 model range, which shares role 31's
// combat row while loading its own player201.ini and cloth assets.
const RoleJiePrince uint16 = 201

// RoleDarkJiePrince is the outer-city palette variant; gold model 201 is retained.
const RoleDarkJiePrince uint16 = 203

// Inner-city full model; independent of the outer-city/dark prince assets.
const RoleGoldenPrince uint16 = 202
