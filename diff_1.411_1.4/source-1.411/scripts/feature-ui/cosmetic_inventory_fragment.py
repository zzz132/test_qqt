# coding: utf-8
# Cosmetic counts are presentation only; inventory quantities stay authoritative.
qqtCosmeticCategories = ('cap', 'fhadorn', 'bhadorn', 'thadorn', 'hair', 'mask',
    'eye', 'mouth', 'ear', 'cloth', 'cladorn', 'fpack', 'npack', 'leg', 'foot',
    'bomb', 'huanying', 'footprint', 'bg', 'frame', 'enter', 'namecard', 'namecardbound')
qqtOriginalCosmeticInventoryUpdate = ui_updateMyItems

for qqtPetBorderSlot in range(1,16):
    getattr(UI_children_shop.children,'item%d'%qqtPetBorderSlot).children.qqtPetBorder = qqtPetBorderWidget((4,5,56,53))

def qqtUpdateCosmeticInventory():
    result = qqtOriginalCosmeticInventoryUpdate()
    for slot in range(1, 16):
        path = 'UI.shop.item%d' % slot
        try:
            itemID = int(Win_GetText(path + '.ID'))
        except (ValueError, TypeError):
            itemID = 0
        entry = itemList.get(itemID)
        border = None
        if entry and entry[0] == 'petcard': border = qqtPetCardBorder(itemID)
        qqtDrawPetBorder(path + '.qqtPetBorder', border)
        if entry and entry[0] in qqtCosmeticCategories:
            Win_SetText(path + '.number', '')
    return result

ui_updateMyItems = qqtUpdateCosmeticInventory
