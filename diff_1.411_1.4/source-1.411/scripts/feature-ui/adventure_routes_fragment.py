# coding: utf-8
# Display order is independent of the immutable Continue.ini route IDs.
qqtAdventureRouteByMap = {
    1601: 1, 1607: 2, 1612: 3, 1616: 4, 1623: 5, 1628: 6,
    1633: 7, 1637: 8, 1640: 9, 1643: 10, 1646: 11, 1649: 12,
    1800: 13}
qqtAdventureDisplayOrder = (1601, 1607, 1612, 1616, 1623, 1628,
                           1633, 1800, 1637, 1640, 1643, 1646, 1649)
qqtOriginalFilterMap = filterMap
qqtOriginalUserSelMapInRoom = UserSelMapInRoom

def qqtFilterAdventureMaps(kind):
    rows = qqtOriginalFilterMap(kind)
    if GameType != 2:
        return rows
    ordered = []
    for mapID in qqtAdventureDisplayOrder:
        for row in rows:
            if row[0] == mapID:
                ordered.append(row)
    for row in rows:
        if row[0] not in qqtAdventureRouteByMap:
            ordered.append(row)
    return ordered

def qqtSelectAdventureMap(mapID, routeID):
    global continueId
    if GameType == 2 and mapID in qqtAdventureRouteByMap:
        routeID = qqtAdventureRouteByMap[mapID]
        continueId = routeID
    return qqtOriginalUserSelMapInRoom(mapID, routeID)

filterMap = qqtFilterAdventureMaps
UserSelMapInRoom = qqtSelectAdventureMap
