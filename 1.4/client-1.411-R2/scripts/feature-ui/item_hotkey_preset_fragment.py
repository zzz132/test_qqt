# coding: utf-8
# QQT_ITEM_HOTKEY_PRESET_V1_BEGIN
# Checked means enabled, matching the sound/effects controls below. Keep the
# native disabled-bit preference and the primary key layout unchanged.
qqtItemKeyBackend = globals().get('qqtNativeFeatures', None)
if not hasattr(qqtItemKeyBackend, 'item_keys_disable'):
    try:
        import qqtitemkeys
        qqtItemKeyBackend = qqtitemkeys
    except ImportError:
        qqtItemKeyBackend = None
qqtItemKeyPaths = tuple([uiSetupDlg + '.qqtDisable' + name
                         for name in ('Z', 'X', 'C', 'Ctrl')])
qqtItemKeyRects = ((190, 329, 40, 22), (232, 329, 40, 22),
                   (274, 329, 40, 22), (316, 329, 65, 22))


def qqtItemKeySync():
    mask = 0
    if qqtItemKeyBackend is not None:
        mask = qqtItemKeyBackend.item_keys_disabled()
    for index in range(4):
        Win_SetCheck(qqtItemKeyPaths[index], (mask & (1 << index)) == 0)


def qqtItemKeyDraw(index):
    # The retail check skin supplies only its tick: the sound/effects squares
    # are baked into the settings background. New controls need their own box.
    # Draw in the existing logical canvas, anchored to the movable dialog.
    x = Win_GetX(uiSetupDlg) + qqtItemKeyRects[index][0]
    y = Win_GetY(uiSetupDlg) + qqtItemKeyRects[index][1] + 3
    sc_drawBar(x, y, 15, 15, qqtBlueColor(70, 153, 187))
    sc_drawBar(x + 1, y + 1, 13, 13, qqtBlueColor(230, 252, 255))
    if Win_IsChecked(qqtItemKeyPaths[index]):
        color = qqtBlueColor(4, 89, 129)
        for step in range(4):
            sc_drawBar(x + 2 + step, y + 6 + step, 2, 2, color)
        for step in range(7):
            sc_drawBar(x + 5 + step, y + 9 - step, 2, 2, color)


def qqtItemKeyNotice():
    ui_msgBox(2)
    Win_ShowMsgBox('未能保存道具键开关，请重启游戏后再试。',
                   '按键设置', 2, 'UI.SysMsgbox', -31)


class QQTDisableItemKey(TStdCheck):
    bkimage = ''
    textsize = 12
    drawcolor = (51, 113, 149, 255)
    textEdgeType = -1
    textstyle = dt_vcenter
    def OnClick(this):
        # Checkboxes are a draft until Confirm; Cancel restores the saved mask.
        if qqtItemKeyBackend is None or not qqtItemKeyBackend.item_keys_ready():
            qqtItemKeySync()
            qqtItemKeyNotice()


class QQTDisableItemKeyTitle(TStatic):
    rect = (113, 329, 80, 22)
    caption = '道具快捷键：'
    textsize = 12
    drawcolor = (51, 113, 149, 255)
    textEdgeType = -1
    textstyle = dt_vcenter


class QQTDisableZ(QQTDisableItemKey):
    rect = qqtItemKeyRects[0]
    captionrect = (22, 0, 18, 22)
    caption = 'Z'
    def OnDraw(): qqtItemKeyDraw(0)


class QQTDisableX(QQTDisableItemKey):
    rect = qqtItemKeyRects[1]
    captionrect = (22, 0, 18, 22)
    caption = 'X'
    def OnDraw(): qqtItemKeyDraw(1)


class QQTDisableC(QQTDisableItemKey):
    rect = qqtItemKeyRects[2]
    captionrect = (22, 0, 18, 22)
    caption = 'C'
    def OnDraw(): qqtItemKeyDraw(2)


class QQTDisableCtrl(QQTDisableItemKey):
    rect = qqtItemKeyRects[3]
    captionrect = (22, 0, 43, 22)
    caption = 'Ctrl'
    def OnDraw(): qqtItemKeyDraw(3)


UI.children.setupDlg.children.qqtDisableItemTitle = QQTDisableItemKeyTitle
UI.children.setupDlg.children.qqtDisableZ = QQTDisableZ
UI.children.setupDlg.children.qqtDisableX = QQTDisableX
UI.children.setupDlg.children.qqtDisableC = QQTDisableC
UI.children.setupDlg.children.qqtDisableCtrl = QQTDisableCtrl

if not hasattr(KeyLayout, 'qqtItemKeyOriginalRestore'):
    KeyLayout.qqtItemKeyOriginalRestore = KeyLayout.restore
    KeyLayout.qqtItemKeyOriginalSave = KeyLayout.save
    def qqtItemKeyRestore(this):
        result = this.qqtItemKeyOriginalRestore()
        qqtItemKeySync()
        return result
    def qqtItemKeySave(this):
        mask = 0
        for index in range(4):
            if not Win_IsChecked(qqtItemKeyPaths[index]):
                mask |= 1 << index
        if qqtItemKeyBackend is not None:
            if not qqtItemKeyBackend.item_keys_disable(mask):
                qqtItemKeySync()
                qqtItemKeyNotice()
        elif mask:
            qqtItemKeySync()
            qqtItemKeyNotice()
        return this.qqtItemKeyOriginalSave()
    KeyLayout.restore = qqtItemKeyRestore
    KeyLayout.save = qqtItemKeySave
# QQT_ITEM_HOTKEY_PRESET_V1_END
