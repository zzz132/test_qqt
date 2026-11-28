package mapdata

// AdventureRegionCount is the BattleNum in the paired battlefield DAT files.
// These are regions inside a stage, not NEXT_MAP stages. Unknown/custom maps
// stay on their native path until their region layout has been verified.
func AdventureRegionCount(mapID uint32) uint32 {
	switch mapID {
	case 1601, 1650, 1900:
		return 1
	case 1606, 1611, 1615, 1620, 1626, 1636, 1637, 1642, 1644, 1645, 1646, 1648, 1649, 1803:
		return 2
	case 1607, 1609, 1612, 1613, 1614, 1619, 1621, 1622, 1624, 1625, 1627, 1628, 1629, 1630, 1631, 1632, 1633, 1635, 1638, 1640, 1641, 1643, 1801, 1802, 1804:
		return 3
	case 1608, 1610, 1616, 1617, 1618, 1623, 1634, 1639, 1800:
		return 4
	case 1605:
		return 5
	case 1602, 1603, 1604:
		return 6
	}
	return 0
}
