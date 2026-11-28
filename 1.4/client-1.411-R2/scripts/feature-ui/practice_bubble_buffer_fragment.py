# coding: utf-8
# QQT_PRACTICE_BUBBLE_CORRECTION_V1_BEGIN
# Python 2.3: one explicit local-practice button, default comes from native.
qqtPracticeBubbleCorrectionSelected = 0
qqtPracticeBubbleCorrectionEnableSeen = None
def qqtTogglePracticeBubbleCorrection():
    if not qqtNativeFeatures or not hasattr(qqtNativeFeatures, 'practice_bubble_correction_control'): return
    state = qqtNativeFeatures.practice_bubble_correction_status()
    qqtNativeFeatures.practice_bubble_correction_control(not state[0])
    qqtUpdatePracticeControls()
    Win_SetFocus('UI.game')

class QQTPracticeBubbleCorrection(TButton):
    rect = (9, 169, 190, 28)
    caption = '按泡纠正'
    textsize = 16
    textstyle = dt_center | dt_vcenter
    drawcolor = (255, 255, 255, 255)
    textEdgeType = -1
    drawflag = 32
    def OnDraw(): qqtDrawPracticeSettingsButton(QQTPracticeBubbleCorrection, qqtPracticeBubbleCorrectionSelected)
    def OnClick(this): qqtTogglePracticeBubbleCorrection()

QQTPracticeSettings.children.bubbleCorrection = QQTPracticeBubbleCorrection
QQTPracticeSettings.rect = (590, 266, 208, 214)
# The old status/note rectangles overlapped the correction row. Keep native
# latency feedback below the row and omit the obsolete shortcut footer.
QQTPracticeSettings.children.peerState.rect = (9, 199, 190, 14)
QQTPracticeSettings.children.peerState.textsize = 12
QQTPracticeSettings.children.note.visible = 0

def qqtCorrectionPracticeSettingsDraw():
    x, y, width, height = QQTPracticeSettings.rect
    qqtRoundBox(x, y, width, height, qqtBlueColor(125, 234, 255))
    qqtRoundBox(x + 2, y + 2, width - 4, height - 4, qqtBlueColor(4, 96, 144))
    rect = QQTPracticeSettings.children.latencyBar.rect
    sc_drawBar(x + rect[0], y + rect[1], rect[2], rect[3], qqtBlueColor(3, 76, 120))

QQTPracticeSettings.OnDraw = qqtCorrectionPracticeSettingsDraw
qqtPracticeControlsBeforeCorrection = qqtUpdatePracticeControls

def qqtUpdatePracticeControls():
    global qqtPracticeBubbleCorrectionSelected, qqtPracticeBubbleCorrectionEnableSeen
    qqtPracticeControlsBeforeCorrection()
    if not qqtNativeFeatures or not hasattr(qqtNativeFeatures, 'practice_bubble_correction_status'): return
    state = qqtNativeFeatures.practice_bubble_correction_status()
    practice = qqtNativeFeatures.practice_status()
    path = 'UI.qqtPracticeSettings.bubbleCorrection'
    qqtPracticeBubbleCorrectionSelected = bool(state[0])
    Win_SetText(path, '按泡纠正')
    Win_ShowWidget(path, practice[0] and practice[1])
    if not (practice[0] and practice[1]):
        qqtPracticeBubbleCorrectionEnableSeen = None
        return
    enabled = bool(state[1])
    # The retail EnableWidget clears mouse-down flags even for an unchanged
    # value. A 50 ms refresh must not cancel a press before its mouse-up click.
    if qqtPracticeBubbleCorrectionEnableSeen != enabled:
        Win_EnableWidget(path, enabled)
        qqtPracticeBubbleCorrectionEnableSeen = enabled
# QQT_PRACTICE_BUBBLE_CORRECTION_V1_END
