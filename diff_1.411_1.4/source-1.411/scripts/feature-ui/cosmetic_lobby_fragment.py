# Resolve equipped item IDs before the legacy commodity fallback. Reward-only
# and downloaded activity namecards must not need a purchasable commodity row.
def qqtLobbyDecoration(playerNum, itemID, root):
    entry = itemList.get(itemID)
    if entry is None:
        entry = commodityList.get(itemID)
    if entry is None or entry[0] not in ('namecard', 'namecardbound'):
        return
    category, resourceID = entry[0], entry[1]
    if resourceID <= 0:
        return
    Win_SetImg(root + '.playerInfo%d.%s' % (playerNum, category),
               'object/%s/%s%d_stand.img' % (category, category, resourceID))

def useExtItem(ID, playerNum):
    qqtLobbyDecoration(playerNum, ID, uiPlayerListDlg)

def useExtItem2(ID, playerNum):
    qqtLobbyDecoration(playerNum, ID, uiSelroomPlayerList)
