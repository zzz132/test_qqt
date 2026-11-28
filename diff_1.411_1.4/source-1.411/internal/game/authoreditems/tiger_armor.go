package authoreditems

// TigerArmorPool lists the six reviewed v33 items for one city. Return a copy
// so encounter selection cannot alter the catalog's identities.
func TigerArmorPool(inner bool) [6]uint32 {
	if inner {
		return [6]uint32{32990, 32992, 32994, 32996, 32998, 34000}
	}
	return [6]uint32{32991, 32993, 32995, 32997, 32999, 34001}
}

func IsTigerArmor(id uint32) bool {
	return id >= 32990 && id <= 32999 || id == 34000 || id == 34001
}
