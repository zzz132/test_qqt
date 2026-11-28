# coding: ascii
# The callbacks live in the original lobby module. Keep the shared home and
# its backpack using the authoritative pet and visible-slot data it selected.
def qqtDrawPetHomeBorder(info):
    petType = getattr(info, 'm_dwPetTypeId', 0)
    color = None
    if petType: color = qqtPetTypeBorders.get(petType, 'blue')
    qqtDrawPetBorder('UI.petPan.qqtPetBorder', color, qqtPetHomeBorderRect[2], qqtPetHomeBorderRect[3])

def qqtDrawPetBackpackBorders(namespace):
    items = namespace['petItemList']
    offset = namespace['petItemPos']
    for slot in range(namespace['defPetItemCnt']):
        color = None
        if offset+slot < len(items):
            cardID = items[offset+slot].m_nItemID & 65535
            entry = namespace['itemList'].get(cardID)
            if entry and entry[0] == 'petcard': color = qqtPetCardBorder(cardID)
        qqtDrawPetBorder('UI.petPan.foodDlg.petItem%d.qqtPetBorder'%slot, color)

def qqtPetBorderCallbacks(namespace):
    update = qqtPetOriginalCallback(namespace['UpdatePetInfo'])
    preview = qqtPetOriginalCallback(namespace['ShowPetInfoDlg'])
    backpack = qqtPetOriginalCallback(namespace['UpdatePetItemUi'])

    def updateWithBorder():
        result = update()
        selected = namespace['curPetId']
        info = None
        if selected > 0: info = namespace['GetPetBaseInfo'](selected)
        qqtDrawPetHomeBorder(info)
        return result

    def previewWithBorder(info):
        result = preview(info)
        qqtDrawPetHomeBorder(info)
        return result

    def backpackWithBorders():
        result = backpack()
        qqtDrawPetBackpackBorders(namespace)
        return result

    namespace['UpdatePetInfo'] = qqtPetBindCallback(updateWithBorder, update)
    namespace['ShowPetInfoDlg'] = qqtPetBindCallback(previewWithBorder, preview)
    namespace['UpdatePetItemUi'] = qqtPetBindCallback(backpackWithBorders, backpack)

qqtPetHomeBorderRect = qqtMountPetBorders(qqtSharedPetPanel)
qqtPetBorderCallbacks(qqtPetDataGlobals)
