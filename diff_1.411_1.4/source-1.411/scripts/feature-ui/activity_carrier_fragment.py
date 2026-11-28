# coding: utf-8
# Presentation only: no client reward RNG or material creation in Python.
# The authenticated native queue owns flight progress, camera and landing.
qqtCarrierVisible = {}
qqtCarrierFrames = {}
def qqtActivityCarrierDraw():
    global qqtCarrierVisible
    seen = {}
    native = globals().get('qqtNativeFeatures')
    if native and hasattr(native, 'activity_carrier_view') and Win_GetCurScreen() == 'game':
        for row in native.activity_carrier_view().split('|'):
            fields = row.split(',')
            if len(fields) != 4: continue
            try: slot, frame, x, y = map(int, fields)
            except (TypeError, ValueError): continue
            if slot < 0 or slot >= 64 or frame < 0 or frame >= 6: continue
            path = 'UI.game.qqtActivityCarrier%d' % slot
            left, top = max(0, x), max(0, y)
            width, height = min(600, x + 163) - left, min(520, y + 106) - top
            if width <= 0 or height <= 0: continue
            if qqtCarrierFrames.get(slot) != frame:
                Win_SetImg(path, 'object/ui/activity/caque_%d.img' % frame)
                qqtCarrierFrames[slot] = frame
            Win_SetRect(path, value_channel_winrect, left, top, width, height)
            Win_SetDrawTexRect(path, left-x, top-y, width, height)
            Win_SetDrawWinRect(path, 0, 0, width, height)
            Win_ShowWidget(path, 1)
            seen[slot] = 1
    for slot in qqtCarrierVisible:
        if slot not in seen: Win_ShowWidget('UI.game.qqtActivityCarrier%d' % slot, 0)
    qqtCarrierVisible = seen
class QQTActivityCarrierPump(TStatic):
    rect = (0, 0, 1, 1)
    def OnInit():
        global qqtCarrierVisible, qqtCarrierFrames
        qqtCarrierVisible, qqtCarrierFrames = {}, {}
    def OnDraw(): qqtActivityCarrierDraw()
def qqtActivityCarrierClass():
    class Carrier(TStatic):
        rect = (0, 0, 163, 106)
        visible = 0
        initlayer = 1500
        bkimage = 'object/ui/activity/caque_0.img'
    return Carrier
UI_children_game.children.qqtActivityCarrierPump = QQTActivityCarrierPump
for qqtCarrierSlot in range(64):
    setattr(UI_children_game.children, 'qqtActivityCarrier%d' % qqtCarrierSlot, qqtActivityCarrierClass())
