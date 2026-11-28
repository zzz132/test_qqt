package game

type ManagedIdentityOption struct {
	Value uint32 `json:"value"`
	Label string `json:"label"`
}

// ManagedIdentities lists the identities supported by the account editor.
// Titled accounts carry the same purple-diamond perks as individual GM edits.
func ManagedIdentities() []ManagedIdentityOption {
	return []ManagedIdentityOption{
		{Value: uint32(IdentityOrdinary), Label: "平民"},
		{Value: uint32(IdentityPurpleDiamond), Label: "紫钻"},
		{Value: IdentityWithStaffPerks(uint32(IdentityStreamer)), Label: "主播"},
		{Value: IdentityWithStaffPerks(uint32(IdentityReferee)), Label: "裁判"},
		{Value: IdentityWithStaffPerks(uint32(IdentityPatrol)), Label: "巡查"},
		{Value: IdentityWithStaffPerks(uint32(IdentityNetAdmin)), Label: "网管"},
		{Value: IdentityWithStaffPerks(uint32(IdentityStreamer | IdentityPatrol)), Label: "主播兼巡查"},
		{Value: IdentityWithStaffPerks(uint32(IdentityAntiCheatCaptain)), Label: "防挂大队长"},
	}
}

func ValidManagedIdentity(identity uint32) bool {
	for _, option := range ManagedIdentities() {
		if option.Value == identity {
			return true
		}
	}
	return false
}
