# coding: ascii
# Card items and their adopted pets use the same palette across screens.
qqtPetBorderStyles = (
    (28079, 25914, 'black'), (28080, 25915, 'black'),
    (28081, 25916, 'orange'), (28082, 25917, 'red'),
    (28083, 25918, 'black'), (28084, 25919, 'red'), (28086, 25920, 'black'),
)
qqtPetCardBorders = dict([(card, color) for card, pet, color in qqtPetBorderStyles])
qqtPetTypeBorders = dict([(pet, color) for card, pet, color in qqtPetBorderStyles])

def qqtPetCardBorder(cardID):
    return qqtPetCardBorders.get(cardID, 'blue')

def qqtPetBorderWidget(bounds):
    class Border(TStatic):
        rect = bounds
        initlayer = -2
        visible = 0
    return Border

def qqtDrawPetBorder(path, color, width=56, height=53):
    Win_ShowWidget(path, bool(color))
    if not color: return
    Win_SetImg(path, 'object/ui/pet/qqt_pet_border_%s.img'%color)
    Win_SetDrawTexRect(path, 0, 0, 56, 53)
    Win_SetDrawWinRect(path, 0, 0, width, height)

def qqtMountPetBorders(panel):
    preview = panel.children.petPreview.rect
    panel.children.qqtPetBorder = qqtPetBorderWidget(preview)
    slots = panel.children.foodDlg.children
    for slot in dir(slots):
        if not slot.startswith('petItem') or not slot[7:].isdigit(): continue
        getattr(slots, slot).children.qqtPetBorder = qqtPetBorderWidget((2,2,56,53))
    return preview
